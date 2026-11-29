package v1

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/lib/outboundguard"
	"github.com/everstacklabs/everstack/internal/providers/httpclient"
	"github.com/sirupsen/logrus"
)

// otlpServer counts requests by path. /start/v1/traces redirects to
// *redirectTo; any other path answers 200. It listens on 127.0.0.1, so it is
// also the kind of internal target a tenant must not reach.
type otlpServer struct {
	*httptest.Server
	total, leaks atomic.Int32
	redirectTo   atomic.Value
	lastPath     atomic.Value
	lastHost     atomic.Value
}

func newOTLPServer(t *testing.T) *otlpServer {
	t.Helper()
	o := &otlpServer{}
	o.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		o.total.Add(1)
		o.lastPath.Store(r.URL.Path)
		o.lastHost.Store(r.Host)
		switch {
		case r.URL.Path == "/start/v1/traces":
			http.Redirect(w, r, o.redirectTo.Load().(string), http.StatusFound)
		case strings.HasPrefix(r.URL.Path, "/leak"):
			o.leaks.Add(1)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	t.Cleanup(o.Close)
	return o
}

// otlpEgressMode flips the egress switch and drops pooled connections of the
// shared OTLP test client, so a connection opened in one mode is never
// reused in the other.
func otlpEgressMode(t *testing.T, managed bool) {
	t.Helper()
	restore := httpclient.SetPublicEndpointsForTest(managed)
	otlpTestClient.CloseIdleConnections()
	t.Cleanup(func() {
		restore()
		otlpTestClient.CloseIdleConnections()
	})
}

func otlpFakeDNS(t *testing.T, hosts map[string][]string, target *httptest.Server) {
	t.Helper()
	targetAddr := target.Listener.Addr().String()
	restore := httpclient.SetGuardDialConfigForTest(outboundguard.Config{
		Resolver: func(_ context.Context, host string) ([]netip.Addr, error) {
			addrs, ok := hosts[host]
			if !ok {
				return nil, fmt.Errorf("no such host %q", host)
			}
			out := make([]netip.Addr, 0, len(addrs))
			for _, a := range addrs {
				out = append(out, netip.MustParseAddr(a))
			}
			return out, nil
		},
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, targetAddr)
		},
	})
	t.Cleanup(restore)
}

var otlpColumns = []string{"tenant_id", "endpoint", "headers", "extra_labels", "enabled", "created_at", "updated_at"}

// runOTLPTest serves POST /v1/settings/otlp/test for a tenant whose stored
// endpoint is endpoint, and returns the status and decoded JSON body.
func runOTLPTest(t *testing.T, endpoint, headers string) (int, map[string]interface{}) {
	t.Helper()
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	t.Cleanup(func() { _ = rawDB.Close() })
	if headers == "" {
		headers = "{}"
	}
	now := time.Now()
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM sandbox_otlp_configs WHERE tenant_id = $1`)).
		WithArgs(ownerTenant).
		WillReturnRows(sqlmock.NewRows(otlpColumns).AddRow(ownerTenant, endpoint, []byte(headers), []byte("{}"), true, now, now))
	s := &Server{db: sqlx.NewDb(rawDB, "sqlmock")}

	req := httptest.NewRequest(http.MethodPost, "/v1/settings/otlp/test", nil).WithContext(sessionPrincipal(ownerTenant))
	rec := httptest.NewRecorder()
	s.HandleTestOTLPConfig(rec, req)
	var out map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	return rec.Code, out
}

var otlpInternalLeaks = []string{"127.0.0.1", "10.43", "10.0.0.1", "169.254", "::1", "localhost", "internal.example", "looks-public.example", "dial", "connect"}

func wantOTLPGeneric(t *testing.T, label string, code int, out map[string]interface{}) {
	t.Helper()
	msg, _ := out["error"].(string)
	if code != http.StatusBadGateway || msg != "OTLP test failed: "+httpclient.EgressFailedMessage {
		t.Fatalf("%s: status %d body %v, want 502 with the generic message", label, code, out)
	}
	for _, leak := range otlpInternalLeaks {
		if strings.Contains(msg, leak) {
			t.Fatalf("%s: tenant-visible error %q contains %q", label, msg, leak)
		}
	}
}

func TestOTLPTestRefusesInternalTargetsWhenPublicRequired(t *testing.T) {
	srv := newOTLPServer(t)
	otlpEgressMode(t, true)
	port := srv.Listener.Addr().(*net.TCPAddr).Port

	for _, endpoint := range []string{
		srv.URL,
		fmt.Sprintf("http://localhost:%d", port),
		fmt.Sprintf("http://[::1]:%d", port),
		fmt.Sprintf("http://[::ffff:10.0.0.1]:%d", port),
		"http://10.43.0.1:4318",
		"http://169.254.169.254/latest/meta-data",
		"http://169.254.169.254/latest/meta-data?x=", // stored before validation
	} {
		code, out := runOTLPTest(t, endpoint, "")
		wantOTLPGeneric(t, endpoint, code, out)
	}
	if n := srv.total.Load(); n != 0 {
		t.Fatalf("internal server received %d requests", n)
	}
}

func TestOTLPTestRefusesHostnamesResolvingToPrivateAddresses(t *testing.T) {
	srv := newOTLPServer(t)
	otlpEgressMode(t, true)
	otlpFakeDNS(t, map[string][]string{
		"looks-public.example": {"10.43.0.1"},
		"mixed.example":        {"93.184.216.34", "169.254.169.254"},
	}, srv.Server)

	for _, host := range []string{"looks-public.example", "mixed.example"} {
		code, out := runOTLPTest(t, "http://"+host, "")
		wantOTLPGeneric(t, host, code, out)
	}
	_, private := runOTLPTest(t, "http://looks-public.example", "")
	_, missing := runOTLPTest(t, "http://does-not-exist.example", "")
	if private["error"] != missing["error"] {
		t.Fatalf("private-resolving %v and unresolvable %v must read the same", private, missing)
	}
	if n := srv.total.Load(); n != 0 {
		t.Fatalf("private target received %d requests", n)
	}
}

func TestOTLPTestReachesPublicTargetsWhenPublicRequired(t *testing.T) {
	srv := newOTLPServer(t)
	otlpEgressMode(t, true)
	otlpFakeDNS(t, map[string][]string{"otlp.customer.example": {"93.184.216.34"}}, srv.Server)

	code, out := runOTLPTest(t, "http://otlp.customer.example/otlp", `{"api-key":"k","Host":"10.43.0.1"}`)
	if code != http.StatusOK || out["success"] != true || out["status_code"] != float64(200) {
		t.Fatalf("public endpoint: status %d body %v", code, out)
	}
	if got := srv.lastPath.Load(); got != "/otlp/v1/traces" {
		t.Fatalf("path = %v, want /otlp/v1/traces", got)
	}
	if got := srv.lastHost.Load(); got != "otlp.customer.example" {
		t.Fatalf("Host = %v, want the endpoint host", got)
	}
}

func TestOTLPTestDoesNotFollowRedirects(t *testing.T) {
	var logs bytes.Buffer
	previous := logrus.StandardLogger().Out
	logger.SetOutput(&logs)
	t.Cleanup(func() { logger.SetOutput(previous) })
	defer func() {
		if strings.Contains(logs.String(), "redirect-secret") {
			t.Fatal("redirect credentials leaked to logs")
		}
	}()
	srv := newOTLPServer(t)
	otlpEgressMode(t, true)
	otlpFakeDNS(t, map[string][]string{
		"public.example":     {"93.184.216.34"},
		"public-two.example": {"93.184.216.35"},
		"internal.example":   {"10.43.0.1"},
	}, srv.Server)

	targets := []string{"http://169.254.169.254/latest/meta-data/", srv.URL + "/leak", "http://internal.example/leak", "http://public-two.example/leak"}
	for _, target := range targets {
		srv.redirectTo.Store(target + "?api_key=redirect-secret")
		code, out := runOTLPTest(t, "http://public.example/start", "")
		if code != http.StatusOK || out["success"] != false || out["status_code"] != float64(302) {
			t.Fatalf("redirect to %s: status %d body %v, want an unsuccessful 302", target, code, out)
		}
		if msg, _ := out["error"].(string); !strings.Contains(msg, "redirect") {
			t.Fatalf("redirect to %s: body %v, want a redirect message", target, out)
		}
	}
	if n := srv.leaks.Load(); n != 0 {
		t.Fatalf("redirect was followed %d times", n)
	}
	if n := srv.total.Load(); n != int32(len(targets)) {
		t.Fatalf("server received %d requests, want %d (no second hop)", n, len(targets))
	}
}

func TestOTLPTestSelfHosted(t *testing.T) {
	srv := newOTLPServer(t)
	otlpEgressMode(t, false)
	port := srv.Listener.Addr().(*net.TCPAddr).Port

	for _, endpoint := range []string{srv.URL, fmt.Sprintf("http://localhost:%d", port)} {
		code, out := runOTLPTest(t, endpoint, "")
		if code != http.StatusOK || out["success"] != true {
			t.Fatalf("self-hosted %s: status %d body %v", endpoint, code, out)
		}
	}
	closed := httptest.NewServer(http.NotFoundHandler())
	closedURL := closed.URL
	closed.Close()
	code, out := runOTLPTest(t, closedURL, "")
	if msg, _ := out["error"].(string); code != http.StatusBadGateway || !strings.Contains(msg, "connect") {
		t.Fatalf("self-hosted unreachable: status %d body %v, want the detailed error", code, out)
	}
}

func TestOTLPUpsertValidatesEndpoint(t *testing.T) {
	invalid := []string{
		"ftp://otlp.customer.example",
		"https:///nohost",
		"otlp.customer.example",
		"https://otlp.customer.example?x=",
		"https://otlp.customer.example/otlp?x=1",
		"https://otlp.customer.example/#",
	}
	managedOnly := []string{
		"https://user:pw@otlp.customer.example",
		"http://127.0.0.1:4318", "http://10.43.0.1:4318", "http://169.254.169.254", "http://[::1]:4318", "http://localhost:4318"}

	for _, managed := range []bool{true, false} {
		otlpEgressMode(t, managed)
		bad := invalid
		if managed {
			bad = append(append([]string{}, invalid...), managedOnly...)
		}
		for _, endpoint := range bad {
			rawDB, mock, err := sqlmock.New()
			if err != nil {
				t.Fatalf("sqlmock.New: %v", err)
			}
			s := &Server{db: sqlx.NewDb(rawDB, "sqlmock")}
			body, _ := json.Marshal(map[string]interface{}{"endpoint": endpoint, "enabled": true})
			req := httptest.NewRequest(http.MethodPut, "/v1/settings/otlp", bytes.NewReader(body)).WithContext(sessionPrincipal(ownerTenant))
			rec := httptest.NewRecorder()
			s.HandleUpsertOTLPConfig(rec, req)
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "endpoint: invalid destination URL") {
				t.Errorf("managed=%v upsert %q: status %d body %s, want 400", managed, endpoint, rec.Code, rec.Body.String())
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Errorf("upsert %q touched the database: %v", endpoint, err)
			}
			_ = rawDB.Close()
		}
	}
}

func TestOTLPUpsertStoresAValidEndpoint(t *testing.T) {
	otlpEgressMode(t, true)
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	t.Cleanup(func() { _ = rawDB.Close() })
	now := time.Now()
	mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO sandbox_otlp_configs`)).
		WithArgs(ownerTenant, "https://otlp.customer.example/otlp", sqlmock.AnyArg(), sqlmock.AnyArg(), true).
		WillReturnRows(sqlmock.NewRows(otlpColumns).AddRow(ownerTenant, "https://otlp.customer.example/otlp", []byte("{}"), []byte("{}"), true, now, now))
	s := &Server{db: sqlx.NewDb(rawDB, "sqlmock")}
	body := []byte(`{"endpoint":"  https://otlp.customer.example/otlp ","enabled":true}`)
	req := httptest.NewRequest(http.MethodPut, "/v1/settings/otlp", bytes.NewReader(body)).WithContext(sessionPrincipal(ownerTenant))
	rec := httptest.NewRecorder()
	s.HandleUpsertOTLPConfig(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestOTLPTestPreservesSelfHostedBasicAuth(t *testing.T) {
	otlpEgressMode(t, false)
	var authorized atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		authorized.Store(ok && user == "receiver" && pass == "test-password")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	endpoint := strings.Replace(srv.URL, "http://", "http://receiver:test-password@", 1)
	if code, out := runOTLPTest(t, endpoint, ""); code != 200 || out["success"] != true {
		t.Fatalf("status %d: %v", code, out)
	}
	if !authorized.Load() {
		t.Fatal("receiver did not receive Basic authentication")
	}
}
