package everstack

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Transport handles HTTP communication with the Everstack API.
type Transport struct {
	baseURL    string
	apiKey     string
	provider   string
	orgID      string
	userID     string
	headers    map[string]string
	httpClient *http.Client
	timeout    time.Duration
}

func newTransport(cfg *config) *Transport {
	client := cfg.httpClient
	if client == nil {
		client = &http.Client{}
	}
	return &Transport{
		baseURL:    strings.TrimRight(cfg.baseURL, "/"),
		apiKey:     cfg.apiKey,
		provider:   cfg.provider,
		orgID:      cfg.orgID,
		userID:     cfg.userID,
		headers:    cfg.headers,
		httpClient: client,
		timeout:    cfg.timeout,
	}
}

func (t *Transport) setHeaders(req *http.Request) {
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if t.apiKey != "" {
		req.Header.Set("x-evs-api-key", t.apiKey)
	}
	if t.provider != "" {
		req.Header.Set("x-evs-provider", t.provider)
	}
	if t.orgID != "" {
		req.Header.Set("x-evs-org-id", t.orgID)
	}
	if t.userID != "" {
		req.Header.Set("x-evs-user-id", t.userID)
	}
	for k, v := range t.headers {
		req.Header.Set(k, v)
	}
}

// Request sends an HTTP request and decodes the JSON response into result.
func (t *Transport) Request(ctx context.Context, method, path string, body any, params url.Values, result any) error {
	return t.request(ctx, method, path, body, params, result, decodeResponse)
}

func (t *Transport) checkBaseURL() error {
	if t.baseURL == "" {
		return fmt.Errorf("%w", ErrNoBaseURL)
	}
	return nil
}

// minRequestTimeoutKey carries a per-call floor for the client timeout.
type minRequestTimeoutKey struct{}

// withMinRequestTimeout makes one call wait at least d, even when the client's
// timeout is shorter. It never shortens the timeout, and a client whose timeout
// is disabled (0) stays disabled.
func withMinRequestTimeout(ctx context.Context, d time.Duration) context.Context {
	return context.WithValue(ctx, minRequestTimeoutKey{}, d)
}

func (t *Transport) requestContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if t.timeout > 0 {
		timeout := t.timeout
		if floor, ok := ctx.Value(minRequestTimeoutKey{}).(time.Duration); ok && floor > timeout {
			timeout = floor
		}
		deadline := time.Now().Add(timeout)
		if existing, ok := ctx.Deadline(); !ok || deadline.Before(existing) {
			return context.WithDeadline(ctx, deadline)
		}
	}
	return ctx, func() {}
}

func (t *Transport) request(ctx context.Context, method, path string, body any, params url.Values, result any, decode func([]byte, int, any) error) error {
	if err := t.checkBaseURL(); err != nil {
		return err
	}
	ctx, cancel := t.requestContext(ctx)
	defer cancel()
	body = stripTenantBody(body)
	params = stripTenantParams(params)
	u := t.baseURL + path
	if len(params) > 0 {
		u += "?" + params.Encode()
	}

	var bodyReader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("everstack: marshal request: %w", err)
		}
		bodyReader = bytes.NewReader(data)
	}

	req, err := http.NewRequestWithContext(ctx, method, u, bodyReader)
	if err != nil {
		return fmt.Errorf("everstack: create request: %w", err)
	}
	t.setHeaders(req)

	resp, err := t.httpClient.Do(req)
	if err != nil {
		return &ConnectionError{Err: err}
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	// A deadline or cancellation can end the body with a clean EOF rather
	// than a read error; report it instead of decoding a truncated body.
	if ctxErr := ctx.Err(); ctxErr != nil {
		return &ConnectionError{Err: ctxErr}
	}
	if err != nil {
		return fmt.Errorf("everstack: read response: %w", err)
	}

	if resp.StatusCode >= 400 {
		return parseAPIError(resp.StatusCode, respBody)
	}

	return decode(respBody, resp.StatusCode, result)
}

func (t *Transport) requestBytes(
	ctx context.Context,
	method string,
	path string,
	body []byte,
	params url.Values,
	contentType string,
) ([]byte, int, error) {
	if err := t.checkBaseURL(); err != nil {
		return nil, 0, err
	}
	ctx, cancel := t.requestContext(ctx)
	defer cancel()
	params = stripTenantParams(params)
	u := t.baseURL + path
	if len(params) > 0 {
		u += "?" + params.Encode()
	}

	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, bodyReader)
	if err != nil {
		return nil, 0, fmt.Errorf("everstack: create request: %w", err)
	}
	t.setHeaders(req)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}

	resp, err := t.httpClient.Do(req)
	if err != nil {
		return nil, 0, &ConnectionError{Err: err}
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, resp.StatusCode, &ConnectionError{Err: ctxErr}
	}
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("everstack: read response: %w", err)
	}
	if resp.StatusCode >= 400 {
		return nil, resp.StatusCode, parseAPIError(resp.StatusCode, respBody)
	}
	return respBody, resp.StatusCode, nil
}

func stripTenantBody(body any) any {
	values, ok := body.(map[string]any)
	if !ok {
		return body
	}
	if values == nil {
		// A nil map would marshal to JSON null, which the gateway rejects;
		// send no body instead.
		return nil
	}
	clean := make(map[string]any, len(values))
	for key, value := range values {
		if key != "tenant_id" && key != "tenantId" {
			clean[key] = value
		}
	}
	return clean
}

func stripTenantParams(params url.Values) url.Values {
	if params == nil {
		return nil
	}
	clean := make(url.Values, len(params))
	for key, values := range params {
		if key != "tenant_id" && key != "tenantId" {
			clean[key] = append([]string(nil), values...)
		}
	}
	return clean
}

// StreamRaw sends an HTTP request and returns the raw response body for SSE streaming.
// The caller is responsible for closing the returned io.ReadCloser.
func (t *Transport) StreamRaw(ctx context.Context, method, path string, body any) (io.ReadCloser, error) {
	if err := t.checkBaseURL(); err != nil {
		return nil, err
	}
	u := t.baseURL + path
	body = stripTenantBody(body)

	var bodyReader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("everstack: marshal request: %w", err)
		}
		bodyReader = bytes.NewReader(data)
	}

	req, err := http.NewRequestWithContext(ctx, method, u, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("everstack: create request: %w", err)
	}
	t.setHeaders(req)
	req.Header.Set("Accept", "text/event-stream")

	// Cancel only while waiting for headers. A context deadline here would
	// also terminate reads from the streaming body after headers arrive.
	cancel := func() {}
	var timer *time.Timer
	if t.timeout > 0 {
		var streamCtx context.Context
		streamCtx, cancel = context.WithCancel(ctx)
		req = req.WithContext(streamCtx)
		timer = time.AfterFunc(t.timeout, cancel)
	}
	resp, err := t.httpClient.Do(req)
	timedOut := func() bool { return streamTimedOut(timer, ctx) }
	if err != nil {
		cancel()
		if timedOut() {
			return nil, &ConnectionError{Err: context.DeadlineExceeded}
		}
		return nil, &ConnectionError{Err: err}
	}

	if resp.StatusCode >= 400 {
		// Keep the timer running while the error body is read, so a stalled
		// error body is bounded by the timeout too.
		defer cancel()
		defer resp.Body.Close()
		respBody, _ := io.ReadAll(resp.Body)
		if timer != nil && !timer.Stop() {
			return nil, &ConnectionError{Err: context.DeadlineExceeded}
		}
		return nil, parseAPIError(resp.StatusCode, respBody)
	}

	// Success: the timeout covered the headers only; the body may stream on.
	if timer != nil && !timer.Stop() {
		cancel()
		resp.Body.Close()
		return nil, &ConnectionError{Err: context.DeadlineExceeded}
	}
	return &streamBody{ReadCloser: resp.Body, cancel: cancel}, nil
}

// streamTimedOut reports whether the SDK header timer fired (as opposed to
// the caller cancelling its own context).
func streamTimedOut(timer *time.Timer, parent context.Context) bool {
	return timer != nil && !timer.Stop() && parent.Err() == nil
}

type streamBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *streamBody) Close() error {
	defer b.cancel()
	return b.ReadCloser.Close()
}
