package lcwebhooks

import (
	"context"
	"database/sql/driver"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"

	"github.com/everstacklabs/everstack/internal/lib/outboundguard"
	"github.com/everstacklabs/everstack/internal/providers/httpclient"
)

// hookServer counts requests by path. /start redirects to *redirectTo; any
// other path answers 200. It listens on 127.0.0.1, so it is also the kind of
// internal target a tenant must not reach from a shared gateway.
type hookServer struct {
	*httptest.Server
	total, leaks atomic.Int32
	redirectTo   atomic.Value
}

func newHookServer(t *testing.T) *hookServer {
	t.Helper()
	h := &hookServer{}
	h.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.total.Add(1)
		switch r.URL.Path {
		case "/start":
			http.Redirect(w, r, h.redirectTo.Load().(string), http.StatusFound)
		case "/leak":
			h.leaks.Add(1)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	t.Cleanup(h.Close)
	return h
}

func useFakeDNS(t *testing.T, hosts map[string][]string, target *httptest.Server) {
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

// capture records the value sqlmock binds for one argument.
type capture struct{ v driver.Value }

func (c *capture) Match(v driver.Value) bool { c.v = v; return true }

// delivery is what deliverToEndpoint recorded for the tenant.
type delivery struct {
	status interface{} // stored status_code
	err    interface{} // stored error, nil on success
}

// deliver runs one delivery (with its retries) through a fresh notifier and
// returns the row it stored, which the deliveries list shows the tenant.
func deliver(t *testing.T, url string) delivery {
	t.Helper()
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer rawDB.Close()
	status, errText := &capture{}, &capture{}
	mock.ExpectExec(regexp.QuoteMeta(`INSERT INTO sandbox_lifecycle_webhook_deliveries`)).
		WithArgs("whe_1", "tenant", "sandbox.started", sqlmock.AnyArg(), status, errText, sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM sandbox_lifecycle_webhook_deliveries`)).
		WillReturnResult(sqlmock.NewResult(0, 0))

	n := NewNotifier(NewRepository(sqlx.NewDb(rawDB, "sqlmock")), nil)
	n.deliverToEndpoint(context.Background(), Endpoint{ID: "whe_1", TenantID: "tenant", URL: url, Secret: "s"},
		"sandbox.started", []byte(`{"event":"sandbox.started"}`))
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("%s: delivery row not stored: %v", url, err)
	}
	return delivery{status: status.v, err: errText.v}
}

var internalLeaks = []string{"127.0.0.1", "10.43", "10.0.0.1", "169.254", "::1", "localhost", "internal.example", "looks-public.example", "dial", "connect"}

func wantGeneric(t *testing.T, label string, d delivery) {
	t.Helper()
	text, _ := d.err.(string)
	if !strings.HasSuffix(text, ": "+httpclient.EgressFailedMessage) {
		t.Fatalf("%s: stored error %v (status %v), want the generic message", label, d.err, d.status)
	}
	for _, leak := range internalLeaks {
		if strings.Contains(text, leak) {
			t.Fatalf("%s: stored error %q contains %q", label, text, leak)
		}
	}
}

func TestLifecycleWebhookRefusesInternalTargetsWhenPublicRequired(t *testing.T) {
	srv := newHookServer(t)
	defer httpclient.SetPublicEndpointsForTest(true)()
	port := srv.Listener.Addr().(*net.TCPAddr).Port

	for _, url := range []string{
		srv.URL + "/hook",
		fmt.Sprintf("http://localhost:%d/hook", port),
		fmt.Sprintf("http://[::1]:%d/hook", port),
		fmt.Sprintf("http://[::ffff:10.0.0.1]:%d/hook", port),
		"http://10.43.0.1/hook",
		"http://169.254.169.254/latest/meta-data/",
		"ftp://hooks.customer.example/", // stored before validation
	} {
		wantGeneric(t, url, deliver(t, url))
	}
	if n := srv.total.Load(); n != 0 {
		t.Fatalf("internal server received %d requests", n)
	}
}

func TestLifecycleWebhookRefusesHostnamesResolvingToPrivateAddresses(t *testing.T) {
	srv := newHookServer(t)
	defer httpclient.SetPublicEndpointsForTest(true)()
	useFakeDNS(t, map[string][]string{
		"looks-public.example": {"10.43.0.1"},
		"mixed.example":        {"93.184.216.34", "169.254.169.254"},
		"mapped.example":       {"::ffff:10.0.0.1"},
	}, srv.Server)

	for _, host := range []string{"looks-public.example", "mixed.example", "mapped.example"} {
		wantGeneric(t, host, deliver(t, "http://"+host+"/hook"))
	}
	private := deliver(t, "http://looks-public.example/hook")
	missing := deliver(t, "http://does-not-exist.example/hook")
	if private.err != missing.err {
		t.Fatalf("private-resolving %v and unresolvable %v must read the same", private.err, missing.err)
	}
	if n := srv.total.Load(); n != 0 {
		t.Fatalf("private target received %d requests", n)
	}
}

func TestLifecycleWebhookReachesPublicTargetsWhenPublicRequired(t *testing.T) {
	srv := newHookServer(t)
	defer httpclient.SetPublicEndpointsForTest(true)()
	useFakeDNS(t, map[string][]string{"hooks.customer.example": {"93.184.216.34"}}, srv.Server)

	d := deliver(t, "http://hooks.customer.example/hook")
	if d.err != nil || d.status != int64(200) {
		t.Fatalf("public endpoint: stored status %v error %v", d.status, d.err)
	}
	if n := srv.total.Load(); n != 1 {
		t.Fatalf("public server received %d requests, want 1", n)
	}
}

func TestLifecycleWebhookDoesNotFollowRedirects(t *testing.T) {
	srv := newHookServer(t)
	defer httpclient.SetPublicEndpointsForTest(true)()
	useFakeDNS(t, map[string][]string{
		"public.example":     {"93.184.216.34"},
		"public-two.example": {"93.184.216.35"},
		"internal.example":   {"10.43.0.1"},
	}, srv.Server)

	targets := []string{"http://169.254.169.254/latest/meta-data/", srv.URL + "/leak", "http://internal.example/leak", "http://public-two.example/leak"}
	for _, target := range targets {
		srv.redirectTo.Store(target)
		d := deliver(t, "http://public.example/start")
		text, _ := d.err.(string)
		if d.status != int64(302) || !strings.Contains(text, "redirects are not followed") {
			t.Fatalf("redirect to %s: stored status %v error %v, want a failed 302", target, d.status, d.err)
		}
		if strings.Contains(text, target) {
			t.Fatalf("stored error %q echoes the redirect target", text)
		}
	}
	if n := srv.leaks.Load(); n != 0 {
		t.Fatalf("redirect was followed %d times", n)
	}
	// Three attempts per delivery, each a single request.
	if n, want := srv.total.Load(), int32(3*len(targets)); n != want {
		t.Fatalf("server received %d requests, want %d (no second hop)", n, want)
	}
}

func TestLifecycleWebhookSelfHosted(t *testing.T) {
	srv := newHookServer(t)
	defer httpclient.SetPublicEndpointsForTest(false)()
	port := srv.Listener.Addr().(*net.TCPAddr).Port

	for _, url := range []string{srv.URL + "/hook", fmt.Sprintf("http://localhost:%d/hook", port)} {
		if d := deliver(t, url); d.err != nil || d.status != int64(200) {
			t.Fatalf("self-hosted %s: stored status %v error %v", url, d.status, d.err)
		}
	}
	closed := httptest.NewServer(http.NotFoundHandler())
	closedURL := closed.URL
	closed.Close()
	d := deliver(t, closedURL+"/hook")
	if text, _ := d.err.(string); !strings.Contains(text, "connect") {
		t.Fatalf("self-hosted unreachable: stored error %v, want the detailed error", d.err)
	}
}

func TestLifecycleWebhookPreservesSelfHostedBasicAuth(t *testing.T) {
	defer httpclient.SetPublicEndpointsForTest(false)()
	var authorized atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		authorized.Store(ok && user == "receiver" && pass == "test-password")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	endpoint := strings.Replace(srv.URL, "http://", "http://receiver:test-password@", 1)
	if got := deliver(t, endpoint); got.err != nil {
		t.Fatalf("delivery: %v", got)
	}
	if !authorized.Load() {
		t.Fatal("receiver did not receive Basic authentication")
	}
}
