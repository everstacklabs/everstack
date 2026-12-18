package eval_runner

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/api/internalauth"
	"github.com/everstacklabs/everstack/internal/evaluations"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	usagepb "github.com/everstacklabs/everstack/pkg/grpc/everstack/usage/v1"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func TestEvaluationPrivateReceiptWinsAndCannotBeSpoofedByRemote(t *testing.T) {
	clearGatewayOverrides(t)
	header := evaluations.EncodeInference(&usagepb.InferenceReceipt{EstimatedUsd: proto.Float64(0), CallCount: 1, InputTokens: 10})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Grpc-Metadata-"+evaluations.InferenceHeader, header)
		w.Header().Set("Grpc-Metadata-"+evaluations.EstimatedCostHeader, "0.8")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"Answer"}}],"usage":{"answer_inference":{"estimatedUsd":0.9},"grading_inference":{"estimatedUsd":0.9}}}`)
	}))
	defer srv.Close()
	t.Setenv("EVS_EVAL_RUNNER_GATEWAY_URL", srv.URL)
	for _, key := range []string{"", "explicit"} {
		t.Setenv("EVS_EVAL_RUNNER_API_KEY", key)
		result, err := callGateway(t.Context(), "org", "d", map[string]any{"model": "local"}, time.Second)
		require.NoError(t, err)
		price := result.inference()
		if key == "" {
			require.NotNil(t, price.EstimatedUsd)
			require.Zero(t, *price.EstimatedUsd)
			require.EqualValues(t, 10, price.InputTokens)
		} else {
			require.Nil(t, price.EstimatedUsd)
			require.EqualValues(t, 1, price.UnpricedCalls)
		}
		data, err := itemUsage(result.data, price, nil)
		require.NoError(t, err)
		require.NotContains(t, string(data), "0.9")
		require.NotContains(t, string(data), "grading_inference")
	}
}

func clearGatewayOverrides(t *testing.T) {
	t.Helper()
	for _, key := range []string{"MF_EVAL_RUNNER_GATEWAY_URL", "EVS_EVAL_RUNNER_GATEWAY_URL", "MF_EVAL_RUNNER_API_KEY", "EVS_EVAL_RUNNER_API_KEY"} {
		t.Setenv(key, "")
	}
}
func TestEvaluationGatewayEndpoint(t *testing.T) {
	clearGatewayOverrides(t)
	old := gatewayPort.Swap(0)
	t.Cleanup(func() { gatewayPort.Store(old) })
	if got := GatewayURL(); got != "http://localhost:8089" {
		t.Fatalf("default = %q", got)
	}
	ConfigureGatewayPort(18289)
	if got := GatewayURL(); got != "http://localhost:18289" {
		t.Fatalf("listener = %q", got)
	}
	t.Setenv("MF_EVAL_RUNNER_GATEWAY_URL", "http://gw.internal:9000")
	if got := GatewayURL(); got != "http://gw.internal:9000" {
		t.Fatalf("legacy override = %q", got)
	}
	ctx := contextkeys.WithTenantID(context.Background(), "tenant")
	for _, addr := range []string{"http://example.invalid", "https://example.invalid", "http://localhost.invalid", "http://name:password@localhost", "http://localhost?redirect=other", "file:///etc", "https://127.0.0.1@other.invalid"} {
		t.Setenv("EVS_EVAL_RUNNER_GATEWAY_URL", addr)
		if _, err := newGatewayRequest(ctx, "tenant", "", nil); err == nil {
			t.Errorf("accepted %q for internal call", addr)
		}
	}
	t.Setenv("EVS_EVAL_RUNNER_GATEWAY_URL", "http://[::1]:8600/")
	for _, id := range []string{"", "other"} {
		if _, err := newGatewayRequest(ctx, id, "", nil); err == nil {
			t.Error("accepted missing or inconsistent tenant")
		}
	}
	req, err := newGatewayRequest(ctx, "tenant", "", nil)
	if err != nil || !internalauth.IsInternalRequest(req) || req.URL.Path != "/v1/models" || req.Method != "GET" {
		t.Fatalf("local models request: %v", err)
	}
	t.Setenv("MF_EVAL_RUNNER_API_KEY", "legacy")
	t.Setenv("EVS_EVAL_RUNNER_API_KEY", "explicit")
	t.Setenv("EVS_EVAL_RUNNER_GATEWAY_URL", "https://eval.example.invalid/prefix/")
	req, err = newGatewayRequest(ctx, "tenant", "dataset", map[string]any{"model": "test"})
	if err != nil || internalauth.IsInternalRequest(req) || req.URL.Path != "/prefix/v1/chat/completions" || req.Header.Get("x-evs-api-key") != "explicit" || req.Header.Get("x-session-id") != "dataset" || req.Header.Get("x-tenant-id") != "tenant" || req.Header.Get("Authorization") != "Bearer everstack" {
		t.Fatalf("remote completion header mismatch, err=%v", err)
	}
	t.Setenv("EVS_EVAL_RUNNER_GATEWAY_URL", "http://eval.example.invalid")
	if _, err := newGatewayRequest(ctx, "tenant", "", nil); err == nil {
		t.Error("sent API key over unencrypted remote connection")
	}
}

func TestEvaluationGatewayFailureDetails(t *testing.T) {
	clearGatewayOverrides(t)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("forwarded an authenticated redirect") }))
	defer target.Close()
	for _, tc := range []struct {
		status     int
		body, want string
	}{
		{307, "", "HTTP 307"}, {500, "private provider detail", "HTTP 500"}, {200, "private provider detail", "invalid JSON"}, {200, `{"choices":[]}`, "no model response"},
	} {
		gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Correlation-ID", "request")
			if tc.status == 307 {
				w.Header().Set("Location", target.URL)
			}
			w.WriteHeader(tc.status)
			io.WriteString(w, tc.body)
		}))
		t.Setenv("EVS_EVAL_RUNNER_GATEWAY_URL", gateway.URL)
		got, err := callGateway(context.Background(), "tenant", "", map[string]any{"stream": false}, time.Second)
		gateway.Close()
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private") || got.correlationID != "request" {
			t.Errorf("status %d: want %q and request ID, got %v", tc.status, tc.want, err)
		}
	}
}

func TestEvaluationGatewayCost(t *testing.T) {
	clearGatewayOverrides(t)
	for _, tc := range []struct {
		header, key string
		want        float64
	}{
		{"0.00000035", "", 3.5e-7},
		{"not a price", "", 0}, {"NaN", "", 0}, {"+Inf", "", 0}, {"-1", "", 0},
		{"0.02", "explicit", 0},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Grpc-Metadata-X-Evs-Eval-Cost-Usd", tc.header)
			_, _ = io.WriteString(w, `{"result":{"choices":[{"message":{"content":"Answer"}}]}}`)
		}))
		t.Setenv("EVS_EVAL_RUNNER_GATEWAY_URL", srv.URL)
		t.Setenv("EVS_EVAL_RUNNER_API_KEY", tc.key)
		result, err := callGateway(contextkeys.WithTenantID(t.Context(), "org"), "org", "d", map[string]any{"model": "local"}, time.Second)
		srv.Close()
		if err != nil || result.estimatedUSD != tc.want {
			t.Fatalf("header %s got %g want %g, err %v", tc.header, result.estimatedUSD, tc.want, err)
		}
	}
}
