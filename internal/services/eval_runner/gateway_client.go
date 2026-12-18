package eval_runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/everstacklabs/everstack/internal/api/internalauth"
	"github.com/everstacklabs/everstack/internal/evaluations"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	traces "github.com/everstacklabs/everstack/internal/query/handlers/traces"
	usagepb "github.com/everstacklabs/everstack/pkg/grpc/everstack/usage/v1"
)

// There is one listener per gateway process. Register its actual port before
// starting workers so generation, runs and live scoring use the same endpoint.
var gatewayPort atomic.Int32

func ConfigureGatewayPort(port int) {
	if port > 0 && port <= 65535 {
		gatewayPort.Store(int32(port))
	}
}

func runnerSetting(name string) string {
	for _, prefix := range []string{"EVS_", "MF_"} {
		if v := strings.TrimSpace(os.Getenv(prefix + "EVAL_RUNNER_" + name)); v != "" {
			return v
		}
	}
	return ""
}

func GatewayURL() string {
	if override := runnerSetting("GATEWAY_URL"); override != "" {
		return strings.TrimRight(override, "/")
	}
	port := gatewayPort.Load()
	if port == 0 {
		port = 8089
	}
	return fmt.Sprintf("http://localhost:%d", port)
}

var gatewayHTTPClient = &http.Client{
	// Headers carry tenant data and a credential. Never follow redirects, even
	// on the same hostname (a redirect may change the port or method).
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

type gatewayResult struct {
	dispatched    bool
	receipt       *usagepb.InferenceReceipt
	estimatedUSD  float64
	data          map[string]any
	correlationID string
	latencyMS     int64
}

// An explicit API key is required for a remote service. Never put a
// process-local credential on the wire to a non-loopback host.
func newGatewayRequest(ctx context.Context, tenantID, sessionID string, payload map[string]any) (*http.Request, error) {
	if strings.TrimSpace(tenantID) == "" || (contextkeys.GetTenantID(ctx) != "" && contextkeys.GetTenantID(ctx) != tenantID) {
		return nil, errors.New("evaluation needs a matching tenant")
	}
	base, err := url.Parse(GatewayURL())
	if err != nil || base.Hostname() == "" || base.User != nil || base.RawQuery != "" || base.Fragment != "" || (base.Scheme != "http" && base.Scheme != "https") {
		return nil, errors.New("invalid evaluation gateway URL")
	}
	host := base.Hostname()
	local := strings.EqualFold(host, "localhost") || net.ParseIP(host).IsLoopback()
	key := runnerSetting("API_KEY")
	if !local && (key == "" || base.Scheme != "https") {
		return nil, errors.New("remote evaluation gateway requires HTTPS and an evaluation API key")
	}
	method, endpoint := http.MethodGet, "/v1/models"
	var body io.Reader
	if payload != nil {
		method, endpoint = http.MethodPost, "/v1/chat/completions"
		data, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("encode evaluation request: %w", err)
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, base.String()+endpoint, body)
	if err != nil {
		return nil, errors.New("invalid evaluation gateway endpoint")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-tenant-id", tenantID)
	if sessionID != "" {
		req.Header.Set("x-session-id", sessionID)
	}
	if key != "" {
		req.Header.Set("x-evs-api-key", key)
		req.Header.Set("x-mf-api-key", key)
		// The SDK placeholder requests OpenAI response normalization. Authentication
		// uses the explicit API key and enforces its inference permissions.
		req.Header.Set("Authorization", "Bearer everstack")
	} else {
		internalauth.SetHeader(req.Header)
	}
	return req, nil
}

// A nil payload lists available models. All other requests are non-streaming
// chat completions. Fail closed on empty or malformed completions, and keep
// provider response bodies out of errors persisted to run history.
func callGateway(ctx context.Context, tenantID, sessionID string, payload map[string]any, timeout time.Duration) (gatewayResult, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var result gatewayResult
	req, err := newGatewayRequest(ctx, tenantID, sessionID, payload)
	if err != nil {
		return result, err
	}
	start := time.Now()
	result.dispatched = true
	resp, err := gatewayHTTPClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		return result, errors.New("could not reach the evaluation gateway")
	}
	defer resp.Body.Close()
	result.correlationID = resp.Header.Get("X-Correlation-ID")
	result.latencyMS = time.Since(start).Milliseconds()
	if payload != nil && internalauth.IsInternalRequest(req) {
		result.receipt = evaluations.DecodeInference(resp.Header.Get("Grpc-Metadata-" + evaluations.InferenceHeader))
		raw := resp.Header.Get("Grpc-Metadata-" + evaluations.EstimatedCostHeader)
		if price, err := strconv.ParseFloat(raw, 64); err == nil && price > 0 && !math.IsInf(price, 0) {
			result.estimatedUSD = price
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return result, fmt.Errorf("gateway request failed (HTTP %d)", resp.StatusCode)
	}
	result.data, err = evaluations.ReadGatewayResult(resp.Body)
	result.latencyMS = time.Since(start).Milliseconds()
	if err != nil {
		return result, err
	}
	if payload != nil && evaluations.CompletionMessage(result.data) == nil {
		return result, errors.New("gateway returned no model response")
	}
	return result, nil
}

// GenerateText also accepts structured content parts returned by older gateways.
func GenerateText(ctx context.Context, tenantID string, payload map[string]any, timeout time.Duration) (string, error) {
	if payload == nil {
		return "", errors.New("missing chat request")
	}
	result, err := callGateway(ctx, tenantID, traces.AuxiliarySessionPrefix+uuid.NewString(), payload, timeout)
	if g, _ := ctx.Value(gradingKey{}).(*gradingUsage); g != nil {
		g.add(result.inference())
	}
	if err != nil {
		return "", err
	}
	content := evaluations.CompletionText(result.data)
	if strings.TrimSpace(content) == "" {
		return "", errors.New("empty response from model")
	}
	return content, nil
}
