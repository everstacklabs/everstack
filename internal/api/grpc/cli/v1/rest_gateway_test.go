package v1

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"
	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/jmoiron/sqlx"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/cli/v1/cliconnect"
)

// TestWhoamiRESTRouteReachesTheConnectHandler drives GET /v1/cli/whoami the
// way production wires it: the grpc-gateway mux, registered through
// CLIServer.RegisterGateway, dialing the Connect handler over gRPC. The
// interceptor stands in for the API-key middleware, which installs the
// key's principal (user + tenant) before the handler runs. Before
// RegisterGateway existed this route returned 404 and only Connect callers
// could reach Whoami.
func TestWhoamiRESTRouteReachesTheConnectHandler(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	mock.MatchExpectationsInOrder(false)
	mock.ExpectQuery(`SELECT email FROM users`).WithArgs("user-1").
		WillReturnRows(sqlmock.NewRows([]string{"email"}).AddRow("dev@example.test"))
	mock.ExpectQuery(`SELECT slug FROM organizations`).WithArgs("org-1").
		WillReturnRows(sqlmock.NewRows([]string{"slug"}).AddRow("acme"))
	srv := NewCLIServer(sqlx.NewDb(db, "sqlmock"), nil)

	principal := connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			if req.Header().Get("x-evs-api-key") == "evs-test-key" {
				ctx = contextkeys.WithUserID(ctx, "user-1")
				ctx = contextkeys.WithTenantID(ctx, "org-1")
			}
			return next(ctx, req)
		}
	})
	path, handler := cliconnect.NewCLIServiceHandler(srv, connect.WithInterceptors(principal))
	mux := http.NewServeMux()
	mux.Handle(path, handler)
	backend := httptest.NewUnstartedServer(mux)
	backend.EnableHTTP2 = true
	backend.StartTLS()
	t.Cleanup(backend.Close)

	// Production's gatewayRequestMetadata forwards the API key header to the
	// backend; a bare mux would drop it.
	gwMux := runtime.NewServeMux(runtime.WithMetadata(func(_ context.Context, r *http.Request) metadata.MD {
		if v := r.Header.Get("x-evs-api-key"); v != "" {
			return metadata.Pairs("x-evs-api-key", v)
		}
		return nil
	}))
	creds := credentials.NewTLS(&tls.Config{InsecureSkipVerify: true}) //nolint:gosec // test-only self-signed server
	if err := srv.RegisterGateway(context.Background(), gwMux,
		strings.TrimPrefix(backend.URL, "https://"), []grpc.DialOption{grpc.WithTransportCredentials(creds)}); err != nil {
		t.Fatal(err)
	}
	front := httptest.NewServer(gwMux)
	t.Cleanup(front.Close)

	get := func(key string) (int, []byte) {
		req, _ := http.NewRequest(http.MethodGet, front.URL+"/v1/cli/whoami", nil)
		if key != "" {
			req.Header.Set("x-evs-api-key", key)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, body
	}

	code, body := get("evs-test-key")
	if code != http.StatusOK {
		t.Fatalf("GET /v1/cli/whoami: %d %s", code, body)
	}
	var who map[string]any
	if err := json.Unmarshal(body, &who); err != nil {
		t.Fatalf("decode whoami: %v (%s)", err, body)
	}
	if who["userId"] != "user-1" || who["orgId"] != "org-1" || who["email"] != "dev@example.test" || who["orgSlug"] != "acme" {
		t.Fatalf("whoami body = %s", body)
	}

	if code, body := get(""); code != http.StatusUnauthorized {
		t.Fatalf("GET /v1/cli/whoami without a key: want 401, got %d %s", code, body)
	}
}
