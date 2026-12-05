package alerts

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/lib/outboundguard"
	"github.com/everstacklabs/everstack/internal/providers/httpclient"
	"github.com/sirupsen/logrus"
)

// hookServer counts requests by path. /start redirects to *redirectTo; any
// other path answers 200. It listens on 127.0.0.1, so it is also the kind of
// internal target a tenant must not reach from a shared gateway.
type hookServer struct {
	*httptest.Server
	total, leaks atomic.Int32
	redirectTo   atomic.Value
	lastHost     atomic.Value
	lastHeader   atomic.Value
}

func newHookServer(t *testing.T) *hookServer {
	t.Helper()
	h := &hookServer{}
	h.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.total.Add(1)
		h.lastHost.Store(r.Host)
		h.lastHeader.Store(r.Header.Get("X-Tenant"))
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

// useFakeDNS resolves each listed host to its addresses through the guarded
// dialer and really connects to target. Hosts not listed fail to resolve.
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

func webhookTarget(url, headers string) *NotificationTargetRecord {
	if headers == "" {
		headers = "{}"
	}
	return &NotificationTargetRecord{
		ID: "target-1", TenantID: "tenant", Name: "hook", TargetType: "webhook",
		WebhookURL: sql.NullString{String: url, Valid: true}, WebhookHeaders: []byte(headers),
	}
}

// sendTest is what TestNotificationTarget runs; its error text is returned
// to the tenant verbatim. A fresh router per call means no pooled connection
// carries over between cases.
func sendTest(url, headers string) error {
	return NewNotificationRouter(nil, nil, "").SendTestNotification(context.Background(), webhookTarget(url, headers))
}

// internalLeaks are fragments that must never appear in a managed gateway's
// reply to a tenant.
var internalLeaks = []string{"127.0.0.1", "10.43", "10.0.0.1", "169.254", "::1", "localhost", "internal.example", "looks-public.example", "mapped.example"}

func wantGeneric(t *testing.T, label string, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: delivery succeeded, want refusal", label)
	}
	if err.Error() != httpclient.EgressFailedMessage {
		t.Fatalf("%s: tenant sees %q, want %q", label, err.Error(), httpclient.EgressFailedMessage)
	}
	for _, leak := range internalLeaks {
		if strings.Contains(err.Error(), leak) {
			t.Fatalf("%s: tenant-visible error %q contains %q", label, err.Error(), leak)
		}
	}
}

func TestAlertWebhookRefusesInternalTargetsWhenPublicRequired(t *testing.T) {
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
	} {
		wantGeneric(t, url, sendTest(url, ""))
	}
	if n := srv.total.Load(); n != 0 {
		t.Fatalf("internal server received %d requests", n)
	}
}

// The DNS form: a public-looking name that resolves to a private address is
// refused at dial time, and the tenant cannot tell it apart from a name that
// does not resolve at all.
func TestAlertWebhookRefusesHostnamesResolvingToPrivateAddresses(t *testing.T) {
	srv := newHookServer(t)
	defer httpclient.SetPublicEndpointsForTest(true)()
	useFakeDNS(t, map[string][]string{
		"looks-public.example": {"10.43.0.1"},
		"mixed.example":        {"93.184.216.34", "169.254.169.254"},
		"mapped.example":       {"::ffff:10.0.0.1"},
	}, srv.Server)

	for _, host := range []string{"looks-public.example", "mixed.example", "mapped.example"} {
		wantGeneric(t, host, sendTest("http://"+host+"/hook", ""))
	}
	private := sendTest("http://looks-public.example/hook", "")
	missing := sendTest("http://does-not-exist.example/hook", "")
	if private == nil || missing == nil || private.Error() != missing.Error() {
		t.Fatalf("private-resolving %v and unresolvable %v must read the same", private, missing)
	}
	if n := srv.total.Load(); n != 0 {
		t.Fatalf("private target received %d requests", n)
	}
}

// A public destination stays reachable with the guard on, tenant headers are
// sent, and a tenant Host header does not change where the request goes.
func TestAlertWebhookReachesPublicTargetsWhenPublicRequired(t *testing.T) {
	srv := newHookServer(t)
	defer httpclient.SetPublicEndpointsForTest(true)()
	useFakeDNS(t, map[string][]string{"hooks.customer.example": {"93.184.216.34"}}, srv.Server)

	if err := sendTest("http://hooks.customer.example/hook", `{"X-Tenant":"yes","Host":"10.43.0.1"}`); err != nil {
		t.Fatalf("public webhook: %v", err)
	}
	if n := srv.total.Load(); n != 1 {
		t.Fatalf("public server received %d requests, want 1", n)
	}
	if got := srv.lastHeader.Load(); got != "yes" {
		t.Fatalf("tenant header = %v, want yes", got)
	}
	if got := srv.lastHost.Load(); got != "hooks.customer.example" {
		t.Fatalf("Host = %v, want the URL host", got)
	}
}

// Redirects are not followed, whatever their destination: the delivery fails
// with a clear message and no second request is made.
func TestAlertWebhookDoesNotFollowRedirects(t *testing.T) {
	var logs bytes.Buffer
	previous := logrus.StandardLogger().Out
	logger.SetOutput(&logs)
	t.Cleanup(func() { logger.SetOutput(previous) })
	defer func() {
		if strings.Contains(logs.String(), "redirect-secret") {
			t.Fatal("redirect credentials leaked to logs")
		}
	}()
	srv := newHookServer(t)
	defer httpclient.SetPublicEndpointsForTest(true)()
	useFakeDNS(t, map[string][]string{
		"public.example":     {"93.184.216.34"},
		"public-two.example": {"93.184.216.35"},
		"internal.example":   {"10.43.0.1"},
	}, srv.Server)

	targets := []string{
		"http://169.254.169.254/latest/meta-data/",
		srv.URL + "/leak",
		"http://internal.example/leak",
		"http://public-two.example/leak",
	}
	for _, target := range targets {
		srv.redirectTo.Store(target + "?api_key=redirect-secret")
		err := sendTest("http://public.example/start", "")
		if err == nil || !strings.Contains(err.Error(), "redirect") {
			t.Fatalf("redirect to %s: err = %v, want a redirect failure", target, err)
		}
	}
	if n := srv.leaks.Load(); n != 0 {
		t.Fatalf("redirect was followed %d times", n)
	}
	if n := srv.total.Load(); n != int32(len(targets)) {
		t.Fatalf("server received %d requests, want %d (no second hop)", n, len(targets))
	}
}

// Self-hosted gateways keep reaching private addresses and keep the detailed
// error; redirects are still not followed.
func TestAlertWebhookSelfHosted(t *testing.T) {
	srv := newHookServer(t)
	defer httpclient.SetPublicEndpointsForTest(false)()
	port := srv.Listener.Addr().(*net.TCPAddr).Port

	for _, url := range []string{srv.URL + "/hook", fmt.Sprintf("http://localhost:%d/hook", port)} {
		if err := sendTest(url, ""); err != nil {
			t.Fatalf("self-hosted %s: %v", url, err)
		}
	}
	srv.redirectTo.Store(srv.URL + "/leak")
	if err := sendTest(srv.URL+"/start", ""); err == nil || !strings.Contains(err.Error(), "redirect") {
		t.Fatalf("self-hosted redirect: err = %v, want a redirect failure", err)
	}
	if n := srv.leaks.Load(); n != 0 {
		t.Fatalf("self-hosted redirect was followed")
	}

	closed := httptest.NewServer(http.NotFoundHandler())
	closedURL := closed.URL
	closed.Close()
	err := sendTest(closedURL+"/hook", "")
	if err == nil || err.Error() == httpclient.EgressFailedMessage {
		t.Fatalf("self-hosted unreachable: err = %v, want the detailed error", err)
	}
}

// A stored row that no longer validates fails with the generic error instead
// of being sent.
func TestAlertWebhookStoredInvalidURL(t *testing.T) {
	defer httpclient.SetPublicEndpointsForTest(true)()
	for _, url := range []string{"ftp://hooks.customer.example/", "http://user:pw@hooks.customer.example/", "http:///nohost"} {
		wantGeneric(t, url, sendTest(url, ""))
	}
}

func TestAlertWebhookPreservesSelfHostedBasicAuth(t *testing.T) {
	defer httpclient.SetPublicEndpointsForTest(false)()
	var authorized atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		authorized.Store(ok && user == "receiver" && pass == "test-password")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	endpoint := strings.Replace(srv.URL, "http://", "http://receiver:test-password@", 1)
	if err := sendTest(endpoint, ""); err != nil {
		t.Fatal(err)
	}
	if !authorized.Load() {
		t.Fatal("receiver did not receive Basic authentication")
	}
}
