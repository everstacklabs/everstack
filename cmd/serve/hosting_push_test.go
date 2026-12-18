package serve

import (
	"context"
	"testing"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox/apps"
	"github.com/stretchr/testify/require"
)

func TestPushRolloutIntersection(t *testing.T) {
	ids := projects.Instances{"one": {}, "two": {}}
	t.Setenv("EVS_SANDBOX_APPS_CANARY_TENANT", "")
	t.Setenv("EVS_HOSTING_PUSH_DEPLOYS_ENABLED", "")
	require.Empty(t, pushInstancesFromEnv(ids))
	t.Setenv("EVS_HOSTING_PUSH_DEPLOYS_ENABLED", "true")
	require.Empty(t, pushInstancesFromEnv(nil))
	require.Equal(t, ids, pushInstancesFromEnv(ids))
	t.Setenv("EVS_SANDBOX_APPS_CANARY_TENANT", "other")
	require.Empty(t, pushInstancesFromEnv(ids))
	t.Setenv("EVS_SANDBOX_APPS_CANARY_TENANT", "two")
	require.Equal(t, projects.Instances{"two": {}}, pushInstancesFromEnv(ids))
}

func TestHostingPushRoutes(t *testing.T) {
	h := hostingFixture(t)
	const path = "/v1/hosting/apps/one-main/push-deploy"
	login := func(i int, tenant string) context.Context {
		ctx := hostingCallers[i].context(t.Context(), tenant)
		if d, ok := entryaccess.RequestDecision(ctx); ok {
			d.PlatformUserID = d.UserID
			return entryaccess.WithDecision(ctx, d)
		}
		return ctx
	}
	owner := login(0, "one")
	h.call(t, owner, "PUT", path, "{", 404)
	h.call(t, owner, "GET", path, "", 404)
	h.apps.Push = &apps.PushDeploys{Retention: func(context.Context) (bool, error) { return false, nil }}
	for _, method := range []string{"GET", "PUT"} {
		h.call(t, login(4, "unlisted"), method, path, "{", 404)
		h.call(t, login(0, "two"), method, path, "{", 404)
		h.call(t, login(4, "one"), method, path, "", 403)
	}
	h.call(t, owner, "PUT", path, "{}", 403, "Origin", "https://other.test", "Cookie", "session=test")
	h.call(t, login(2, "one"), "PUT", path, "{", 403)
	h.call(t, contextkeys.WithAgentHop(owner, 1), "PUT", path, "{", 403)
	for _, body := range []string{
		`{"tenant_id":"two"}`, `{}{}`, `{"enabled":"yes"}`, `{"enabled":true}`,
		`{"enabled":false,"expected_revision":1,"enabled":true}`,
		`{"enabled":false,"expected_revision":1,"Enabled":true}`,
		`{"enabled":false,"expected_revision":1,"branch":null}`,
		`{"enabled":false,"expected_revision":1,"marker":{}}`,
		`{"enabled":false,"expected_revision":1}{}`,
	} {
		h.call(t, owner, "PUT", path, body, 400)
	}
	// Disabling needs no platform recheck. This machine has no app yet.
	h.call(t, owner, "PUT", path, `{"enabled":false,"expected_revision":1}`, 404)
	h.call(t, owner, "GET", path, "", 404)
	h.place(t, "one", h.create(t, "one"))
	pgscratch.MustExec(t, h.store.DB, `INSERT INTO sandbox_apps(sandbox_id,tenant_id,incarnation,run_id,label,port,health_path,keep_running,published,revision,active_release)
 VALUES ('one-main','one','inc-one-main','run-one-main','app-'||md5('one-main'),3000,'/',true,true,1,'live');
 INSERT INTO sandbox_app_releases(id,app_label,spec,state,commit_sha) VALUES('live','app-'||md5('one-main'),
 '{"Port":3000,"Health":"/","repo":"example/app","ref":"main","start":"node app","Machines":[{"ID":"one-main","Incarnation":"inc-one-main"}]}','live',repeat('a',40))`)
	require.Contains(t, h.call(t, owner, "GET", path, "", 200), `"can_edit":true`)
	require.Contains(t, h.call(t, login(2, "one"), "GET", path, "", 200), `"can_edit":false`)
	h.apps.CanaryTenant = "two"
	h.call(t, owner, "PUT", path, "{", 404)
}
