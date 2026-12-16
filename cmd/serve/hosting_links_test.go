package serve

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/apps"
)

func linkRequest(service string) string {
	return fmt.Sprintf(`{"public":true,"port":3000,"keep_running":true,"source":{"repo":"sample/app","start":"run"},"variables":{"set":[{"name":"DATABASE_URL","secret":true,"service_id":%q}]}}`, service)
}

func (h *hostingHTTP) databaseID(t *testing.T) string {
	t.Helper()
	var id string
	require.NoError(t, h.store.DB.Get(&id, `SELECT id FROM sandbox_app_services WHERE tenant_id='one' AND kind='postgres'`))
	return id
}

// Save through the actual release transaction. Simulate its promotion
// without connecting to a runner or sending any credentials.
func (h *hostingHTTP) liveLink(t *testing.T, id, service string) (string, string) {
	t.Helper()
	ctx := hostingCallers[0].context(t.Context(), "one")
	h.call(t, ctx, "POST", strings.Replace(hostingApp, "one-main", id, 1), linkRequest(service), 200)
	v, err := h.apps.Variables(ctx, "one", id)
	require.NoError(t, err)
	var release string
	require.NoError(t, h.store.DB.Get(&release, `UPDATE sandbox_apps SET active_release=pending_release,pending_release=NULL,
 published=true,port=3000 WHERE tenant_id='one' AND sandbox_id=$1 RETURNING active_release`, id))
	_, err = h.store.DB.Exec(`UPDATE sandbox_app_releases SET state='live',commit_sha=repeat('a',40) WHERE id=$1`, release)
	require.NoError(t, err)
	return v.Version, release
}

func TestProductionDatabaseLinks(t *testing.T) {
	h := hostingFixture(t)
	service := h.databaseID(t)
	ctx := t.Context()
	owner := hostingCallers[0].context(ctx, "one")
	member := hostingCallers[2].context(ctx, "one")
	p := h.create(t, "one")
	h.call(t, member, "POST", hostingApp, linkRequest(service), 200)
	reset := func() { h.prepare(t, appWrite{}) }
	reset()
	_, err := h.store.Place(owner, "one", p.ID, p.ProductionID, projects.Placement{Revision: 1, Slug: "store", Name: "Store", ServiceID: service})
	require.NoError(t, err)
	for _, actor := range hostingCallers {
		t.Run(actor.name, func(t *testing.T) {
			reset()
			h.call(t, actor.context(ctx, "one"), "POST", hostingApp, linkRequest(service), wantAccess(actor.production, 200))
			if !actor.production {
				var count int
				require.NoError(t, h.store.DB.Get(&count, `SELECT (SELECT count(*) FROM sandbox_app_environment_services)
 + (SELECT count(*) FROM sandbox_app_environments) + (SELECT count(*) FROM sandbox_app_releases) + (SELECT count(*) FROM sandbox_app_private_machines)`))
				require.Zero(t, count)
			}
		})
	}
	reset()
	h.call(t, sandbox.WithAgentSandbox(owner), "POST", hostingApp, linkRequest(service), 403)
	h.call(t, owner, "POST", hostingApp, linkRequest(service), 403, "Cookie", "session=test", "Origin", "https://other.test")
	reset()
	version, release := h.liveLink(t, "one-main", service)
	makeRequest := func(change, extra string) string {
		return fmt.Sprintf(`{"public":true,"port":3001,"keep_running":true,%s,"variables":{"version":%q%s}}`, change, version, extra)
	}
	for _, tc := range []struct{ name, change, extra string }{
		{"source", `"source":{"repo":"sample/app","start":"new"}`, ""},
		{"replica", `"source":{"repo":"sample/app","start":"run","pool":["one-peer"]}`, ""},
		{"rollback", fmt.Sprintf(`"rollback":%q`, release), ""},
		{"redeploy", fmt.Sprintf(`"redeploy":%q`, release), `,"set":[{"name":"OTHER","value":"new","secret":false}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h.call(t, member, "POST", hostingApp, makeRequest(tc.change, tc.extra), 403)
			var active string
			require.NoError(t, h.store.DB.Get(&active, `SELECT active_release FROM sandbox_apps WHERE sandbox_id='one-main' AND pending_release IS NULL`))
			require.Equal(t, release, active)
			current, err := h.apps.Variables(member, "one", "one-main")
			require.NoError(t, err)
			require.Equal(t, version, current.Version)
		})
	}
	h.call(t, member, "POST", hostingApp, makeRequest(fmt.Sprintf(`"redeploy":%q`, release), `,"remove":["DATABASE_URL"]`), 200)
	reset()
	h.call(t, member, "POST", hostingApp+"/variables/detach", h.prepare(t, appWrite{name: "detach", body: `{"version":"current","remove":["DATABASE_URL"]}`}), 204)
	reset()
	// An unpublished removal may carry another saved link, but cannot
	// grant access to it or turn it into a new release.
	cache, err := h.apps.Databases.Create(owner, "one", "cache", "redis")
	require.NoError(t, err)
	_, err = h.store.DB.Exec("UPDATE sandbox_app_services SET status='ready',volume_uid='mock' WHERE tenant_id='one' AND id=$1", cache.ID)
	require.NoError(t, err)
	secret := true
	_, err = h.apps.Deploy(owner, "one", "one-main", apps.Request{Public: true, KeepRunning: true, Port: 3000, Source: &apps.Source{Start: "run"},
		Variables: &apps.VariablePatch{Set: []apps.VariableInput{
			{Name: "DATABASE_URL", Secret: &secret, ServiceID: service}, {Name: "REDIS_URL", Secret: &secret, ServiceID: cache.ID},
		}}})
	require.NoError(t, err)
	require.NoError(t, h.apps.Unpublish(member, "one", "one-main"))
	saved, err := h.apps.Variables(member, "one", "one-main")
	require.NoError(t, err)
	require.NoError(t, h.apps.DetachServices(member, "one", "one-main", apps.VariablePatch{Version: saved.Version, Remove: []string{"REDIS_URL"}}))
	var remaining []string
	require.NoError(t, h.store.DB.Select(&remaining, "SELECT service_id FROM sandbox_app_environment_services WHERE tenant_id='one'"))
	require.Equal(t, []string{service}, remaining)
	reset()
	h.apps.Projects = nil
	h.call(t, member, "POST", hostingApp, linkRequest(service), 200)
}

func TestDatabasePlacementConfirmation(t *testing.T) {
	h := hostingFixture(t)
	service := h.databaseID(t)
	db := h.store.DB
	pgscratch.MustExec(t, db, `UPDATE sandbox_instances SET name='alias-'||id WHERE instance_id='one'`)
	ctx := hostingCallers[0].context(t.Context(), "one")
	h.place(t, "one", h.create(t, "one"))
	h.liveLink(t, "one-main", service) // Already protected in another project.
	version, release := h.liveLink(t, "one-peer", service)
	// The saved environment no longer links this database, but a live
	// release still has it. Review that machine until promotion completes.
	h.call(t, ctx, "POST", strings.Replace(hostingApp, "one-main", "one-peer", 1), fmt.Sprintf(
		`{"public":true,"port":3001,"redeploy":%q,"variables":{"version":%q,"remove":["DATABASE_URL"]}}`, release, version), 200)
	p, err := h.store.Create(ctx, "one", "user", "db", "Database")
	require.NoError(t, err)
	path := projectRoot + "/" + p.ID + "/environments/" + p.ProductionID + "/placements"
	type review struct {
		Code        string
		Automations []map[string]string
		Fingerprint string
	}
	place := func(fingerprint string, want int) review {
		t.Helper()
		body := fmt.Sprintf(`{"revision":1,"name":"Store","slug":"db","service_id":%q`, service)
		if fingerprint != "" {
			body += fmt.Sprintf(`,"automation_fingerprint":%q`, fingerprint)
		}
		body += "}"
		var r review
		raw := h.call(t, ctx, "POST", path, body, want)
		require.NoError(t, json.Unmarshal([]byte(raw), &r))
		if want == 409 {
			require.Equal(t, "automation_confirmation_required", r.Code)
			require.Regexp(t, "^[a-f0-9]{64}$", r.Fingerprint)
		}
		return r
	}
	first := place("", 409)
	peer := map[string]string{"id": "one-peer", "kind": "linked_app", "name": "alias-one-peer"}
	require.Equal(t, []map[string]string{peer}, first.Automations)
	// A saved link by an unpublished app also needs confirmation.
	h.liveLink(t, "one-spare", service)
	require.NoError(t, h.apps.Unpublish(ctx, "one", "one-spare"))
	next := place(first.Fingerprint, 409)
	require.NotEqual(t, first.Fingerprint, next.Fingerprint)
	require.Equal(t, []map[string]string{peer, {"id": "one-spare", "kind": "linked_app", "name": "alias-one-spare"}}, next.Automations)
	place(next.Fingerprint, 200)
}

func TestConcurrentDatabaseLinkAndPlacement(t *testing.T) {
	h := hostingFixture(t)
	service := h.databaseID(t)
	p := h.create(t, "one")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	member := hostingCallers[2].context(ctx, "one")
	owner := hostingCallers[0].context(ctx, "one")
	tx, err := h.store.DB.BeginTxx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	var pid int
	require.NoError(t, tx.GetContext(ctx, &pid, `SELECT pg_backend_pid() FROM sandbox_app_services WHERE tenant_id='one' AND id=$1 FOR UPDATE`, service))
	var req apps.Request
	require.NoError(t, json.Unmarshal([]byte(linkRequest(service)), &req))
	linked := make(chan error, 1)
	go func() { _, err := h.apps.Deploy(member, "one", "one-main", req); linked <- err }()
	wait := func(query string, args ...any) {
		t.Helper()
		require.Eventually(t, func() bool {
			var waiting bool
			return h.store.DB.GetContext(ctx, &waiting, query, args...) == nil && waiting
		}, 3*time.Second, 10*time.Millisecond)
	}
	wait(`SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE datname=current_database() AND $1=ANY(pg_blocking_pids(pid)))`, pid)
	placed := make(chan error, 1)
	go func() {
		_, err := h.store.Place(owner, "one", p.ID, p.ProductionID, projects.Placement{Revision: 1, Name: "Store", Slug: "db", ServiceID: service})
		placed <- err
	}()
	wait(`SELECT EXISTS(SELECT 1 FROM pg_locks WHERE locktype='advisory' AND mode='ExclusiveLock' AND NOT granted
 AND database=(SELECT oid FROM pg_database WHERE datname=current_database()))`)
	require.NoError(t, tx.Commit())
	require.NoError(t, <-linked)
	var review *projects.AutomationConflict
	require.ErrorAs(t, <-placed, &review)
	require.Len(t, review.Automations, 1)
	require.Equal(t, "one-main", review.Automations[0].ID)
	require.Equal(t, "linked_app", review.Automations[0].Kind)

	// Reverse the order. Placement owns the grouping lock but cannot yet
	// lock the service row. The delayed release must see the new placement.
	tx, err = h.store.DB.BeginTxx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	require.NoError(t, tx.GetContext(ctx, &pid, `SELECT pg_backend_pid() FROM sandbox_app_services WHERE tenant_id='one' AND id=$1 FOR UPDATE`, service))
	go func() {
		_, err := h.store.Place(owner, "one", p.ID, p.ProductionID, projects.Placement{Revision: 1, Name: "Store", Slug: "db", ServiceID: service, AutomationFingerprint: review.Fingerprint})
		placed <- err
	}()
	wait(`SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE datname=current_database() AND $1=ANY(pg_blocking_pids(pid)))`, pid)
	go func() { _, err := h.apps.Deploy(member, "one", "one-peer", req); linked <- err }()
	wait(`SELECT EXISTS(SELECT 1 FROM pg_locks WHERE locktype='advisory' AND mode='ShareLock' AND NOT granted
 AND database=(SELECT oid FROM pg_database WHERE datname=current_database()))`)
	require.NoError(t, tx.Commit())
	require.NoError(t, <-placed)
	require.ErrorIs(t, <-linked, projects.ErrForbidden)
}
