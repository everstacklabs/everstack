package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	cliClient "github.com/everstacklabs/everstack/internal/cli/client"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1/agentsconnect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// Client uses typed Connect RPCs where available and keeps REST for raw
// streaming and exec endpoints that have no RPC.
type Client struct {
	baseURL    string
	apiKey     string
	tenantID   string
	httpClient *http.Client
	rpc        agentsconnect.AgentsServiceClient
	ctx        context.Context
	initErr    error
}

// APIError wraps non-2xx API responses.
type APIError struct {
	Method     string
	Path       string
	StatusCode int
	Body       string
}

func (e *APIError) Error() string {
	trimmed := strings.TrimSpace(e.Body)
	// The gateway answers with {"error": "..."} or {"message": "..."}; show
	// that sentence rather than the raw request and body.
	var body struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	if json.Unmarshal([]byte(trimmed), &body) == nil {
		if msg := strings.TrimSpace(firstNonEmptyString(body.Error, body.Message)); msg != "" {
			return fmt.Sprintf("%s (HTTP %d)", msg, e.StatusCode)
		}
	}
	if trimmed == "" {
		return fmt.Sprintf("%s %s failed with status %d", e.Method, e.Path, e.StatusCode)
	}
	return fmt.Sprintf("%s %s failed with status %d: %s", e.Method, e.Path, e.StatusCode, trimmed)
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func NewClient(baseURL, apiKey, tenantID string, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return &Client{
		baseURL:  strings.TrimRight(baseURL, "/"),
		apiKey:   apiKey,
		tenantID: tenantID,
		ctx:      context.Background(),
		httpClient: &http.Client{
			Timeout: timeout,
		},
	}
}

func (c *Client) callContext() context.Context {
	if c.ctx != nil {
		return c.ctx
	}
	return context.Background()
}

func (c *Client) connectReady() error {
	if c.initErr != nil {
		return c.initErr
	}
	if c.rpc == nil {
		return fmt.Errorf("sandbox Connect client is not configured")
	}
	return nil
}

func protoMap(msg proto.Message) (map[string]interface{}, error) {
	data, err := (protojson.MarshalOptions{
		UseProtoNames:  true,
		UseEnumNumbers: true,
	}).Marshal(msg)
	if err != nil {
		return nil, fmt.Errorf("encode response: %w", err)
	}
	var out map[string]interface{}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	return out, nil
}

func mapToProto(in map[string]interface{}, msg proto.Message) error {
	data, err := json.Marshal(in)
	if err != nil {
		return fmt.Errorf("marshal request: %w", err)
	}
	if err := (protojson.UnmarshalOptions{}).Unmarshal(data, msg); err != nil {
		return fmt.Errorf("decode request: %w", err)
	}
	return nil
}

func (c *Client) doJSON(method, path string, query url.Values, body interface{}, out interface{}) ([]byte, error) {
	return c.doJSONContext(c.callContext(), method, path, query, body, out)
}

func (c *Client) doJSONWith(hc *http.Client, method, path string, query url.Values, body interface{}, out interface{}) ([]byte, error) {
	return c.doJSONWithContext(c.callContext(), hc, method, path, query, body, out)
}

func (c *Client) doJSONContext(ctx context.Context, method, path string, query url.Values, body interface{}, out interface{}) ([]byte, error) {
	return c.doJSONWithContext(ctx, c.httpClient, method, path, query, body, out)
}

func (c *Client) doJSONWithContext(ctx context.Context, hc *http.Client, method, path string, query url.Values, body interface{}, out interface{}) ([]byte, error) {
	if c.initErr != nil {
		return nil, c.initErr
	}
	if query == nil {
		query = url.Values{}
	}

	fullURL := c.baseURL + path
	if len(query) > 0 {
		fullURL += "?" + query.Encode()
	}

	var bodyReader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("marshal request body: %w", err)
		}
		bodyReader = bytes.NewReader(data)
	}

	req, err := http.NewRequestWithContext(ctx, method, fullURL, bodyReader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	setCredentialHeader(req, c.apiKey)

	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response body: %w", err)
	}

	if resp.StatusCode >= 300 {
		return nil, &APIError{
			Method:     method,
			Path:       path,
			StatusCode: resp.StatusCode,
			Body:       string(respBody),
		}
	}

	if out != nil && len(respBody) > 0 {
		if err := json.Unmarshal(respBody, out); err != nil {
			return nil, fmt.Errorf("decode response JSON: %w", err)
		}
	}

	return respBody, nil
}

func (c *Client) streamSSE(ctx context.Context, path string, query url.Values, onEvent func(eventType, data string) error) error {
	if c.initErr != nil {
		return c.initErr
	}
	if query == nil {
		query = url.Values{}
	}
	fullURL := c.baseURL + path
	if len(query) > 0 {
		fullURL += "?" + query.Encode()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fullURL, nil)
	if err != nil {
		return err
	}
	setCredentialHeader(req, c.apiKey)
	req.Header.Set("Accept", "text/event-stream")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		return &APIError{Method: http.MethodGet, Path: path, StatusCode: resp.StatusCode, Body: string(body)}
	}

	decoder := newSSEDecoder(resp.Body)
	for {
		eventType, data, err := decoder.Next()
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, context.Canceled) {
				return nil
			}
			return err
		}
		if onEvent != nil {
			if err := onEvent(eventType, data); err != nil {
				return err
			}
		}
	}
}

func (c *Client) ListMachines() (*agentspb.ListSandboxMachinesResponse, error) {
	if err := c.connectReady(); err != nil {
		return nil, err
	}
	resp, err := c.rpc.ListSandboxMachines(c.callContext(), connect.NewRequest(&agentspb.ListSandboxMachinesRequest{}))
	if err != nil {
		return nil, cliClient.MapError(err)
	}
	return resp.Msg, nil
}

func (c *Client) CreateSandbox(body map[string]interface{}) (map[string]interface{}, error) {
	if err := c.connectReady(); err != nil {
		return nil, err
	}
	requestBody := make(map[string]interface{}, len(body)+1)
	for key, value := range body {
		requestBody[key] = value
	}
	if c.tenantID != "" {
		if _, ok := requestBody["tenant_id"]; !ok {
			requestBody["tenant_id"] = c.tenantID
		}
	}
	req := &agentspb.CreateSandboxRequest{}
	if err := mapToProto(requestBody, req); err != nil {
		return nil, err
	}
	resp, err := c.rpc.CreateSandbox(c.callContext(), connect.NewRequest(req))
	if err != nil {
		return nil, cliClient.MapError(err)
	}
	return protoMap(resp.Msg)
}

func (c *Client) ListSandboxInstances(status string, limit, offset int) ([]map[string]interface{}, int, error) {
	if err := c.connectReady(); err != nil {
		return nil, 0, err
	}
	req := &agentspb.ListSandboxInstancesRequest{TenantId: c.tenantID}
	if status != "" {
		statusName := sandboxStatusToProtoEnum(status)
		statusValue, ok := agentspb.SandboxStatus_value[statusName]
		if !ok {
			return nil, 0, fmt.Errorf("invalid sandbox status %q", status)
		}
		parsed := agentspb.SandboxStatus(statusValue)
		req.Status = &parsed
	}
	if limit > 0 {
		parsed := int32(limit)
		req.Limit = &parsed
	}
	if offset > 0 {
		parsed := int32(offset)
		req.Offset = &parsed
	}
	resp, err := c.rpc.ListSandboxInstances(c.callContext(), connect.NewRequest(req))
	if err != nil {
		return nil, 0, cliClient.MapError(err)
	}
	instances := make([]map[string]interface{}, 0, len(resp.Msg.GetInstances()))
	for _, instance := range resp.Msg.GetInstances() {
		mapped, mapErr := protoMap(instance)
		if mapErr != nil {
			return nil, 0, mapErr
		}
		instances = append(instances, mapped)
	}
	total := int(resp.Msg.GetTotal())
	if total == 0 {
		total = len(instances)
	}
	return instances, total, nil
}

func (c *Client) GetSandboxInstance(sandboxID string) (map[string]interface{}, error) {
	if err := c.connectReady(); err != nil {
		return nil, err
	}
	resp, err := c.rpc.GetSandboxInstance(c.callContext(), connect.NewRequest(&agentspb.GetSandboxInstanceRequest{
		TenantId:  c.tenantID,
		SandboxId: sandboxID,
	}))
	if err != nil {
		return nil, cliClient.MapError(err)
	}
	return protoMap(resp.Msg.GetInstance())
}

func (c *Client) GetSandboxOverview() (map[string]interface{}, error) {
	if err := c.connectReady(); err != nil {
		return nil, err
	}
	resp, err := c.rpc.GetSandboxOverview(c.callContext(), connect.NewRequest(&agentspb.GetSandboxOverviewRequest{TenantId: c.tenantID}))
	if err != nil {
		return nil, cliClient.MapError(err)
	}
	return protoMap(resp.Msg.GetOverview())
}

func (c *Client) ResolveSessionID(sandboxID string) (string, error) {
	inst, err := c.GetSandboxInstance(sandboxID)
	if err != nil {
		return "", err
	}
	sessionID := stringField(inst, "session_id", "sessionId")
	if sessionID == "" {
		return "", fmt.Errorf("sandbox %s does not include session_id in response", sandboxID)
	}
	return sessionID, nil
}

func (c *Client) DestroySandboxBySession(sessionID string) (map[string]interface{}, error) {
	if err := c.connectReady(); err != nil {
		return nil, err
	}
	resp, err := c.rpc.DestroySandbox(c.callContext(), connect.NewRequest(&agentspb.DestroySandboxRequest{
		TenantId:  c.tenantID,
		SessionId: sessionID,
	}))
	if err != nil {
		return nil, cliClient.MapError(err)
	}
	return protoMap(resp.Msg)
}

func (c *Client) RecreateSandbox(sandboxID, sessionID string) (map[string]interface{}, error) {
	if err := c.connectReady(); err != nil {
		return nil, err
	}
	resp, err := c.rpc.RecreateSandbox(c.callContext(), connect.NewRequest(&agentspb.RecreateSandboxRequest{
		TenantId:  c.tenantID,
		SandboxId: sandboxID,
		SessionId: sessionID,
	}))
	if err != nil {
		return nil, cliClient.MapError(err)
	}
	return protoMap(resp.Msg)
}

func (c *Client) ListSandboxEvents(sandboxID, eventType string, limit, offset int) ([]map[string]interface{}, int, error) {
	if err := c.connectReady(); err != nil {
		return nil, 0, err
	}
	req := &agentspb.ListSandboxEventsRequest{TenantId: c.tenantID, SandboxId: sandboxID}
	if eventType != "" {
		req.EventType = &eventType
	}
	if limit > 0 {
		parsed := int32(limit)
		req.Limit = &parsed
	}
	if offset > 0 {
		parsed := int32(offset)
		req.Offset = &parsed
	}
	resp, err := c.rpc.ListSandboxEvents(c.callContext(), connect.NewRequest(req))
	if err != nil {
		return nil, 0, cliClient.MapError(err)
	}
	events := make([]map[string]interface{}, 0, len(resp.Msg.GetEvents()))
	for _, event := range resp.Msg.GetEvents() {
		mapped, mapErr := protoMap(event)
		if mapErr != nil {
			return nil, 0, mapErr
		}
		events = append(events, mapped)
	}
	total := int(resp.Msg.GetTotal())
	if total == 0 {
		total = len(events)
	}
	return events, total, nil
}

func (c *Client) ListSandboxExecutions(sandboxID string, limit, offset int) ([]map[string]interface{}, int, error) {
	if err := c.connectReady(); err != nil {
		return nil, 0, err
	}
	req := &agentspb.ListSandboxExecutionsRequest{TenantId: c.tenantID, SandboxId: sandboxID}
	if limit > 0 {
		parsed := int32(limit)
		req.Limit = &parsed
	}
	if offset > 0 {
		parsed := int32(offset)
		req.Offset = &parsed
	}
	resp, err := c.rpc.ListSandboxExecutions(c.callContext(), connect.NewRequest(req))
	if err != nil {
		return nil, 0, cliClient.MapError(err)
	}
	executions := make([]map[string]interface{}, 0, len(resp.Msg.GetExecutions()))
	for _, execution := range resp.Msg.GetExecutions() {
		mapped, mapErr := protoMap(execution)
		if mapErr != nil {
			return nil, 0, mapErr
		}
		executions = append(executions, mapped)
	}
	total := int(resp.Msg.GetTotal())
	if total == 0 {
		total = len(executions)
	}
	return executions, total, nil
}

func (c *Client) GetSandboxStats(sessionID string) (map[string]interface{}, error) {
	if err := c.connectReady(); err != nil {
		return nil, err
	}
	resp, err := c.rpc.GetSandboxStats(c.callContext(), connect.NewRequest(&agentspb.GetSandboxStatsRequest{
		TenantId:  c.tenantID,
		SessionId: sessionID,
	}))
	if err != nil {
		return nil, cliClient.MapError(err)
	}
	return protoMap(resp.Msg.GetStats())
}

func (c *Client) ExposePort(sessionID string, port int, protocol string) (map[string]interface{}, error) {
	if err := c.connectReady(); err != nil {
		return nil, err
	}
	resp, err := c.rpc.ExposePort(c.callContext(), connect.NewRequest(&agentspb.ExposePortRequest{
		TenantId:  c.tenantID,
		SessionId: sessionID,
		Port:      int32(port),
		Protocol:  protocol,
	}))
	if err != nil {
		return nil, cliClient.MapError(err)
	}
	return protoMap(resp.Msg.GetMapping())
}

func (c *Client) UnexposePort(sessionID string, port int) (map[string]interface{}, error) {
	if err := c.connectReady(); err != nil {
		return nil, err
	}
	resp, err := c.rpc.UnexposePort(c.callContext(), connect.NewRequest(&agentspb.UnexposePortRequest{
		TenantId:  c.tenantID,
		SessionId: sessionID,
		Port:      int32(port),
	}))
	if err != nil {
		return nil, cliClient.MapError(err)
	}
	return protoMap(resp.Msg)
}

func (c *Client) ListExposedPorts(sessionID string) ([]map[string]interface{}, error) {
	if err := c.connectReady(); err != nil {
		return nil, err
	}
	resp, err := c.rpc.ListExposedPorts(c.callContext(), connect.NewRequest(&agentspb.ListExposedPortsRequest{
		TenantId:  c.tenantID,
		SessionId: sessionID,
	}))
	if err != nil {
		return nil, cliClient.MapError(err)
	}
	ports := make([]map[string]interface{}, 0, len(resp.Msg.GetPorts()))
	for _, port := range resp.Msg.GetPorts() {
		mapped, mapErr := protoMap(port)
		if mapErr != nil {
			return nil, mapErr
		}
		ports = append(ports, mapped)
	}
	return ports, nil
}

func (c *Client) DetectListeningPorts(sessionID string) ([]map[string]interface{}, error) {
	if err := c.connectReady(); err != nil {
		return nil, err
	}
	resp, err := c.rpc.DetectListeningPorts(c.callContext(), connect.NewRequest(&agentspb.DetectListeningPortsRequest{
		TenantId:  c.tenantID,
		SessionId: sessionID,
	}))
	if err != nil {
		return nil, cliClient.MapError(err)
	}
	ports := make([]map[string]interface{}, 0, len(resp.Msg.GetPorts()))
	for _, port := range resp.Msg.GetPorts() {
		mapped, mapErr := protoMap(port)
		if mapErr != nil {
			return nil, mapErr
		}
		ports = append(ports, mapped)
	}
	return ports, nil
}

// --- Phase 0+ scaffolding endpoints ---

func (c *Client) processRequestBody(body map[string]interface{}) map[string]interface{} {
	requestBody := make(map[string]interface{}, len(body)+1)
	for key, value := range body {
		requestBody[key] = value
	}
	if c.tenantID != "" {
		requestBody["tenant_id"] = c.tenantID
	}
	return requestBody
}

func (c *Client) CreateProcessSession(sandboxID string) (string, error) {
	path := "/v1/sandbox/instances/" + url.PathEscape(sandboxID) + "/process/sessions"
	var out map[string]interface{}
	_, err := c.doJSON(http.MethodPost, path, nil, c.processRequestBody(map[string]interface{}{}), &out)
	if err != nil {
		return "", err
	}
	sessionID := stringField(out, "session_id", "sessionId")
	if sessionID == "" {
		return "", fmt.Errorf("create process session response missing session_id")
	}
	return sessionID, nil
}

func (c *Client) ExecProcessSessionCommand(sandboxID, sessionID, command, cwd string, timeoutSeconds int, env map[string]string) (map[string]interface{}, error) {
	body := map[string]interface{}{
		"command":   command,
		"run_async": false,
	}
	if timeoutSeconds > 0 {
		body["timeout_seconds"] = timeoutSeconds
	}
	if len(env) > 0 {
		body["env"] = env
	}
	if cwd != "" {
		body["cwd"] = cwd
	}
	path := "/v1/sandbox/instances/" + url.PathEscape(sandboxID) + "/process/sessions/" + url.PathEscape(sessionID) + "/exec"
	var out map[string]interface{}
	_, err := c.doJSONWith(c.execHTTPClient(timeoutSeconds), http.MethodPost, path, nil, c.processRequestBody(body), &out)
	return out, err
}

// The gateway answers a synchronous exec only when the command ends. It runs a
// command for timeout_seconds (60 s when unset, at most an hour).
const (
	execDefaultSeconds = 60
	execMaxSeconds     = 3600
	execGrace          = time.Minute
)

// execHTTPClient returns the HTTP client for a synchronous exec: the usual one,
// with its timeout raised to outlast the command when --timeout is shorter.
func (c *Client) execHTTPClient(timeoutSeconds int) *http.Client {
	seconds := timeoutSeconds
	if seconds <= 0 {
		seconds = execDefaultSeconds
	}
	if seconds > execMaxSeconds {
		seconds = execMaxSeconds
	}
	need := time.Duration(seconds)*time.Second + execGrace
	if c.httpClient == nil || c.httpClient.Timeout <= 0 || c.httpClient.Timeout >= need {
		return c.httpClient
	}
	longer := *c.httpClient
	longer.Timeout = need
	return &longer
}

func (c *Client) GetProcessCommand(ctx context.Context, sandboxID, sessionID, commandID string) (map[string]interface{}, error) {
	path := "/v1/sandbox/instances/" + url.PathEscape(sandboxID) + "/process/sessions/" + url.PathEscape(sessionID) + "/commands/" + url.PathEscape(commandID)
	var out map[string]interface{}
	_, err := c.doJSONContext(ctx, http.MethodGet, path, nil, nil, &out)
	return out, err
}

func (c *Client) GetProcessCommandLogs(ctx context.Context, sandboxID, sessionID, commandID string) (string, error) {
	path := "/v1/sandbox/instances/" + url.PathEscape(sandboxID) + "/process/sessions/" + url.PathEscape(sessionID) + "/commands/" + url.PathEscape(commandID) + "/logs"
	body, err := c.doJSONContext(ctx, http.MethodGet, path, nil, nil, nil)
	return string(body), err
}

func (c *Client) DeleteProcessSession(ctx context.Context, sandboxID, sessionID string) error {
	path := "/v1/sandbox/instances/" + url.PathEscape(sandboxID) + "/process/sessions/" + url.PathEscape(sessionID)
	_, err := c.doJSONContext(ctx, http.MethodDelete, path, nil, nil, nil)
	return err
}

func (c *Client) StopSandbox(sandboxID string) (map[string]interface{}, error) {
	if err := c.connectReady(); err != nil {
		return nil, err
	}
	resp, err := c.rpc.StopSandbox(c.callContext(), connect.NewRequest(&agentspb.StopSandboxRequest{TenantId: c.tenantID, SandboxId: sandboxID}))
	if err != nil {
		return nil, cliClient.MapError(err)
	}
	return protoMap(resp.Msg)
}

// A name can identify multiple retained workspaces. Never start a billable
// instance based on whichever one happens to be cached on the gateway.
func (c *Client) resolveStartID(ref string) (string, error) {
	if strings.HasPrefix(ref, "sbx_") {
		return ref, nil
	}
	var matches []string
	for offset := 0; ; {
		page, total, err := c.ListSandboxInstances("", 100, offset)
		if err != nil {
			return "", err
		}
		for _, item := range page {
			id := stringField(item, "id")
			if id == ref {
				return id, nil
			}
			if id != "" && stringField(item, "name") == ref {
				matches = append(matches, id)
			}
		}
		offset += len(page)
		if offset >= total || len(page) == 0 {
			break
		}
	}
	switch len(matches) {
	case 0:
		return "", fmt.Errorf("sandbox %q not found. Run evs sandbox list", ref)
	case 1:
		return matches[0], nil
	default:
		return "", fmt.Errorf("multiple sandboxes named %q. Run evs sandbox start with one of these IDs: %s", ref, strings.Join(matches, ", "))
	}
}

func (c *Client) ReviveSandbox(sandboxID string) (map[string]interface{}, error) {
	if err := c.connectReady(); err != nil {
		return nil, err
	}
	resp, err := c.rpc.ReviveSandbox(c.callContext(), connect.NewRequest(&agentspb.ReviveSandboxRequest{TenantId: c.tenantID, SandboxId: sandboxID}))
	if err != nil {
		return nil, cliClient.MapError(err)
	}
	return protoMap(resp.Msg)
}

func (c *Client) TerminateSandbox(sandboxID string) (map[string]interface{}, error) {
	if err := c.connectReady(); err != nil {
		return nil, err
	}
	resp, err := c.rpc.TerminateSandbox(c.callContext(), connect.NewRequest(&agentspb.TerminateSandboxRequest{TenantId: c.tenantID, SandboxId: sandboxID}))
	if err != nil {
		return nil, cliClient.MapError(err)
	}
	return protoMap(resp.Msg)
}

func (c *Client) GetSandboxSSHInfo(sandboxID string) (map[string]interface{}, error) {
	if err := c.connectReady(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(c.callContext(), 10*time.Second)
	defer cancel()
	resp, err := c.rpc.GetSandboxSSHInfo(ctx, connect.NewRequest(&agentspb.GetSandboxSSHInfoRequest{TenantId: c.tenantID, SandboxId: sandboxID}))
	if err != nil {
		return nil, cliClient.MapError(err)
	}
	info := resp.Msg
	out := map[string]interface{}{
		"enabled":          info.GetEnabled(),
		"disabled_reason":  info.GetDisabledReason(),
		"host":             info.GetHost(),
		"port":             float64(info.GetPort()),
		"host_fingerprint": info.GetHostFingerprint(),
		"region":           info.GetRegion(),
		"short_code":       info.GetShortCode(),
	}
	for key, value := range map[string]string{
		"connection_string": info.GetConnectionString(),
		"session_id":        info.GetSessionId(),
		"sandbox_id":        info.GetSandboxId(),
		"name":              info.GetName(),
		"status":            info.GetStatus(),
		"lifecycle_state":   info.GetLifecycleState(),
	} {
		if value != "" {
			out[key] = value
		}
	}
	// The legacy HTTP response included image, while GetSandboxSSHInfo does not.
	// Preserve that JSON field with a best-effort typed lookup.
	if info.GetSandboxId() != "" {
		instanceResp, getErr := c.rpc.GetSandboxInstance(ctx, connect.NewRequest(&agentspb.GetSandboxInstanceRequest{
			TenantId:  c.tenantID,
			SandboxId: info.GetSandboxId(),
		}))
		if getErr == nil && instanceResp.Msg.GetInstance().GetImage() != "" {
			out["image"] = instanceResp.Msg.GetInstance().GetImage()
		}
	}
	return out, nil
}

func (c *Client) ListSSHKeys() ([]map[string]interface{}, error) {
	if err := c.connectReady(); err != nil {
		return nil, err
	}
	resp, err := c.rpc.ListSSHKeys(c.callContext(), connect.NewRequest(&agentspb.ListSSHKeysRequest{TenantId: c.tenantID}))
	if err != nil {
		return nil, cliClient.MapError(err)
	}
	keys := make([]map[string]interface{}, 0, len(resp.Msg.GetKeys()))
	for _, key := range resp.Msg.GetKeys() {
		mapped, mapErr := protoMap(key)
		if mapErr != nil {
			return nil, mapErr
		}
		keys = append(keys, mapped)
	}
	return keys, nil
}

func (c *Client) AddSSHKey(name, publicKey string) (map[string]interface{}, error) {
	if err := c.connectReady(); err != nil {
		return nil, err
	}
	resp, err := c.rpc.AddSSHKey(c.callContext(), connect.NewRequest(&agentspb.AddSSHKeyRequest{
		TenantId:  c.tenantID,
		Name:      name,
		PublicKey: publicKey,
	}))
	if err != nil {
		return nil, cliClient.MapError(err)
	}
	return protoMap(resp.Msg)
}

func (c *Client) DeleteSSHKey(keyID string) (map[string]interface{}, error) {
	if err := c.connectReady(); err != nil {
		return nil, err
	}
	parsedID, err := strconv.ParseInt(keyID, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid SSH key ID %q: %w", keyID, err)
	}
	resp, err := c.rpc.DeleteSSHKey(c.callContext(), connect.NewRequest(&agentspb.DeleteSSHKeyRequest{TenantId: c.tenantID, KeyId: parsedID}))
	if err != nil {
		return nil, cliClient.MapError(err)
	}
	return protoMap(resp.Msg)
}

func isEndpointMissing(err error) bool {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		// A handler's own "not found" (for example an unknown sandbox) comes
		// back as a JSON error. Only a route the gateway does not serve at all
		// means the endpoint is missing.
		if apiErr.hasJSONMessage() {
			return false
		}
		return apiErr.StatusCode == http.StatusNotFound || apiErr.StatusCode == http.StatusMethodNotAllowed || apiErr.StatusCode == http.StatusNotImplemented
	}
	return false
}

func (e *APIError) hasJSONMessage() bool {
	var body struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	return json.Unmarshal([]byte(strings.TrimSpace(e.Body)), &body) == nil && firstNonEmptyString(body.Error, body.Message) != ""
}

func missingEndpointError(cmdName, endpoint string) error {
	return fmt.Errorf("%s is scaffolded, but server endpoint %s is not available yet", cmdName, endpoint)
}

func sandboxStatusToProtoEnum(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "pending":
		return "SANDBOX_STATUS_PENDING"
	case "running":
		return "SANDBOX_STATUS_RUNNING"
	case "stopped":
		return "SANDBOX_STATUS_STOPPED"
	case "failed":
		return "SANDBOX_STATUS_FAILED"
	default:
		return status
	}
}

func stringField(m map[string]interface{}, keys ...string) string {
	for _, key := range keys {
		if v, ok := m[key]; ok {
			switch vv := v.(type) {
			case string:
				return vv
			case fmt.Stringer:
				return vv.String()
			}
		}
	}
	return ""
}

func boolField(m map[string]interface{}, keys ...string) bool {
	for _, key := range keys {
		if v, ok := m[key]; ok {
			switch vv := v.(type) {
			case bool:
				return vv
			case string:
				return strings.EqualFold(vv, "true")
			}
		}
	}
	return false
}

func numberField(m map[string]interface{}, keys ...string) float64 {
	for _, key := range keys {
		if v, ok := m[key]; ok {
			switch vv := v.(type) {
			case float64:
				return vv
			case float32:
				return float64(vv)
			case int:
				return float64(vv)
			case int64:
				return float64(vv)
			case json.Number:
				if f, err := vv.Float64(); err == nil {
					return f
				}
			}
		}
	}
	return 0
}

// sseDecoder parses basic text/event-stream payloads.
type sseDecoder struct {
	r io.Reader
}

func newSSEDecoder(r io.Reader) *sseDecoder {
	return &sseDecoder{r: r}
}

func (d *sseDecoder) Next() (string, string, error) {
	buf := make([]byte, 1)
	var line strings.Builder
	var eventType string
	var dataLines []string

	flushLine := func(l string) {
		if l == "" {
			return
		}
		if strings.HasPrefix(l, "event:") {
			eventType = strings.TrimSpace(strings.TrimPrefix(l, "event:"))
			return
		}
		if strings.HasPrefix(l, "data:") {
			dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(l, "data:")))
		}
	}

	for {
		n, err := d.r.Read(buf)
		if n > 0 {
			b := buf[0]
			if b == '\n' {
				curr := strings.TrimRight(line.String(), "\r")
				line.Reset()
				if curr == "" {
					if len(dataLines) > 0 || eventType != "" {
						if eventType == "" {
							eventType = "message"
						}
						return eventType, strings.Join(dataLines, "\n"), nil
					}
					continue
				}
				flushLine(curr)
				continue
			}
			line.WriteByte(b)
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				curr := strings.TrimRight(line.String(), "\r")
				if curr != "" {
					flushLine(curr)
				}
				if len(dataLines) > 0 || eventType != "" {
					if eventType == "" {
						eventType = "message"
					}
					return eventType, strings.Join(dataLines, "\n"), nil
				}
			}
			return "", "", err
		}
	}
}

// setCredentialHeader sends the resolved credential the way the server reads
// it on the direct sandbox routes. An API key goes in the API-key header. The
// login token from `evs login` is a signed JWT and must go as a Bearer: the
// server treats anything in the API-key header as an API key and rejects it.
func setCredentialHeader(req *http.Request, credential string) {
	if credential == "" {
		return
	}
	if looksLikeLoginToken(credential) {
		req.Header.Set("Authorization", "Bearer "+credential)
		return
	}
	req.Header.Set("x-evs-api-key", credential)
}

// looksLikeLoginToken reports whether credential has the shape of the signed
// login token (three dot-separated base64url segments, JSON header first).
// API keys contain no dots.
func looksLikeLoginToken(credential string) bool {
	return strings.HasPrefix(credential, "eyJ") && strings.Count(credential, ".") == 2
}
