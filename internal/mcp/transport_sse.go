package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
)

// sseTransport implements Transport for legacy MCP SSE transport.
//
// The SSE transport works in two phases:
//  1. A GET request to the server URL opens an SSE stream that delivers
//     the "endpoint" event containing the POST URL for messages.
//  2. JSON-RPC requests are POSTed to the endpoint URL, and responses
//     arrive on the SSE stream keyed by the request ID.
type sseTransport struct {
	baseURL  string
	headers  map[string]string
	client   *http.Client
	nextID   atomic.Int64

	// Set after the SSE connection is established.
	mu          sync.Mutex
	postURL     string
	connected   bool
	sseCancel   context.CancelFunc
	pending     map[interface{}]chan *JsonRpcResponse
}

func newSSETransport(cfg ServerConfig) (*sseTransport, error) {
	if cfg.URL == "" {
		return nil, fmt.Errorf("mcp: url required for sse transport")
	}
	headers := mergeHeaders(cfg.Headers, ResolveAuthHeaders(cfg.AuthConfig))
	return &sseTransport{
		baseURL: cfg.URL,
		headers: headers,
		client:  &http.Client{},
		pending: make(map[interface{}]chan *JsonRpcResponse),
	}, nil
}

// connect opens the SSE stream and waits for the endpoint event.
func (t *sseTransport) connect(ctx context.Context) error {
	t.mu.Lock()
	if t.connected {
		t.mu.Unlock()
		return nil
	}
	t.mu.Unlock()

	sseCtx, cancel := context.WithCancel(context.Background())

	req, err := http.NewRequestWithContext(sseCtx, http.MethodGet, t.baseURL, nil)
	if err != nil {
		cancel()
		return fmt.Errorf("mcp: sse connect request: %w", err)
	}
	req.Header.Set("Accept", "text/event-stream")
	for k, v := range t.headers {
		req.Header.Set(k, v)
	}

	resp, err := t.client.Do(req)
	if err != nil {
		cancel()
		return fmt.Errorf("mcp: sse connect: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		cancel()
		return fmt.Errorf("mcp: sse connect returned %d", resp.StatusCode)
	}

	// Wait for the endpoint event
	endpointCh := make(chan string, 1)
	go t.readSSE(resp.Body, endpointCh)

	select {
	case <-ctx.Done():
		cancel()
		resp.Body.Close()
		return ctx.Err()
	case ep := <-endpointCh:
		if ep == "" {
			cancel()
			resp.Body.Close()
			return fmt.Errorf("mcp: sse stream closed without endpoint event")
		}
		t.mu.Lock()
		t.postURL = resolveEndpoint(t.baseURL, ep)
		t.connected = true
		t.sseCancel = cancel
		t.mu.Unlock()
	}
	return nil
}

func (t *sseTransport) Send(ctx context.Context, req *JsonRpcRequest) (*JsonRpcResponse, error) {
	if err := t.connect(ctx); err != nil {
		return nil, err
	}

	if req.ID == nil {
		req.ID = t.nextID.Add(1)
	}
	req.JSONRPC = jsonRPCVersion

	// Register pending response channel
	ch := make(chan *JsonRpcResponse, 1)
	t.mu.Lock()
	t.pending[req.ID] = ch
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		delete(t.pending, req.ID)
		t.mu.Unlock()
	}()

	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("mcp: marshal request: %w", err)
	}

	t.mu.Lock()
	postURL := t.postURL
	t.mu.Unlock()

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, postURL, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("mcp: create post request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	for k, v := range t.headers {
		httpReq.Header.Set(k, v)
	}

	httpResp, err := t.client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("mcp: post request: %w", err)
	}
	httpResp.Body.Close()

	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		return nil, fmt.Errorf("mcp: post returned %d", httpResp.StatusCode)
	}

	// Wait for response on the SSE stream
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case resp := <-ch:
		if resp == nil {
			return nil, fmt.Errorf("mcp: sse stream closed")
		}
		return resp, nil
	}
}

func (t *sseTransport) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.sseCancel != nil {
		t.sseCancel()
	}
	t.connected = false
	t.client.CloseIdleConnections()
	return nil
}

// readSSE reads the SSE stream, dispatching endpoint and message events.
func (t *sseTransport) readSSE(body io.ReadCloser, endpointCh chan<- string) {
	defer body.Close()
	scanner := bufio.NewScanner(body)
	var event, data string
	endpointSent := false

	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			// Empty line = event boundary
			if event != "" && data != "" {
				switch event {
				case "endpoint":
					if !endpointSent {
						endpointCh <- data
						endpointSent = true
					}
				case "message":
					var resp JsonRpcResponse
					if err := json.Unmarshal([]byte(data), &resp); err == nil {
						t.mu.Lock()
						if ch, ok := t.pending[resp.ID]; ok {
							ch <- &resp
						}
						t.mu.Unlock()
					}
				}
			}
			event = ""
			data = ""
			continue
		}
		if strings.HasPrefix(line, "event:") {
			event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		} else if strings.HasPrefix(line, "data:") {
			data = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		}
	}

	// Stream closed — signal endpoint if not yet received
	if !endpointSent {
		endpointCh <- ""
	}
}

// resolveEndpoint resolves a potentially relative endpoint against the base URL.
func resolveEndpoint(base, endpoint string) string {
	if strings.HasPrefix(endpoint, "http://") || strings.HasPrefix(endpoint, "https://") {
		return endpoint
	}
	// Relative path: join with base URL origin
	idx := strings.Index(base, "://")
	if idx == -1 {
		return endpoint
	}
	rest := base[idx+3:]
	slashIdx := strings.Index(rest, "/")
	if slashIdx == -1 {
		return base + endpoint
	}
	origin := base[:idx+3+slashIdx]
	return origin + endpoint
}
