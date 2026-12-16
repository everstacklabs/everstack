package apps

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/github"
	"github.com/stretchr/testify/require"
)

// Count actual HTTP requests, including mints and revocations. A sweep that
// skipped the source or failed to resolve its installation must not pass.
func TestPGPushSweepUsesInstallationOnly(t *testing.T) {
	f := newPushFixture(t)
	ctx := t.Context()
	store, _, _ := f.gitHubApp(t)
	require.NoError(t, store.UpsertInstallation(ctx, &github.Installation{
		TenantID: f.org, AppID: 22, InstallationID: 601, AccountLogin: "example", AccountType: "Organization",
		Permissions: json.RawMessage(`{"contents":"read"}`), RepositorySelection: "selected", Status: "active",
	}))
	f.Push.GitHub = store
	var anonymous, metadata, tips atomic.Int32
	var tip atomic.Value
	tip.Store(sha)
	repo := map[string]any{"id": 30, "node_id": "NODE", "full_name": "example/app", "private": false}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			anonymous.Add(1)
		}
		write := json.NewEncoder(w).Encode
		switch r.URL.Path {
		case "/app/installations/601/access_tokens":
			var body struct {
				IDs         []int64 `json:"repository_ids"`
				Permissions map[string]string
			}
			if json.NewDecoder(r.Body).Decode(&body) != nil || len(body.IDs) != 1 || body.IDs[0] != 30 {
				t.Error("unexpected installation scope")
				w.WriteHeader(400)
				return
			}
			token := "metadata"
			if body.Permissions["contents"] == "read" {
				token = "contents"
			}
			w.WriteHeader(201)
			_ = write(map[string]any{"token": token, "expires_at": time.Now().Add(time.Hour), "permissions": body.Permissions, "repositories": []any{repo}})
		case "/installation/token":
			w.WriteHeader(204)
		case "/repositories/30":
			if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer metadata" {
				t.Error("expected authenticated metadata lookup")
			}
			metadata.Add(1)
			_ = write(repo)
		case "/repos/example/app":
			_ = write(repo)
		case "/installation/repositories":
			_ = write(map[string]any{"total_count": 1, "repositories": []any{repo}})
		case "/graphql":
			tips.Add(1)
			ref := map[string]any{"prefix": "refs/heads/", "name": "main", "target": map[string]any{"__typename": "Commit", "oid": tip.Load()}}
			node := map[string]any{"id": "NODE", "nameWithOwner": "example/app", "visibility": "PUBLIC", "ref": ref, "serving": map[string]any{"__typename": "Commit", "oid": sha}}
			_ = write(map[string]any{"data": map[string]any{"node": node}})
		default:
			t.Errorf("unexpected GitHub request %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(server.Close)
	t.Setenv("EVS_GITHUB_API_URL", server.URL)
	f.enable(t)
	sweep := func() {
		t.Helper()
		_, err := f.DB.Exec("UPDATE hosting_push_sources SET next_check_at=now() WHERE tenant_id=$1", f.tenant)
		require.NoError(t, err)
		before, metas, reads := anonymous.Load(), metadata.Load(), tips.Load()
		err = f.sweepPushSources(ctx, f.DB, f.tenant)
		if err != nil {
			require.ErrorIs(t, err, sql.ErrNoRows)
		}
		t.Logf("anonymous GitHub calls in sweep: %d", anonymous.Load()-before)
		require.Zero(t, anonymous.Load()-before, "anonymous GitHub calls per sweep")
		require.Equal(t, metas+1, metadata.Load())
		require.Equal(t, reads+1, tips.Load())
	}
	sweep()
	sweep()
	require.Zero(t, anonymous.Load())
	require.Zero(t, f.count(t, countWaiting))
	g := f.runtime()
	next := strings.Repeat("b", 40)
	tip.Store(next)
	sweep()
	require.Equal(t, 1, f.count(t, countWaiting))
	require.NoError(t, f.admitNextPush(ctx, f.DB, f.tenant))
	require.EqualValues(t, 1, anonymous.Load())
	j := f.claimPush(t)
	f.process(ctx, j)
	require.Equal(t, j.Key, f.status(t).Active)
	require.Equal(t, []string{next}, g.fetched)
	require.EqualValues(t, 1, anonymous.Load(), "checkout and promotion must use scoped requests")
	sweep()
	t.Logf("anonymous GitHub calls including admission, checkout and promotion: %d", anonymous.Load())
}
