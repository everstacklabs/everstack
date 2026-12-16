package github_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/github"
	"github.com/everstacklabs/everstack/internal/github/githubtest"
	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/require"
)

func TestPushHookScopeAndDelivery_Postgres(t *testing.T) {
	_, store, _ := accessFixture(t)
	legacy, err := github.NewApp(11, githubtest.KeyPEM(), "legacy")
	require.NoError(t, err)
	h := github.NewWebhookHandler(legacy, store)
	var seen []github.PushRef
	h.OnPush = func(_ context.Context, ref github.PushRef, delivery string) {
		require.NotEmpty(t, delivery)
		seen = append(seen, ref)
	}
	send := func(key, secret, delivery, body string) int {
		t.Helper()
		r := httptest.NewRequest("POST", "/webhooks/github", strings.NewReader(body))
		if key != "" {
			r = mux.SetURLVars(r, map[string]string{"webhook_key": key})
		}
		mac := hmac.New(sha256.New, []byte(secret))
		_, _ = mac.Write([]byte(body))
		r.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-GitHub-Event", "push")
		r.Header.Set("X-GitHub-Delivery", delivery)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	id := uuid.NewString()
	body := `{"installation":{"id":601},"repository":{"id":30,"full_name":"untrusted"},"ref":"refs/heads/Team/Main","after":"ignored","deleted":true}`
	require.Equal(t, 401, send("hook-22", "legacy", id, body))
	require.Equal(t, 200, send("", "legacy", id, body))
	require.Equal(t, 200, send("hook-22", "whsec-22", id, body))
	require.Equal(t, 200, send("hook-22", "whsec-22", id, body))
	require.Equal(t, 200, send("hook-22", "whsec-22", uuid.NewString(), strings.Replace(body, "heads/", "tags/", 1)))
	require.Equal(t, 413, send("hook-22", "whsec-22", uuid.NewString(), strings.Repeat("a", 257*1024)))
	require.Equal(t, []github.PushRef{{TenantKey: "org-a", AppID: 22, InstallationID: 601, RepositoryID: 30, Branch: "Team/Main"}}, seen)
}

func TestPushRepositoryIdentity_Postgres(t *testing.T) {
	_, store, _ := accessFixture(t)
	var minted, revoked, read, meta, anonymous atomic.Int32
	var mode atomic.Value
	mode.Store("normal")
	sha := strings.Repeat("a", 40)
	repo := map[string]any{"id": 30, "node_id": "NODE", "full_name": "acme/renamed", "private": false}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		write := func(v any) {
			if err := json.NewEncoder(w).Encode(v); err != nil {
				t.Error(err)
			}
		}
		switch r.URL.Path {
		case "/app/installations/601/access_tokens":
			if mode.Load() == "denied" {
				http.Error(w, "private error text", 403)
				return
			}
			var in struct {
				IDs         []int64  `json:"repository_ids"`
				Names       []string `json:"repositories"`
				Permissions map[string]string
			}
			if json.NewDecoder(r.Body).Decode(&in) != nil || len(in.IDs) != 1 || in.IDs[0] != 30 || in.Names != nil {
				t.Error("expected exactly the approved numeric repository ID")
				w.WriteHeader(400)
				return
			}
			token := "contents"
			if in.Permissions["contents"] == "" {
				token = "metadata"
				meta.Add(1)
			}
			if mode.Load() == "broad" {
				in.Permissions["issues"] = "write"
			}
			minted.Add(1)
			w.WriteHeader(201)
			write(map[string]any{"token": token, "expires_at": time.Now().Add(time.Hour), "permissions": in.Permissions, "repositories": []any{repo}})
		case "/installation/token":
			revoked.Add(1)
			w.WriteHeader(204)
		case "/installation/repositories":
			if mode.Load() == "transfer" {
				write(map[string]any{"total_count": 0})
				return
			}
			write(map[string]any{"total_count": 1, "repositories": []any{repo}})
		case "/repositories/30":
			if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer metadata" {
				t.Error("visibility requires the repository-scoped metadata credential")
			}
			switch mode.Load() {
			case "private":
				write(map[string]any{"id": 30, "full_name": "acme/renamed", "private": true})
			case "internal":
				write(map[string]any{"id": 30, "full_name": "acme/renamed", "private": false, "visibility": "internal"})
			case "missing private":
				write(map[string]any{"id": 30, "full_name": "acme/renamed"})
			case "outage":
				http.Error(w, "private error text", 503)
			case "replacement":
				write(map[string]any{"id": 31, "full_name": "acme/renamed", "private": false})
			default:
				write(repo)
			}
		case "/repos/acme/renamed":
			if r.Header.Get("Authorization") != "" {
				t.Error("admission confirmation must be anonymous")
			}
			anonymous.Add(1)
			switch mode.Load() {
			case "not public":
				w.WriteHeader(404)
			case "anonymous outage":
				http.Error(w, "private error text", 503)
			case "reused name":
				write(map[string]any{"id": 31, "full_name": "acme/renamed", "private": false})
			default:
				write(repo)
			}
		case "/graphql":
			read.Add(1)
			var in struct{ Variables map[string]string }
			if json.NewDecoder(r.Body).Decode(&in) != nil || in.Variables["id"] != "NODE" || in.Variables["ref"] != "refs/heads/Team/Main" {
				t.Error("wrong ref or node lookup")
				w.WriteHeader(400)
				return
			}
			obj := map[string]any{"oid": sha, "__typename": "Commit"}
			ref := map[string]any{"prefix": "refs/heads/", "name": "Team/Main", "target": obj}
			node := map[string]any{"id": "NODE", "nameWithOwner": "acme/renamed", "visibility": "PUBLIC", "ref": ref, "serving": obj}
			switch mode.Load() {
			case "changed visibility":
				node["visibility"] = "PRIVATE"
			case "deleted":
				node["ref"] = nil
			case "partial":
				delete(node, "ref")
			case "tag":
				ref["prefix"] = "refs/tags/"
			case "wrong node":
				node["id"] = "other"
			case "wrong sha":
				obj["oid"] = "branch"
			}
			write(map[string]any{"data": map[string]any{"node": node}})
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(server.Close)
	t.Setenv("EVS_GITHUB_API_URL", server.URL)
	q := github.PushLookup{Instance: "one", Organization: "org-a", Ref: github.PushRef{InstallationID: 601, RepositoryID: 30, Branch: "Team/Main"}, ServingCommit: sha}
	head, err := store.OpenPushRepository(t.Context(), q)
	require.NoError(t, err)
	require.Equal(t, "acme/renamed", head.FullName)
	require.Equal(t, sha, head.SHA)
	require.Nil(t, head.Access)
	require.EqualValues(t, 1, meta.Load())
	q.Ref = head.Ref
	q.ServingCommit = ""
	for m, want := range map[string]error{
		"private": github.ErrPushPrivate, "internal": github.ErrPushPrivate,
		"missing private": github.ErrRepositoryAccess, "outage": github.ErrRepositoryAccess, "replacement": github.ErrPushBinding,
	} {
		mode.Store(m)
		_, err = store.OpenPushRepository(t.Context(), q)
		require.ErrorIs(t, err, want, m)
		require.NotContains(t, err.Error(), "private error text")
	}
	require.EqualValues(t, 1, minted.Load()-meta.Load(), "no contents requests without public metadata")
	require.EqualValues(t, 1, read.Load())
	require.Zero(t, anonymous.Load())
	q.Admission = true
	for m, want := range map[string]error{
		"not public": github.ErrPushPrivate, "anonymous outage": github.ErrRepositoryAccess, "reused name": github.ErrPushBinding,
	} {
		mode.Store(m)
		_, err = store.OpenPushRepository(t.Context(), q)
		require.ErrorIs(t, err, want, m)
		require.NotContains(t, err.Error(), "private error text")
	}
	require.EqualValues(t, 3, anonymous.Load(), "unsuccessful confirmations cannot be cached")
	mode.Store("normal")
	for range 2 {
		head, err = store.OpenPushRepository(t.Context(), q)
		require.NoError(t, err)
		require.Nil(t, head.Access)
	}
	require.EqualValues(t, 4, anonymous.Load(), "share only a positive result within one source")
	for _, m := range []string{"private", "changed visibility"} {
		mode.Store(m)
		_, err = store.OpenPushRepository(t.Context(), q)
		require.ErrorIs(t, err, github.ErrPushPrivate, m)
	}
	sibling := q
	sibling.Instance = "two"
	mode.Store("not public")
	_, err = store.OpenPushRepository(t.Context(), sibling)
	require.ErrorIs(t, err, github.ErrPushPrivate)
	require.EqualValues(t, 5, anonymous.Load(), "sibling instances never share anonymous checks")
	q.PrivateAllowed = true
	mode.Store("deleted")
	head, err = store.OpenPushRepository(t.Context(), q)
	require.NoError(t, err)
	require.True(t, head.Missing)
	require.Nil(t, head.Access)
	for _, m := range []string{"denied", "broad", "transfer", "partial", "tag", "wrong node", "wrong sha"} {
		mode.Store(m)
		_, err = store.OpenPushRepository(t.Context(), q)
		require.Error(t, err, m)
		require.NotContains(t, err.Error(), "private error text")
	}
	mode.Store("normal")
	for range 2 {
		head, err = store.OpenPushRepository(t.Context(), q)
		require.NoError(t, err)
		require.NotNil(t, head.Access)
		head.Access.Close(t.Context())
	}
	require.Equal(t, minted.Load(), revoked.Load())
	require.EqualValues(t, 5, anonymous.Load())
	before := minted.Load()
	q.Organization = "org-b"
	_, err = store.OpenPushRepository(t.Context(), q)
	require.ErrorIs(t, err, github.ErrPushBinding)
	q.Organization = "org-a"
	require.NoError(t, store.SuspendInstallation(t.Context(), 601))
	_, err = store.OpenPushRepository(t.Context(), q)
	require.ErrorIs(t, err, github.ErrPushBinding)
	require.Equal(t, before, minted.Load())
}

func TestPushBranches(t *testing.T) {
	for _, name := range []string{"", "-unsafe", "foo..bar", "a//b", "main.lock", "a/", ".issue", "foo@{x", "a b", "refs\n"} {
		require.False(t, github.ValidPushBranch(name), fmt.Sprintf("%q", name))
	}
	require.True(t, github.ValidPushBranch("team/Feature-X"))
}
