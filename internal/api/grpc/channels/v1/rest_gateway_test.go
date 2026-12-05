package channels

import (
	"context"
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"

	channelstore "github.com/everstacklabs/everstack/internal/channels"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/channels/v1/channelsconnect"
)

// listOnlyStore answers ListChannelConfigs from a fixed
// set of records, scoped by tenant. Every other method panics (nil embed).
type listOnlyStore struct {
	channelstore.ChannelStore
	records []*channelstore.ChannelConfigRecord
}

func (s *listOnlyStore) ListChannelConfigs(_ context.Context, tenantID string, _ *string, _ *string, _ *bool, _, _ int32) ([]*channelstore.ChannelConfigRecord, int32, error) {
	var out []*channelstore.ChannelConfigRecord
	for _, r := range s.records {
		if r.TenantID == tenantID {
			out = append(out, r)
		}
	}
	return out, int32(len(out)), nil
}

// TestChannelsRESTRoutesReachTheConnectHandler drives GET /v1/channels the
// way production wires it: the grpc-gateway mux, registered through the
// server's own RegisterGateway, dialing the Connect handler over gRPC, with an
// interceptor standing in for the API-key interceptor (bearer -> tenant).
// Before RegisterGateway was implemented these routes returned 404.
func TestChannelsRESTRoutesReachTheConnectHandler(t *testing.T) {
	store := &listOnlyStore{records: []*channelstore.ChannelConfigRecord{
		{ID: "ch_a", TenantID: "tenant-a", Name: "a-only", Platform: "slack"},
		{ID: "ch_b", TenantID: "tenant-b", Name: "b-only", Platform: "slack"},
	}}
	srv := CreateServer(context.Background(), store, nil, nil)

	authn := connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			if tenant := strings.TrimPrefix(req.Header().Get("Authorization"), "Bearer "); tenant != "" {
				ctx = contextkeys.WithAuthenticatedAPIKey(ctx, tenant, "hash-"+tenant)
			}
			return next(ctx, req)
		}
	})
	path, handler := channelsconnect.NewChannelsServiceHandler(srv, connect.WithInterceptors(authn))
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

	get := func(path, tenant string) (int, string) {
		req, _ := http.NewRequest(http.MethodGet, front.URL+path, nil)
		if tenant != "" {
			req.Header.Set("Authorization", "Bearer "+tenant)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}

	code, body := get("/v1/channels", "tenant-a")
	if code != http.StatusOK || !strings.Contains(body, "a-only") || strings.Contains(body, "b-only") {
		t.Fatalf("tenant A GET /v1/channels: %d %s", code, body)
	}
	// No tenant: the handler's own fail-closed check answers, not a 404.
	if code, body := get("/v1/channels", ""); code != http.StatusForbidden {
		t.Fatalf("no tenant GET /v1/channels: want 403, got %d %s", code, body)
	}
}
