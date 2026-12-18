package v1

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/apps"
	"github.com/everstacklabs/everstack/internal/sandbox/previewurl"
	"github.com/everstacklabs/everstack/internal/services/encryption"
	"github.com/gorilla/mux"
	"github.com/jmoiron/sqlx"
)

type appDialer func(context.Context, string, int) (net.Conn, error)

func (d appDialer) DialPort(ctx context.Context, id string, port int) (net.Conn, error) {
	return d(ctx, id, port)
}

func sandboxAppDatabase(t *testing.T) *sqlx.DB {
	t.Helper()
	db := pgscratch.New(t, "app")
	for _, file := range []string{
		"orchestrator/sandbox/testdata/sandbox_instances.sql",
		"database/migrations/sql/postgres/sandbox_apps_20261212000200/up.sql",
		"database/migrations/sql/postgres/sandbox_app_releases_20261212000300/up.sql",
		"database/migrations/sql/postgres/sandbox_release_details_20261213002000/up.sql",
		"database/migrations/sql/postgres/sandbox_app_release_logs_20261213002100/up.sql",
		"database/migrations/sql/postgres/sandbox_app_release_log_ordinals_20261213002300/up.sql",
		"database/migrations/sql/postgres/sandbox_app_environments_20261213180000/up.sql",
		"database/migrations/sql/postgres/sandbox_app_services_20261213182000/up.sql",
	} {
		b, err := os.ReadFile("../../../../" + file)
		if err != nil {
			t.Fatal(err)
		}
		pgscratch.MustExec(t, db, string(b))
	}
	return db
}

func TestPGSandboxApp(t *testing.T) {
	db := sandboxAppDatabase(t)
	pgscratch.MustExec(t, db, `INSERT INTO sandbox_instances (id,tenant_id,session_id,backend,image,status) VALUES ('sbx','tenant','s','fcagent','img','running')`)
	mgr := &sandbox.SandboxManager{}
	mgr.SeedLiveInstancesForTest(map[string]*sandbox.Instance{"sbx": {ID: "sbx", LifecycleState: sandbox.LifecycleRunning, Config: sandbox.InstanceConfig{TenantID: "tenant", SessionID: "s"}}})
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ready" || !strings.HasSuffix(r.Host, ".preview.test") || r.Header.Get("X-Forwarded-Proto") != "https" {
			t.Errorf("unexpected readiness request: %v", r)
		}
		w.WriteHeader(204)
	}))
	defer app.Close()
	var svc *apps.Service
	svc = &apps.Service{DB: db, Domain: previewurl.Config{BaseDomain: "preview.test", TLSEnabled: true}, Dialer: appDialer(func(ctx context.Context, id string, port int) (net.Conn, error) {
		if id != "sbx" {
			t.Fatal("wrong tenant")
		}
		if port == 3001 {
			return nil, errors.New("no listener")
		}
		if port == 3004 {
			if err := svc.Unpublish(ctx, "tenant", id); err != nil {
				t.Error(err)
			}
		}
		if port == 3003 {
			pgscratch.MustExec(t, db, `UPDATE sandbox_instances SET workspace_run_id='replacement'`)
		}
		return (&net.Dialer{}).DialContext(ctx, "tcp", app.Listener.Addr().String())
	})}
	s := &Server{sandboxMgr: mgr, sandboxApps: svc}
	h := s.RequireSandboxOwnership(http.HandlerFunc(s.HandleSandboxApp))
	capability := func(tenant string, want int, enabled bool) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/app?capabilities=1", nil)
		ctx := contextkeys.WithTenantID(req.Context(), tenant)
		ctx = contextkeys.WithTenantAuthenticated(contextkeys.WithAPIKeyHash(ctx, "hash"))
		req = mux.SetURLVars(req.WithContext(ctx), map[string]string{"sandbox_id": "sbx"})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		var flags map[string]bool
		if w.Code != want || (want == 200 && (w.Header().Get("Cache-Control") != "no-store" ||
			json.Unmarshal(w.Body.Bytes(), &flags) != nil || flags["enabled"] != enabled || flags["managed_releases"] != enabled)) {
			t.Fatalf("capability response: %d %s", w.Code, w.Body.String())
		}
	}
	s.SetSandboxApps(nil)
	capability("tenant", 200, false)
	capability("other", 404, false)
	s.SetSandboxApps(svc)
	capability("tenant", 200, true)
	call := func(tenant, method, body string, want int) apps.Deployment {
		t.Helper()
		req := httptest.NewRequest(method, "/app", strings.NewReader(body))
		ctx := contextkeys.WithTenantID(req.Context(), tenant)
		if tenant != "" {
			ctx = contextkeys.WithTenantAuthenticated(contextkeys.WithAPIKeyHash(ctx, "hash"))
			ctx = contextkeys.WithUserID(ctx, "publisher")
		}
		req = mux.SetURLVars(req.WithContext(ctx), map[string]string{"sandbox_id": "sbx"})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s got %d %s want %d", method, body, w.Code, w.Body.String(), want)
		}
		var d apps.Deployment
		if want == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil {
				t.Fatal(err)
			}
		}
		return d
	}
	const deploy = `{"port":3000,"health_path":"/ready","public":true,"keep_running":true}`
	svc.CanaryTenant = "another"
	capability("tenant", 200, false)
	for _, method := range []string{"POST", "GET", "DELETE"} {
		call("tenant", method, deploy, 503)
	}
	svc.CanaryTenant = "tenant"
	capability("tenant", 200, true)
	call("", "POST", deploy, 401)
	call("tenant", "POST", `{"port":3000}`, 400)
	call("tenant", "POST", `{"port":8080,"public":true}`, 400)
	call("tenant", "POST", `{"port":3000,"public":true,"health_path":"//other"}`, 400)
	call("tenant", "POST", `{"port":3000,"public":true,"tenant":"x"}`, 400)
	d := call("tenant", "POST", deploy, 200)
	if !d.Published || d.Revision != 1 || !d.KeepRunning || d.State != apps.ReleaseLive ||
		len(d.History) != 1 || d.History[0].CreatedBy != "publisher" {
		t.Fatalf("unexpected deployment %+v", d)
	}
	releaseGet := func(tenant, release, path string, want int) []byte {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		ctx := contextkeys.WithTenantID(req.Context(), tenant)
		ctx = contextkeys.WithTenantAuthenticated(contextkeys.WithAPIKeyHash(ctx, "hash"))
		req = mux.SetURLVars(req.WithContext(ctx), map[string]string{"sandbox_id": "sbx", "release_id": release})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("release %s: status %d, want %d: %s", path, w.Code, want, w.Body.String())
		}
		return w.Body.Bytes()
	}
	releaseGet("other", d.Active, "/app/releases/id", 404)
	releaseGet("tenant", "missing", "/app/releases/id", 404)
	var release apps.Release
	if err := json.Unmarshal(releaseGet("tenant", d.Active, "/app/releases/id", 200), &release); err != nil ||
		release.ID != d.Active || release.Kind != "running_port" || release.CreatedBy != "publisher" {
		t.Fatalf("single release: %+v %v", release, err)
	}
	releaseGet("other", d.Active, "/app/releases/id/logs", 404)
	releaseGet("tenant", "missing", "/app/releases/id/logs", 404)
	releaseGet("tenant", d.Active, "/app/releases/id/logs?after=-1", 400)
	var logs apps.ReleaseLogsPage
	if err := json.Unmarshal(releaseGet("tenant", d.Active, "/app/releases/id/logs", 200), &logs); err != nil ||
		logs.Lines == nil || len(logs.Lines) != 0 || logs.NextCursor != "0" || logs.HasMore {
		t.Fatalf("empty release log page: %+v %v", logs, err)
	}
	label := strings.TrimSuffix(strings.TrimPrefix(d.URL, "https://"), ".preview.test")
	check := func(port int) {
		t.Helper()
		m, err := svc.Resolve(t.Context(), label)
		if port == 0 {
			if err == nil {
				t.Fatal("route still available")
			}
			return
		}
		if err != nil || m.Port != port || m.SandboxID != "sbx" || m.TenantID != "tenant" {
			t.Fatalf("route %+v %v", m, err)
		}
	}
	check(3000)
	if status := call("tenant", "GET", "", 200); status.Healthy == nil || !*status.Healthy {
		t.Fatal("missing app health")
	}
	call("other", "DELETE", "", 404)
	call("tenant", "POST", strings.Replace(deploy, "3000", "3001", 1), 422)
	check(3000)
	d2 := call("tenant", "POST", strings.Replace(deploy, "3000", "3002", 1), 200)
	if d.URL != d2.URL || d2.Revision != 2 {
		t.Fatal("unstable URL", d2)
	}
	check(3002)
	call("tenant", "POST", strings.Replace(deploy, "3000", "3003", 1), 409)
	check(0)
	if call("tenant", "GET", "", 200).Published {
		t.Fatal("old run still published")
	}
	if call("tenant", "POST", deploy, 200).URL != d.URL {
		t.Fatal("redeploy lost URL")
	}
	call("tenant", "DELETE", "", 200)
	check(0)
	pgscratch.MustExec(t, db, `UPDATE sandbox_instances SET workspace_incarnation='new'`)
	call("tenant", "POST", strings.Replace(deploy, "3000", "3004", 1), 409)
	if call("tenant", "GET", "", 200).Published {
		t.Fatal("concurrent unpublish lost")
	}
	if call("tenant", "POST", deploy, 200).URL == d.URL {
		t.Fatal("new incarnation inherited origin")
	}
	check(0)
}

type testReleaseTransport struct{ sandbox.ReleaseTransport }

func (testReleaseTransport) ReleaseTransportEnabled() bool { return true }

func TestPGSandboxAppWorker(t *testing.T) {
	db := sandboxAppDatabase(t)
	for _, m := range []string{"hosting_projects_20261216010000", "hosting_overview_20261216081337"} {
		sql, err := os.ReadFile("../../../../database/migrations/sql/postgres/" + m + "/up.sql")
		if err != nil {
			t.Fatal(err)
		}
		pgscratch.MustExec(t, db, string(sql))
	}
	pgscratch.MustExec(t, db, `INSERT INTO sandbox_instances(id,tenant_id,session_id,backend,image,status) VALUES('sb','one','session','firecracker-agent','test','running')`)
	mgr := &sandbox.SandboxManager{}
	mgr.SeedLiveInstancesForTest(map[string]*sandbox.Instance{"sb": {ID: "sb", Backend: "firecracker-agent", LifecycleState: sandbox.LifecycleRunning, Config: sandbox.InstanceConfig{TenantID: "one", SessionID: "session"}}})
	svc := &apps.Service{DB: db, Domain: previewurl.Config{BaseDomain: "preview.test", TLSEnabled: true}}
	s := &Server{sandboxMgr: mgr, sandboxApps: svc}
	h := s.RequireSandboxOwnership(http.HandlerFunc(s.HandleSandboxApp))
	call := func(method, path, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		ctx := contextkeys.WithTenantID(r.Context(), "one")
		ctx = contextkeys.WithTenantAuthenticated(contextkeys.WithAPIKeyHash(ctx, "hash"))
		r = mux.SetURLVars(r.WithContext(ctx), map[string]string{"sandbox_id": "sb"})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s %s %s got %d %s want %d", method, path, body, w.Code, w.Body.String(), want)
		}
		return w.Body.String()
	}
	const worker = `{"worker":true,"public":false,"keep_running":true,"source":{"start":"node consumer.js"}}`
	if strings.Contains(call("GET", "/app?capabilities=1", "", 200), `"workers"`) {
		t.Fatal("workers advertised without the instance rollout")
	}
	call("POST", "/app", worker, 400)
	svc.Projects = &projects.Store{Instances: projects.Instances{"one": {}}, DB: db}
	if !strings.Contains(call("GET", "/app?capabilities=1", "", 200), `"workers":false`) {
		t.Fatal("workers advertised without verified runner")
	}
	call("POST", "/app", worker, 409)
	svc.Transport = testReleaseTransport{}
	if !strings.Contains(call("GET", "/app?capabilities=1", "", 200), `"workers":false`) {
		t.Fatal("workers advertised before the operator enabled them")
	}
	call("POST", "/app", worker, 409)
	svc.Workers = true
	if !strings.Contains(call("GET", "/app?capabilities=1", "", 200), `"workers":true`) {
		t.Fatal("missing worker capability")
	}
	for _, invalid := range []string{
		strings.Replace(worker, `"public":false,`, "", 1),
		strings.Replace(worker, `"public":false`, `"public":null`, 1),
		strings.Replace(worker, `"public":false`, `"public":true`, 1),
		strings.Replace(worker, `"keep_running":true,`, "", 1),
		strings.Replace(worker, `"source":`, `"port":1024,"source":`, 1),
		strings.Replace(worker, `"source":`, `"health_path":"/","source":`, 1),
		strings.Replace(worker, `"start":`, `"rpm":10,"start":`, 1),
		strings.Replace(worker, `"start":`, `"unknown":true,"start":`, 1),
		`{"worker":true,"public":false,"keep_running":true}`,
		`{"worker":true,"public":false,"domain":"test.example.com"}`,
		`{"worker":true,"rollback":"anything"}`,
		`{"worker":true,"redeploy":"anything"}`,
		`{"worker":true,"public":false,"keep_running":false,"redeploy":"anything"}`,
		worker + " {}",
	} {
		call("POST", "/app", invalid, 400)
	}
	check := func(body string) {
		t.Helper()
		var d apps.Deployment
		if err := json.Unmarshal([]byte(body), &d); err != nil || !d.Worker || d.Port != 0 || d.URL != "" ||
			d.HealthPath != "" || len(d.History) == 0 || !d.History[0].Worker || d.History[0].Port != 0 ||
			strings.Contains(body, `"url":`) || strings.Contains(body, "preview.test") {
			t.Fatalf("unexpected worker response %s", body)
		}
	}
	check(call("POST", "/app", worker, 200))
	check(call("GET", "/app", "", 200))
	call("POST", "/app", `{"public":true,"port":1024}`, 409)
	call("POST", "/app", `{"domain":"test.example.com"}`, 400)
	// Repeat requests inherit keep_running and reach the release lookup.
	call("POST", "/app", `{"worker":true,"public":false,"redeploy":"missing"}`, 409)
	call("POST", "/app", `{"worker":true,"public":false,"rollback":"missing"}`, 409)
	call("DELETE", "/app", "", 200)
	check(call("GET", "/app", "", 200))
	check(call("POST", "/app", strings.Replace(worker, `"source":`, `"port":0,"health_path":"","source":`, 1), 200))
}

func TestPGAppVariableAPI(t *testing.T) {
	db := sandboxAppDatabase(t)
	pgscratch.MustExec(t, db, `INSERT INTO sandbox_instances(id,tenant_id,session_id,backend,image,status) VALUES('sb','one','session','firecracker-agent','test','running')`)
	mgr := &sandbox.SandboxManager{}
	mgr.SeedLiveInstancesForTest(map[string]*sandbox.Instance{"sb": {ID: "sb", Backend: "firecracker-agent", LifecycleState: sandbox.LifecycleRunning, Config: sandbox.InstanceConfig{TenantID: "one", SessionID: "session"}}})
	cipher, err := encryption.NewCredentialCipher("test", map[string]string{"test": strings.Repeat("x", 32)}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	svc := &apps.Service{DB: db, Cipher: cipher, Transport: testReleaseTransport{}, Domain: previewurl.Config{BaseDomain: "preview.test", TLSEnabled: true}}
	s := &Server{sandboxMgr: mgr, sandboxApps: svc}
	h := s.RequireSandboxOwnership(http.HandlerFunc(s.HandleSandboxApp))
	call := func(tenant, method, path, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		ctx := contextkeys.WithTenantID(r.Context(), tenant)
		ctx = contextkeys.WithTenantAuthenticated(contextkeys.WithAPIKeyHash(ctx, "hash"))
		r = mux.SetURLVars(r.WithContext(ctx), map[string]string{"sandbox_id": "sb"})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want || strings.Contains(w.Body.String(), "masked-canary") {
			t.Fatalf("%s %s returned %d, want %d without secret", method, path, w.Code, want)
		}
		if want == 200 && w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("response may be cached")
		}
		return w.Body.String()
	}
	if !strings.Contains(call("one", "GET", "/app?capabilities=1", "", 200), `"variables":true`) {
		t.Fatal("missing capability")
	}
	call("other", "GET", "/app/variables", "", 404)
	if !strings.Contains(call("one", "GET", "/app/variables", "", 200), `"variables":[]`) {
		t.Fatal("no initial variables")
	}
	const settings = `{"port":3030,"public":true,"keep_running":true,"source":{"start":"npm start"},"variables":{"version":"","set":[{"name":"DB","secret":true,"value":"masked-canary"},{"name":"PLAIN","secret":false,"value":"visible"}]}}`
	for _, invalid := range []string{
		strings.Replace(settings, `"DB"`, `"PORT"`, 1),
		strings.Replace(settings, `"DB"`, `"PLAIN"`, 1),
		strings.Replace(settings, `"secret":true,`, ``, 1),
		strings.Replace(settings, `"value":"masked-canary"`, `"value":null`, 1),
		strings.Replace(settings, `"source":{"start":"npm start"},`, ``, 1),
		settings + " {}",
	} {
		call("one", "POST", "/app", invalid, 400)
	}
	if body := call("one", "POST", "/app", settings, 200); !strings.Contains(body, `"variable_changes":["DB","PLAIN"]`) || strings.Contains(body, "visible") {
		t.Fatal("deployment must contain names only")
	}
	result := call("one", "GET", "/app/variables", "", 200)
	if !strings.Contains(result, `{"name":"DB","secret":true}`) || !strings.Contains(result, `"value":"visible"`) {
		t.Fatal("incorrect projection")
	}
	call("one", "GET", "/app", "", 200)
	call("one", "DELETE", "/app", "", 200)
	call("one", "POST", "/app", settings, 409)
	svc.CanaryTenant = "two"
	call("one", "GET", "/app/variables", "", 503)
}
