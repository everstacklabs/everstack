package executor

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/outboundguard"
	"github.com/everstacklabs/everstack/internal/providers/httpclient"
)

// loopbackServer is an httptest server, so it listens on 127.0.0.1: the kind
// of internal target a tenant must not reach from a shared gateway.
func loopbackServer(t *testing.T, body string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func execCtx() *ExecutionContext {
	return &ExecutionContext{RequestID: "req", TenantID: "tenant", CorrelationID: "corr"}
}

func webhookConfig(url string) *FunctionConfig {
	return &FunctionConfig{ID: "fn", Name: "fn", Mode: ModeWebhook, WebhookURL: url}
}

func proxyConfig(url string) *FunctionConfig {
	return &FunctionConfig{ID: "fn", Name: "fn", Mode: ModeProxy, ProxyBaseURL: url, ProxyPath: "/lookup"}
}

// functionCall runs one function call to url through a freshly built
// executor, so no pooled connection carries over between cases.
type functionCall struct {
	name string
	run  func(url string) (*ToolResult, error)
}

// bothExecutors covers every executor that calls a tenant-chosen URL. The
// proxy case takes url as its base URL with no path, so url is requested as is.
var bothExecutors = []functionCall{
	{"webhook", func(url string) (*ToolResult, error) {
		return NewWebhookExecutor().Execute(context.Background(), execCtx(), webhookConfig(url), nil)
	}},
	{"proxy", func(url string) (*ToolResult, error) {
		cfg := &FunctionConfig{ID: "fn", Name: "fn", Mode: ModeProxy, ProxyBaseURL: url}
		return NewProxyExecutor().Execute(context.Background(), execCtx(), cfg, nil)
	}},
}

// useFakeDNS resolves each listed host to its address through the guarded
// dialer and really connects to target, so public and rebinding hostnames can
// be tested without a network. Hosts not listed fail to resolve.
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

func wantBlocked(t *testing.T, label string, result *ToolResult, err error) {
	t.Helper()
	if !errors.Is(err, outboundguard.ErrBlocked) {
		t.Fatalf("%s = %v, want outboundguard.ErrBlocked", label, err)
	}
	if result == nil || result.Success {
		t.Fatalf("%s: result %+v, want failure", label, result)
	}
}

// Every literal internal address, and a hostname the real resolver maps to
// loopback, is refused before a connection is made.
func TestFunctionsRefuseInternalTargetsWhenPublicRequired(t *testing.T) {
	srv, hits := loopbackServer(t, `{"ok":true}`)
	defer httpclient.SetPublicEndpointsForTest(true)()
	port := srv.Listener.Addr().(*net.TCPAddr).Port

	targets := []struct{ name, url string }{
		{"loopback", srv.URL},
		{"localhost hostname", fmt.Sprintf("http://localhost:%d/", port)},
		{"IPv6 loopback", fmt.Sprintf("http://[::1]:%d/", port)},
		{"IPv4-mapped IPv6 loopback", fmt.Sprintf("http://[::ffff:127.0.0.1]:%d/", port)},
		{"this network", fmt.Sprintf("http://0.0.0.0:%d/", port)},
		{"decimal loopback", fmt.Sprintf("http://2130706433:%d/", port)},
		{"hex loopback", fmt.Sprintf("http://0x7f000001:%d/", port)},
		{"cluster service", "http://10.43.0.1/"},
		{"peer pod", "http://10.42.0.17:8123/"},
		{"RFC1918 172.16/12", "http://172.16.0.1/"},
		{"RFC1918 192.168/16", "http://192.168.1.1/"},
		{"CGNAT and Tailscale", "http://100.64.0.1/"},
		{"cloud metadata", "http://169.254.169.254/latest/meta-data/"},
		{"IPv6 unique local", "http://[fd00::1]/"},
		{"IPv6 link-local", "http://[fe80::1]/"},
		{"multicast", "http://224.0.0.1/"},
	}
	for _, fn := range bothExecutors {
		for _, tc := range targets {
			t.Run(fn.name+"/"+tc.name, func(t *testing.T) {
				result, err := fn.run(tc.url)
				wantBlocked(t, fn.name+" to "+tc.url, result, err)
			})
		}
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("internal server received %d requests", n)
	}
}

// The DNS form of the attack: a public-looking name that resolves to a
// private address, alone or among public ones, is refused at dial time.
func TestFunctionsRefuseHostnamesResolvingToPrivateAddresses(t *testing.T) {
	srv, hits := loopbackServer(t, `{"ok":true}`)
	defer httpclient.SetPublicEndpointsForTest(true)()
	useFakeDNS(t, map[string][]string{
		"looks-public.example": {"10.43.0.1"},
		"mixed.example":        {"93.184.216.34", "169.254.169.254"},
		"mapped.example":       {"::ffff:10.0.0.1"},
	}, srv)

	for _, fn := range bothExecutors {
		for _, host := range []string{"looks-public.example", "mixed.example", "mapped.example"} {
			result, err := fn.run("http://" + host + "/hook")
			wantBlocked(t, fn.name+" to "+host, result, err)
		}
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("private target received %d requests", n)
	}
}

// A public destination stays reachable with the guard on.
func TestFunctionsReachPublicTargetsWhenPublicRequired(t *testing.T) {
	srv, hits := loopbackServer(t, `{"ok":true}`)
	defer httpclient.SetPublicEndpointsForTest(true)()
	useFakeDNS(t, map[string][]string{"api.customer.example": {"93.184.216.34"}}, srv)

	for _, fn := range bothExecutors {
		result, err := fn.run("http://api.customer.example/hook")
		if err != nil || !result.Success {
			t.Fatalf("%s to public host: result %+v, err %v", fn.name, result, err)
		}
	}
	if n := hits.Load(); n != int32(len(bothExecutors)) {
		t.Fatalf("public server received %d requests, want %d", n, len(bothExecutors))
	}
}

// Every redirect hop dials through the guard: a public server cannot bounce
// a function call onto an internal address, while public-to-public
// redirects still work.
func TestFunctionRedirectsAreCheckedOnEveryHop(t *testing.T) {
	var leaks, finals atomic.Int32
	var redirectTo atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/start":
			http.Redirect(w, r, redirectTo.Load().(string), http.StatusFound)
		case "/final":
			finals.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			leaks.Add(1)
		}
	}))
	t.Cleanup(srv.Close)
	defer httpclient.SetPublicEndpointsForTest(true)()
	useFakeDNS(t, map[string][]string{
		"public.example":     {"93.184.216.34"},
		"public-two.example": {"93.184.216.35"},
		"internal.example":   {"10.43.0.1"},
	}, srv)

	blocked := []string{
		"http://169.254.169.254/latest/meta-data/",
		srv.URL + "/leak",
		"http://internal.example/leak",
	}
	for _, fn := range bothExecutors {
		for _, target := range blocked {
			redirectTo.Store(target)
			result, err := fn.run("http://public.example/start")
			wantBlocked(t, fn.name+" redirected to "+target, result, err)
		}

		redirectTo.Store("http://public-two.example/final")
		result, err := fn.run("http://public.example/start")
		if err != nil || !result.Success {
			t.Fatalf("%s public-to-public redirect: result %+v, err %v", fn.name, result, err)
		}
	}
	if n := leaks.Load(); n != 0 {
		t.Fatalf("redirect reached an internal target %d times", n)
	}
	if n := finals.Load(); n != int32(len(bothExecutors)) {
		t.Fatalf("public redirect target received %d requests, want %d", n, len(bothExecutors))
	}
}

// Self-hosted gateways (switch off) keep reaching private addresses, by IP,
// by name and through redirects.
func TestFunctionsReachPrivateTargetsWithoutTheSwitch(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			http.Redirect(w, r, "/final", http.StatusFound)
			return
		}
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(srv.Close)
	defer httpclient.SetPublicEndpointsForTest(false)()
	port := srv.Listener.Addr().(*net.TCPAddr).Port

	targets := []string{srv.URL, fmt.Sprintf("http://localhost:%d/", port), srv.URL + "/start"}
	for _, fn := range bothExecutors {
		for _, target := range targets {
			result, err := fn.run(target)
			if err != nil || !result.Success {
				t.Fatalf("%s to %s: result %+v, err %v", fn.name, target, result, err)
			}
		}
	}
	if want := int32(len(bothExecutors) * len(targets)); hits.Load() != want {
		t.Fatalf("server received %d requests, want %d", hits.Load(), want)
	}
}

func TestFunctionResponsesAreCapped(t *testing.T) {
	big := `"` + strings.Repeat("a", maxFunctionResponseBytes) + `"`
	srv, _ := loopbackServer(t, big)
	defer httpclient.SetPublicEndpointsForTest(false)()

	if _, err := NewWebhookExecutor().Execute(context.Background(), execCtx(), webhookConfig(srv.URL), nil); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("webhook oversized response = %v, want size error", err)
	}
	if _, err := NewProxyExecutor().Execute(context.Background(), execCtx(), proxyConfig(srv.URL), nil); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("proxy oversized response = %v, want size error", err)
	}
}

// The Docker localhost rewrite is a self-hosted convenience. With the guard
// on it must not turn a loopback URL into host.docker.internal (a private
// host address) behind the tenant's back.
func TestResolveWebhookURLRewritesOnlyWhenSelfHosted(t *testing.T) {
	prev := runningInDocker
	runningInDocker = func() bool { return true }
	t.Cleanup(func() { runningInDocker = prev })
	const in = "http://localhost:8080/hook"

	restore := httpclient.SetPublicEndpointsForTest(true)
	if got := resolveWebhookURL(in); got != in {
		t.Fatalf("public required: resolveWebhookURL(%q) = %q, want unchanged", in, got)
	}
	restore()

	defer httpclient.SetPublicEndpointsForTest(false)()
	if got, want := resolveWebhookURL(in), "http://host.docker.internal:8080/hook"; got != want {
		t.Fatalf("self-hosted: resolveWebhookURL(%q) = %q, want %q", in, got, want)
	}
}
