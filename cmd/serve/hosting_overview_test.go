package serve

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/google/uuid"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/stretchr/testify/require"
)

func TestHostingOverviewRoute(t *testing.T) {
	h := hostingFixture(t)
	p := h.create(t, "one")
	owner := hostingCallers[0].context(t.Context(), "one")
	viewer := hostingCallers[3].context(t.Context(), "one")
	const path = "/v1/hosting/projects/shop-one/environments/production"
	read := func(ctx context.Context) map[string]any {
		t.Helper()
		var response map[string]any
		require.NoError(t, json.Unmarshal([]byte(h.call(t, ctx, "GET", path, "", 200)), &response))
		for _, panel := range []string{"spend", "traffic", "issues"} {
			require.NotContains(t, response, panel)
		}
		return response
	}
	require.NotContains(t, read(owner), "activity")
	placements := "/v1/hosting/projects/" + p.ID + "/environments/" + p.ProductionID + "/placements"
	var placed struct {
		Component string `json:"component_id"`
	}
	require.NoError(t, json.Unmarshal([]byte(h.call(t, owner, "POST", placements, `{"name":"Web","slug":"web","revision":1,"sandbox_id":"one-main"}`, 200)), &placed))
	require.NotEmpty(t, placed.Component)
	h.call(t, hostingCallers[0].context(t.Context(), "two"), "GET", path, "", 404)
	h.call(t, hostingCallers[4].context(t.Context(), "one"), "GET", path, "", 403)
	added := read(viewer)
	require.Contains(t, added, "activity")
	events := added["activity"].([]any)
	require.Len(t, events, 1)
	first := events[0].(map[string]any)
	require.Equal(t, "resource_added", first["action"])
	require.Equal(t, "one-main", first["sandbox_id"])
	require.Equal(t, "sandbox", first["resource_kind"])
	require.Equal(t, "Web", first["component_name"])
	require.Equal(t, placed.Component, first["component_id"])
	for _, field := range []string{"actor_name", "id", "occurred_at"} {
		require.NotEmpty(t, first[field])
	}
	require.NotContains(t, first, "actor_id")

	h.call(t, owner, "DELETE", placements+"/"+placed.Component, `{"revision":2}`, 200)
	events = read(owner)["activity"].([]any)
	require.Len(t, events, 2)
	require.Equal(t, "resource_removed", events[0].(map[string]any)["action"])
	require.Equal(t, first["id"], events[1].(map[string]any)["id"])
	for _, event := range events {
		require.NotContains(t, event, "sandbox_id")
	}
	pgscratch.MustExec(t, h.store.DB, "UPDATE sandbox_instances SET workspace_incarnation='replacement' WHERE id='one-main'")
	require.NotContains(t, read(owner), "activity", "reusing a removed machine ID must not revive its old history")
}

func TestHostingOverviewActor(t *testing.T) {
	policy, org, tokens := hostingPolicy(t)
	h := hostingFixtureWithTokens(t, tokens, policy)
	h.store.Accounts = policy
	p := h.create(t, "one")
	user := uuid.NewString()
	pgscratch.MustExec(t, policy, "ALTER TABLE everstack.users ADD COLUMN name text")
	_, err := policy.Exec(`INSERT INTO everstack.users(id,name,email) VALUES($1,'Alex Rivera','DO_NOT_RETURN')`, user)
	require.NoError(t, err)
	_, err = policy.Exec(`INSERT INTO everstack.organization_members VALUES($1,$2,'admin')`, user, org)
	require.NoError(t, err)
	token, err := tokens.Issue(deviceauth.Identity{UserID: user, OrganizationID: org, InstanceID: "one", ClientID: "evs-cli"})
	require.NoError(t, err)
	h.call(t, t.Context(), "POST", "/v1/hosting/projects/"+p.ID+"/environments/"+p.ProductionID+"/placements",
		`{"name":"Site","slug":"site","sandbox_id":"one-main","revision":1}`, 200, "Authorization", "Bearer "+token)
	read := func() string {
		t.Helper()
		body := h.call(t, t.Context(), "GET", "/v1/hosting/projects/shop-one/environments/production", "", 200, "Authorization", "Bearer "+token)
		require.NotContains(t, body, user)
		return body
	}
	require.Contains(t, read(), `"actor_name":"Alex Rivera"`)
	pgscratch.MustExec(t, policy, `UPDATE everstack.users SET name='DO_NOT_RETURN@example.test'`)
	require.Contains(t, read(), `"actor_name":"Unknown"`)
	// A user in a different organization, even if known to the identity
	// service, is not an authorized source for the display name.
	other := uuid.NewString()
	_, err = policy.Exec(`INSERT INTO everstack.users(id,name) VALUES($1,'DO_NOT_RETURN')`, other)
	require.NoError(t, err)
	_, err = policy.Exec(`INSERT INTO everstack.organization_members VALUES($1,gen_random_uuid(),'owner')`, other)
	require.NoError(t, err)
	_, err = h.store.DB.Exec(`UPDATE hosting_activity SET actor_id=$1 WHERE tenant_id='one'`, other)
	require.NoError(t, err)
	require.Contains(t, read(), `"actor_name":"Unknown"`)
}

func TestHostingOverviewPoolTraffic(t *testing.T) {
	h := hostingFixture(t)
	h.productionPool(t)
	db := h.store.DB
	pgscratch.MustExec(t, db, `
 UPDATE sandbox_apps SET custom_domain='shop.example.com',verified_until=now()+interval '1 day';
 UPDATE hosting_placements SET placed_at=now()-interval '1 hour';`)
	var label, placement string
	require.NoError(t, db.QueryRow(`SELECT a.label,h.placement_id FROM sandbox_apps a JOIN hosting_placements h ON h.sandbox_id=a.sandbox_id WHERE a.sandbox_id='one-main'`).Scan(&label, &placement))
	provider := sdktrace.NewTracerProvider()
	defer provider.Shutdown(context.Background())
	h.store.IssueTracer = provider.Tracer("test")
	r := h.store.NewRequestRecorder()
	defer r.Stop()
	for i, id := range []string{"one-main", "one-peer"} {
		_, err := db.Exec(`UPDATE sandbox_app_targets SET ready_until=CASE WHEN sandbox_id=$1 THEN now()+interval '1 minute' END`, id)
		require.NoError(t, err)
		m, err := h.apps.Resolve(t.Context(), []string{label, "shop.example.com"}[i])
		require.NoError(t, err)
		require.Equal(t, id, m.SandboxID)
		require.Equal(t, placement, m.HostingPlacementID)
		raw, err := json.Marshal(m)
		require.NoError(t, err)
		require.NotContains(t, string(raw), placement)
		r.RecordRequest(m.TenantID, m.HostingPlacementID, time.Now().Add(-2*time.Minute), time.Duration(15+100*i)*time.Millisecond, []int{200, 500}[i])
	}
	r.Stop()
	owner := hostingCallers[0].context(t.Context(), "one")
	const path = "/v1/hosting/projects/shop-one/environments/production"
	body := h.call(t, owner, "GET", path, "", 200)
	var response struct {
		Traffic struct {
			P50     float64 `json:"p50_response_ms"`
			Minutes []struct {
				Requests int
				Failed   int `json:"failed_requests"`
			} `json:"minutes"`
		} `json:"traffic"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &response))
	require.Len(t, response.Traffic.Minutes, 60)
	require.Equal(t, 65.0, response.Traffic.P50)
	var count, failed int
	for _, m := range response.Traffic.Minutes {
		count += m.Requests
		failed += m.Failed
	}
	require.Equal(t, 2, count)
	require.Equal(t, 1, failed)
	require.NotContains(t, body, placement)
	require.NotContains(t, body, `"issues"`)
	decision, ok := entryaccess.RequestDecision(owner)
	require.True(t, ok)
	decision.Perms["issues.read"] = struct{}{}
	body = h.call(t, entryaccess.WithDecision(owner, decision), "GET", path, "", 200)
	require.Contains(t, body, `"issues":{"as_of":`)
	require.Contains(t, body, `"open_count":1`)

	h.apps.Projects = nil
	pgscratch.MustExec(t, db, "ALTER TABLE hosting_placements RENAME TO disabled_placements")
	m, err := h.apps.Resolve(t.Context(), label)
	require.NoError(t, err)
	require.Empty(t, m.HostingPlacementID)
}
