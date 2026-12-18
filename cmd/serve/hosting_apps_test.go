package serve

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox/apps"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

const hostingApp = "/v1/sandbox/instances/one-main/app"

type appWrite struct {
	name, method, suffix, body string
	status                     int
}

var appWrites = []appWrite{
	{"port", "POST", "", `{"public":true,"port":3000}`, 200},
	{"source", "POST", "", `{"public":true,"port":3000,"keep_running":true,"source":{"start":"run"}}`, 200},
	{"pool", "POST", "", `{"public":true,"port":3000,"keep_running":true,"source":{"repo":"sample/app","start":"run","pool":["one-peer"]}}`, 200},
	{"worker", "POST", "", `{"public":false,"worker":true,"keep_running":true,"source":{"start":"run"}}`, 200},
	{"variables", "POST", "", `{"public":true,"port":3000,"keep_running":true,"source":{"start":"run"},"variables":{"set":[{"name":"KEY","secret":true,"value":"DO_NOT_RETURN"}]}}`, 200},
	{"redeploy", "POST", "", `{"public":true,"port":3001,"redeploy":"live","variables":{"set":[{"name":"KEY","secret":true,"value":"DO_NOT_RETURN"}]}}`, 200},
	{"rollback", "POST", "", `{"public":true,"port":3001,"rollback":"live"}`, 200},
	{"domain", "POST", "", `{"domain":"shop.example.org"}`, 200},
	{"clear-domain", "POST", "", `{"domain":""}`, 200},
	{"detach", "POST", "/variables/detach", `{"version":"current","remove":["DATABASE_URL"]}`, 204},
	{"unpublish", "DELETE", "", "", 200},
}

type hostingDNS string

func (d hostingDNS) LookupTXT(context.Context, string) ([]string, error) {
	return []string{"everstack=" + string(d)}, nil
}
func (d hostingDNS) LookupCNAME(context.Context, string) (string, error) {
	return string(d) + ".preview.test.", nil
}

func (h *hostingHTTP) prepare(t *testing.T, op appWrite) string {
	t.Helper()
	db := h.store.DB
	pgscratch.MustExec(t, db, "DELETE FROM sandbox_apps", "DELETE FROM sandbox_app_private_machines")
	switch op.name {
	case "redeploy", "rollback", "domain", "clear-domain", "unpublish":
		pgscratch.MustExec(t, db, `INSERT INTO sandbox_apps(sandbox_id,tenant_id,incarnation,run_id,label,port,health_path,keep_running,
 published,revision,active_release) SELECT id,'one',workspace_incarnation,workspace_run_id,'app-'||md5(id),3000,'/',true,true,1,'live'
 FROM sandbox_instances WHERE id='one-main';
 INSERT INTO sandbox_app_releases(id,app_label,spec,state,commit_sha)
 SELECT 'live',label,'{"repo":"sample/app","start":"run","Port":3000,"Health":"/"}','live',repeat('a',40) FROM sandbox_apps`)
		var label string
		require.NoError(t, db.Get(&label, "SELECT label FROM sandbox_apps"))
		h.apps.DNS = hostingDNS(label)
	case "detach":
		var id string
		require.NoError(t, db.Get(&id, `SELECT id FROM sandbox_app_services WHERE tenant_id='one'`))
		ctx := hostingCallers[0].context(t.Context(), "one")
		secret := true
		_, err := h.apps.Deploy(ctx, "one", "one-main", apps.Request{Public: true, KeepRunning: true, Port: 3000, Source: &apps.Source{Start: "run"},
			Variables: &apps.VariablePatch{Set: []apps.VariableInput{{Name: "DATABASE_URL", Secret: &secret, ServiceID: id}}}})
		require.NoError(t, err)
		values, err := h.apps.Variables(ctx, "one", "one-main")
		require.NoError(t, err)
		require.NoError(t, h.apps.Unpublish(ctx, "one", "one-main"))
		return strings.Replace(op.body, "current", values.Version, 1)
	}
	return op.body
}

type hostingMinimumOverride int

func (m hostingMinimumOverride) MinimumOverride(context.Context, *sqlx.Tx, string, string) (int, bool, error) {
	return int(m), m > 0, nil
}

func TestHostingReleaseConflicts(t *testing.T) {
	h := hostingFixture(t)
	h.place(t, "one", h.create(t, "one"))
	ctx := hostingCallers[0].context(t.Context(), "one")
	h.apps.ReleaseGuards.Add("test", func(context.Context, *sqlx.Tx, apps.ReleaseCheck) error {
		return fmt.Errorf("DO_NOT_RETURN: %w", &projects.Conflict{Code: "review_required", Message: "Review the settings."})
	})
	const body = `{"public":true,"port":3000,"keep_running":true,"source":{"start":"run"}}`
	require.JSONEq(t, `{"code":"review_required","error":"Review the settings."}`, h.call(t, ctx, "POST", hostingApp, body, 409))
	h.apps.ScaleOverrides = hostingMinimumOverride(2)
	require.Contains(t, h.call(t, ctx, "POST", hostingApp, body, 409), `"code":"scale_overridden"`)
	var count int
	require.NoError(t, h.store.DB.Get(&count, "SELECT count(*) FROM sandbox_app_releases"))
	require.Zero(t, count)
}

func TestHostingProductionWrites(t *testing.T) {
	h := hostingFixture(t)
	h.place(t, "one", h.create(t, "one"))
	for _, op := range appWrites {
		for _, c := range hostingCallers {
			t.Run(op.name+"/"+c.name, func(t *testing.T) {
				body := h.prepare(t, op)
				allow := c.production && (op.method != "DELETE" || c.remove)
				h.call(t, c.context(t.Context(), "one"), op.method, hostingApp+op.suffix, body, wantAccess(allow, op.status))
			})
		}
	}
	for _, op := range appWrites {
		t.Run(op.name+"/cross-site", func(t *testing.T) {
			body := h.prepare(t, op)
			h.call(t, hostingCallers[0].context(t.Context(), "one"), op.method, hostingApp+op.suffix, body, 403,
				"Cookie", "session=test", "Origin", "https://other.example.com")
		})
	}
}

func TestHostingExistingAppCompatibility(t *testing.T) {
	h := hostingFixture(t)
	for _, mode := range []string{"unplaced", "flag-off"} {
		if mode == "flag-off" {
			h.prepare(t, appWrites[0])
			h.place(t, "one", h.create(t, "one"))
			h.apps.Projects = nil
		}
		for _, op := range appWrites {
			for _, c := range []hostingCaller{hostingCallers[2], hostingCallers[4]} {
				t.Run(fmt.Sprintf("%s/%s/%s", mode, op.name, c.name), func(t *testing.T) {
					body := h.prepare(t, op)
					status := op.status
					if op.name == "worker" && mode == "flag-off" {
						status = 400
					}
					if c.name == "key" {
						switch op.name {
						case "variables", "redeploy":
							status = 403
						case "detach":
							status = 404
						}
					}
					h.call(t, c.context(t.Context(), "one"), op.method, hostingApp+op.suffix, body, status)
				})
			}
		}
	}
}

func TestHostingReplicaWrites(t *testing.T) {
	h := hostingFixture(t)
	h.place(t, "one", h.create(t, "one"))
	h.prepare(t, appWrite{name: "unpublish"})
	pgscratch.MustExec(t, h.store.DB, `INSERT INTO sandbox_app_targets(sandbox_id,release_id,incarnation,run_id,position,wanted)
 SELECT id,'live',workspace_incarnation,workspace_run_id,1,true FROM sandbox_instances WHERE id='one-peer'`)
	for _, c := range hostingCallers {
		if c.production {
			continue
		}
		for _, op := range appWrites {
			t.Run(c.name+"/"+op.name, func(t *testing.T) {
				path := "/v1/sandbox/instances/one-peer/app"
				h.call(t, c.context(t.Context(), "one"), op.method, path+op.suffix, op.body, 403)
			})
		}
	}
}

func TestHostingExistingAppReads(t *testing.T) {
	h := hostingFixture(t)
	h.place(t, "one", h.create(t, "one"))
	h.prepare(t, appWrite{name: "unpublish"})
	for _, c := range hostingCallers {
		t.Run(c.name, func(t *testing.T) {
			ctx := c.context(t.Context(), "one")
			for _, suffix := range []string{"", "?capabilities=1", "/variables", "/releases/live", "/releases/live/logs"} {
				status := 200
				if suffix == "/variables" && !c.write {
					status = 503 // The existing variables API requires sandbox write access.
				}
				h.call(t, ctx, "GET", hostingApp+suffix, "", status)
				h.call(t, ctx, "GET", "/v1/sandbox/instances/two-main/app"+suffix, "", 404)
			}
		})
	}
}
