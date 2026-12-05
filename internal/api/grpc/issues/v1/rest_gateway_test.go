package issues

import (
	"context"
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"

	"github.com/everstacklabs/everstack/pkg/grpc/everstack/issues/v1/issuesconnect"
)

// TestIssuesRESTRoutesReachTheConnectHandler checks that the IssuesService
// REST routes (GET /v1/issues, GET /v1/issues/{fingerprint}, POST
// /v1/issues/{fingerprint}/status) are mounted by RegisterGateway and land on
// the Connect handler. Without a tenant the handler's fail-closed check
// answers 403; before RegisterGateway was implemented every route was 404.
func TestIssuesRESTRoutesReachTheConnectHandler(t *testing.T) {
	srv := CreateServer(context.Background(), nil)
	path, handler := issuesconnect.NewIssuesServiceHandler(srv)
	mux := http.NewServeMux()
	mux.Handle(path, handler)
	backend := httptest.NewUnstartedServer(mux)
	backend.EnableHTTP2 = true
	backend.StartTLS()
	t.Cleanup(backend.Close)

	gwMux := runtime.NewServeMux()
	creds := credentials.NewTLS(&tls.Config{InsecureSkipVerify: true}) //nolint:gosec // test-only self-signed server
	if err := srv.RegisterGateway(context.Background(), gwMux,
		strings.TrimPrefix(backend.URL, "https://"), []grpc.DialOption{grpc.WithTransportCredentials(creds)}); err != nil {
		t.Fatal(err)
	}
	front := httptest.NewServer(gwMux)
	t.Cleanup(front.Close)

	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/v1/issues", ""},
		{http.MethodGet, "/v1/issues/fp_1", ""},
		{http.MethodPost, "/v1/issues/fp_1/status", `{"status":2}`},
	} {
		req, _ := http.NewRequest(tc.method, front.URL+tc.path, strings.NewReader(tc.body))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(body), "tenant context missing") {
			t.Fatalf("%s %s: want 403 tenant context missing, got %d %s", tc.method, tc.path, resp.StatusCode, body)
		}
	}
}
