package v1

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/apps"
	"github.com/everstacklabs/everstack/internal/sandbox/appservices"
	"github.com/everstacklabs/everstack/internal/sandbox/previewurl"
	"github.com/everstacklabs/everstack/internal/services/encryption"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/require"
)

type unusedDriver struct{ appservices.Driver }

func TestPGAppServicesAPIAndGuestReaders(t *testing.T) {
	db := sandboxAppDatabase(t)
	pgscratch.MustExec(t, db, `INSERT INTO sandbox_instances(id,tenant_id,session_id,backend,image,status) VALUES ('sb','one','session','firecracker-agent','test','running')`)
	manager := &sandbox.SandboxManager{}
	manager.SeedLiveInstancesForTest(map[string]*sandbox.Instance{"sb": {ID: "sb", Backend: "firecracker-agent", LifecycleState: sandbox.LifecycleRunning, Config: sandbox.InstanceConfig{TenantID: "one", SessionID: "session"}}})
	cipher, err := encryption.NewCredentialCipher("test", map[string]string{"test": strings.Repeat("x", 32)}, "", false)
	require.NoError(t, err)
	canWrite := true
	databases := &appservices.Manager{DB: db, Cipher: cipher, Driver: unusedDriver{}, Tenant: "one", Limit: 2, StorageGiB: 3,
		Authorize: func(_ context.Context, _ string, action appservices.Action) bool {
			return canWrite || action == appservices.View
		},
		CheckAccess: func(context.Context, string) (bool, error) { return true, nil }}
	svc := &apps.Service{DB: db, Cipher: cipher, Transport: testReleaseTransport{}, Databases: databases, Domain: previewurl.Config{BaseDomain: "preview.test", TLSEnabled: true},
		AllowVariables: func(context.Context, string) bool { return canWrite }}
	s := &Server{sandboxMgr: manager, sandboxApps: svc}
	manager.SetDBForTest(db)
	manager.SetReleaseAccess(svc.AllowVariables)
	manager.SeedSessionsForTest(map[string]*sandbox.Instance{"session": {ID: "sb", Config: sandbox.InstanceConfig{TenantID: "one", SessionID: "session"}}})
	r := mux.NewRouter()
	r.HandleFunc("/services", s.HandleAppServices)
	r.HandleFunc("/services/{service_id}", s.HandleAppServices)
	r.HandleFunc("/services/{service_id}/restore", s.HandleAppServices)
	r.Handle("/vm/{sandbox_id}/files", s.RequireSandboxOwnership(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })))
	r.PathPrefix("/vm/{sandbox_id}/app").Handler(s.RequireSandboxOwnership(http.HandlerFunc(s.HandleSandboxApp)))
	call := func(tenant, method, path, body string, status int) string {
		t.Helper()
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		ctx := contextkeys.WithTenantID(request.Context(), tenant)
		ctx = contextkeys.WithTenantAuthenticated(contextkeys.WithCloudUserID(ctx, "user"))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, request.WithContext(ctx))
		require.Equal(t, status, w.Code, "%s %s", method, path)
		if status < 300 && !strings.HasSuffix(path, "/files") {
			require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		}
		for _, sensitive := range []string{"password", "credential", "ciphertext", "postgresql://", "redis://", "evscred:"} {
			require.NotContains(t, w.Body.String(), sensitive)
		}
		return w.Body.String()
	}
	call("other", "GET", "/services", "", 404)
	call("one", "POST", "/services", `{"name":"primary","kind":"postgres","host":"custom"}`, 400)
	call("one", "POST", "/services", `{"name":"primary","kind":"postgres"}{}`, 400)
	var info appservices.Info
	require.NoError(t, json.Unmarshal([]byte(call("one", "POST", "/services", `{"name":"primary","kind":"postgres"}`, 200)), &info))
	require.Equal(t, "provisioning", info.Status)
	require.NotEmpty(t, info.ID)
	require.Contains(t, call("one", "GET", "/services", "", 200), `"storage_gib":3`)
	require.Contains(t, call("one", "GET", "/vm/sb/app?capabilities=1", "", 200), `"app_services":true`)
	const route = "/vm/sb/app"
	const vars = route + "/variables"
	body := `{"public":true,"keep_running":true,"port":3030,"source":{"start":"npm start"},"variables":{"version":"","set":[{"name":"DATABASE_URL","secret":true,"service_id":"` + info.ID + `"}]}}`
	call("one", "POST", route, body, 409)
	pgscratch.MustExec(t, db, `UPDATE sandbox_app_services SET status='ready',volume_uid='uid-'||id`)
	canWrite = false
	call("one", "GET", "/vm/sb/files", "", 204)
	require.NoError(t, s.sessionIDUsableByTenant(t.Context(), "session", "one"))
	call("one", "POST", route, body, 403)
	call("one", "DELETE", "/services/"+info.ID, `{"confirm_name":"primary"}`, 403)
	call("one", "POST", "/services", `{"name":"cache","kind":"redis"}`, 403)
	canWrite = true
	call("one", "POST", route, body, 200)
	var saved apps.Variables
	require.NoError(t, json.Unmarshal([]byte(call("one", "GET", vars, "", 200)), &saved))
	require.Len(t, saved.Variables, 1)
	require.Equal(t, info.ID, saved.Variables[0].ServiceID)
	require.Nil(t, saved.Variables[0].Value)
	require.Contains(t, call("one", "GET", "/services", "", 200), `"linked_apps":["sb"]`)
	canWrite = false
	call("one", "GET", "/vm/sb/files", "", 404)
	actor := contextkeys.WithTenantAuthenticated(contextkeys.WithCloudUserID(contextkeys.WithTenantID(t.Context(), "one"), "reader"))
	_, _, err = s.resolveSandbox(actor, "sb")
	require.Error(t, err)
	alias := &sandbox.Instance{ID: "other", Config: sandbox.InstanceConfig{TenantID: "one", SessionID: "session"}}
	require.False(t, s.sandboxSessionMatchesTenant(alias))
	require.Error(t, s.requireOwnedSandboxSession(t.Context(), "session", "one"))
	_, err = s.ownedSessionPorts(t.Context(), "session", "one")
	require.Error(t, err)
	_, err = s.jobSandboxID(t.Context(), "session", "", "one")
	require.Error(t, err)
	require.Error(t, manager.SessionUsableByTenant(t.Context(), "session", "one"))
	call("one", "GET", vars, "", 404)
	require.Error(t, s.authenticateShellRequest(httptest.NewRequest("GET", "/", nil), "sb", "one"))
	canWrite = true
	require.NoError(t, s.requireOwnedSandboxSession(t.Context(), "session", "one"))
	_, _, err = s.resolveSandbox(actor, "sb")
	require.NoError(t, err)
	require.Error(t, manager.SessionUsableByTenant(t.Context(), "session", "one"))
	path := "/services/" + info.ID
	call("one", "DELETE", path, `{"confirm_name":"not-primary"}`, 400)
	call("one", "DELETE", path, `{"confirm_name":"primary"}`, 409)
	call("one", "DELETE", route, "", 200)
	call("one", "POST", vars+"/detach", `{"version":"`+saved.Version+`","remove":["DATABASE_URL"]}`, 204)
	call("one", "DELETE", path, `{"confirm_name":"primary"}`, 204)
	require.Contains(t, call("one", "GET", "/services", "", 200), `"purge_after"`)
	call("one", "POST", path+"/restore", "", 204)
	require.NotContains(t, call("one", "GET", "/services", "", 200), `"purge_after"`)
	canWrite = false
	call("one", "GET", "/vm/sb/files", "", 404)
	pgscratch.MustExec(t, db, `UPDATE sandbox_instances SET workspace_incarnation='new'`)
	call("one", "GET", "/vm/sb/files", "", 204)
	require.NoError(t, manager.SessionUsableByTenant(t.Context(), "session", "one"))
}

func TestPGAllManagedAppServiceCatalogs(t *testing.T) {
	db := sandboxAppDatabase(t)
	cipher, err := encryption.NewCredentialCipher("test", map[string]string{"test": strings.Repeat("k", 32)}, "", false)
	require.NoError(t, err)
	canCreate := true
	m := &appservices.Manager{
		DB: db, Cipher: cipher, Driver: unusedDriver{}, AllInstances: true, PoolLimit: 2, Limit: 2, StorageGiB: 1,
		HasStorage: func(context.Context, map[string]string) (bool, error) { return true, nil },
		Authorize: func(_ context.Context, tenant string, action appservices.Action) bool {
			return tenant != "stranger" && (action == appservices.View || canCreate)
		},
		CheckAccess: func(_ context.Context, tenant string) (bool, error) { return tenant != "suspended", nil },
	}
	s := &Server{sandboxApps: &apps.Service{DB: db, Cipher: cipher, Transport: testReleaseTransport{}, Databases: m}}
	router := mux.NewRouter()
	for _, route := range []string{"/services", "/services/{service_id}", "/services/{service_id}/restore"} {
		router.HandleFunc(route, s.HandleAppServices)
	}
	call := func(tenant, method, suffix, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, "/services"+suffix, strings.NewReader(body))
		ctx := contextkeys.WithTenantID(r.Context(), tenant)
		ctx = contextkeys.WithTenantAuthenticated(contextkeys.WithCloudUserID(ctx, "user"))
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r.WithContext(ctx))
		require.Equal(t, want, w.Code, w.Body.String())
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		return w.Body.String()
	}
	const create = `{"name":"same","kind":"postgres"}`
	require.JSONEq(t, `{"enabled":false}`, call("stranger", "GET", "?capabilities=1", "", 200))
	call("stranger", "GET", "", "", 403)
	call("suspended", "POST", "", create, 503)
	var first, second appservices.Info
	for tenant, target := range map[string]*appservices.Info{"first": &first, "second": &second} {
		require.JSONEq(t, `{"enabled":true}`, call(tenant, "GET", "?capabilities=1", "", 200))
		require.NoError(t, json.Unmarshal([]byte(call(tenant, "POST", "", create, 200)), target))
	}
	require.NotEmpty(t, first.ID)
	require.NotEmpty(t, second.ID)
	require.NotEqual(t, first.ID, second.ID)
	firstCatalog := call("first", "GET", "", "", 200)
	require.Contains(t, firstCatalog, first.ID)
	require.NotContains(t, firstCatalog, second.ID)
	require.Contains(t, firstCatalog, `"pool_status":"full"`)
	require.NotContains(t, call("second", "GET", "", "", 200), first.ID)
	call("second", "DELETE", "/"+first.ID, `{"confirm_name":"same"}`, 404)
	call("third", "POST", "", create, 507)
	call("first", "DELETE", "/"+first.ID, `{"confirm_name":"same"}`, 204)
	call("second", "POST", "/"+first.ID+"/restore", "", 409)
	call("first", "POST", "/"+first.ID+"/restore", "", 204)
	canCreate = false
	require.NotContains(t, call("first", "GET", "", "", 200), "pool_status")
	call("third", "POST", "", create, 403)
}
