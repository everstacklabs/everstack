package apps

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/github"
	"github.com/everstacklabs/everstack/internal/github/githubtest"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/require"
)

func (f *pushFixture) gitHubApp(t *testing.T) (*github.Store, string, string) {
	t.Helper()
	githubtest.CredentialEnv(t)
	for _, dir := range []string{"github_integrations_20260214000000", "github_manifest_apps_20260218000000"} {
		raw, err := os.ReadFile("../../database/migrations/sql/postgres/" + dir + "/up.sql")
		require.NoError(t, err)
		pgscratch.MustExec(t, f.DB, string(raw))
	}
	store := github.NewStore(f.DB)
	store.SetSharedGateway(true)
	secret, key := uuid.NewString(), uuid.NewString()
	_, err := store.UpsertTenantApp(t.Context(), f.org, 22, "app-a", "App A", githubtest.KeyPEM(), secret, key, "", "https://github.com/apps/app-a")
	require.NoError(t, err)
	return store, secret, key
}

func (f *pushFixture) signedPush(t *testing.T, other string) func(string) int {
	t.Helper()
	store, secret, key := f.gitHubApp(t)
	h := github.NewWebhookHandler(nil, store)
	h.OnPush = f.WakePush
	return func(body string) int {
		r := httptest.NewRequest(http.MethodPost, "/webhooks/github/"+key, strings.NewReader(body))
		r = mux.SetURLVars(r, map[string]string{"webhook_key": key})
		mac := hmac.New(sha256.New, []byte(secret))
		_, _ = mac.Write([]byte(body))
		r.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-GitHub-Event", "push")
		r.Header.Set("X-GitHub-Delivery", uuid.NewString())
		r.Header.Set("X-Tenant-ID", other)
		r.Header.Set("X-Instance-ID", other)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
}

// Include the whole app row (including its lease), routes, history, source,
// rules, runs and audit. A cross-instance write to any of them fails the test.
func (f *pushFixture) snapshot(t *testing.T, tenant string) string {
	t.Helper()
	var snapshot string
	err := f.DB.Get(&snapshot, `SELECT jsonb_build_array(to_jsonb(a),
 (SELECT jsonb_agg(to_jsonb(t) ORDER BY t.sandbox_id) FROM sandbox_app_targets t WHERE t.release_id=a.active_release),
 (SELECT jsonb_agg(to_jsonb(r) ORDER BY r.id) FROM sandbox_app_releases r WHERE r.app_label=a.label),
 (SELECT jsonb_agg(to_jsonb(s) ORDER BY s.source_id) FROM hosting_push_sources s WHERE s.tenant_id=$1),
 (SELECT jsonb_agg(to_jsonb(b) ORDER BY b.rule_id) FROM hosting_push_rules b WHERE b.tenant_id=$1),
 (SELECT jsonb_agg(to_jsonb(u) ORDER BY u.run_id) FROM hosting_push_runs u WHERE u.tenant_id=$1),
 (SELECT jsonb_agg(to_jsonb(e) ORDER BY e.event_id) FROM hosting_push_events e WHERE e.tenant_id=$1))::text
 FROM sandbox_apps a WHERE a.tenant_id=$1`, tenant)
	require.NoError(t, err)
	return snapshot
}

const testPushBody = `{"installation":{"id":601},"repository":{"id":30,"full_name":"example/app"},"ref":"refs/heads/main","after":"0000000000000000000000000000000000000000"}`

func TestPGPushSignedTenantIsolation(t *testing.T) {
	for _, scope := range []string{"different organization", "sibling instance"} {
		t.Run(scope, func(t *testing.T) {
			f := newPushFixture(t)
			ctx := t.Context()
			tenantB, orgB := uuid.NewString(), f.org
			if scope == "different organization" {
				orgB = uuid.NewString()
				f.platform.AddOrgMembership(t, uuid.MustParse(orgB), "owner")
			}
			loginB := f.addInstance(t, orgB, tenantB, "other")
			f.enable(t)
			b, err := f.GetPushSettings(loginB, tenantB, "other")
			require.NoError(t, err)
			change := pushChange(b)
			if orgB == f.org {
				_, err = f.PutPushSettings(loginB, tenantB, "other", change)
				require.ErrorIs(t, err, ErrPushConflict)
				change.Installation = "999"
				_, err = f.PutPushSettings(loginB, tenantB, "other", change)
				require.ErrorIs(t, err, ErrPushConflict)
				change.Branch = "sibling"
			}
			savedB, err := f.PutPushSettings(loginB, tenantB, "other", change)
			require.NoError(t, err)
			require.Equal(t, "30", savedB.Repository)
			send := f.signedPush(t, tenantB)
			// Only the signed hint may wake work during this test.
			for _, tenant := range []string{f.tenant, tenantB} {
				_, err = f.DB.Exec(`UPDATE hosting_push_sources SET last_check_at=NULL,next_check_at=now()+interval '1 hour' WHERE tenant_id=$1`, tenant)
				require.NoError(t, err)
				_, err = f.DB.Exec(`UPDATE sandbox_apps SET next_check=now()+interval '1 hour' WHERE tenant_id=$1`, tenant)
				require.NoError(t, err)
			}
			snapshot := f.snapshot(t, tenantB)
			start := len(f.remote.requests)
			g := f.runtime()
			tip := strings.Repeat("c", 40)
			f.remote.setTip(tip)
			require.Equal(t, 200, send(testPushBody))
			_, err = f.duePush(ctx, f.DB, tenantB)
			require.ErrorIs(t, err, sql.ErrNoRows)
			check, err := f.duePush(ctx, f.DB, f.tenant)
			require.NoError(t, err)
			require.Equal(t, f.org, check.src.Key)
			require.NotEmpty(t, check.src.Delivery)
			require.NoError(t, f.checkPush(ctx, f.DB, check))
			require.ErrorIs(t, f.admitNextPush(ctx, f.DB, tenantB), sql.ErrNoRows)
			require.NoError(t, f.admitNextPush(ctx, f.DB, f.tenant))
			j := f.claimPush(t)
			f.process(ctx, j)
			require.Equal(t, j.Key, f.status(t).Active)
			require.Equal(t, "served", f.lastEvent(t, j.Key).Transition)
			require.Equal(t, []string{tip}, g.fetched)
			require.NotEmpty(t, g.calls)
			for _, id := range g.calls {
				require.Equal(t, f.id, id)
			}
			require.GreaterOrEqual(t, len(f.remote.requests)-start, 4)
			for _, req := range f.remote.requests[start:] {
				require.Equal(t, f.tenant, req.Instance)
				require.Equal(t, f.org, req.Organization)
				require.Equal(t, f.org, req.Ref.TenantKey)
				require.Equal(t, "main", req.Ref.Branch)
			}
			require.Equal(t, snapshot, f.snapshot(t, tenantB))
			require.Zero(t, f.count(t, countWaiting))
		})
	}
}

func TestPGPushMissedDeliveryAndScopeLoss(t *testing.T) {
	f := newPushFixture(t)
	f.enable(t)
	send := f.signedPush(t, uuid.NewString())
	// Complete the initial check so the next timer is a minute away.
	f.observe(t, sha)
	require.Equal(t, 413, send(strings.Repeat("x", 257*1024)))
	ctx := t.Context()
	_, err := f.duePush(ctx, f.DB, f.tenant)
	require.ErrorIs(t, err, sql.ErrNoRows)
	// Timer discovers both the oversized push and one with no delivery.
	f.observe(t, strings.Repeat("a", 40))
	f.observe(t, strings.Repeat("b", 40))
	require.Equal(t, 1, f.count(t, countWaiting))
	g := f.runtime()
	before := len(f.remote.requests)
	delete(f.Projects.Instances, f.tenant)
	require.Equal(t, 200, send(testPushBody))
	require.ErrorIs(t, f.admitNextPush(ctx, f.DB, f.tenant), sql.ErrNoRows)
	require.Len(t, f.remote.requests, before)
	f.Projects.Instances[f.tenant] = struct{}{}
	for _, query := range []string{
		`UPDATE sandbox_instances SET instance_id=gen_random_uuid()::text WHERE instance_id=$1`,
		`UPDATE sandbox_instances SET workspace_incarnation=gen_random_uuid()::text WHERE instance_id=$1`,
	} {
		_, err = f.DB.Exec(query, f.tenant)
		require.NoError(t, err)
		require.NoError(t, f.admitNextPush(ctx, f.DB, f.tenant))
		require.Zero(t, f.count(t, countInFlight))
		require.Empty(t, g.calls)
		require.Len(t, f.remote.requests, before)
		_, err = f.DB.Exec(`UPDATE sandbox_instances SET instance_id=$1 WHERE id='main'`, f.tenant)
		require.NoError(t, err)
		_, err = f.DB.Exec("UPDATE hosting_push_runs SET next_attempt_at=now() WHERE tenant_id=$1", f.tenant)
		require.NoError(t, err)
	}
}
