package executors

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

	"github.com/everstacklabs/everstack/internal/lib/outboundguard"
	"github.com/everstacklabs/everstack/internal/workflows/engine"
)

// Keep the underlying error available to errors.Is without including request
// credentials, callback paths or query strings in events and telemetry.
type requestError struct{ cause error }

func (e requestError) Error() string {
	switch {
	case errors.Is(e.cause, outboundguard.ErrBlocked):
		return "HTTP destination blocked by outbound policy"
	case errors.Is(e.cause, context.DeadlineExceeded):
		return "HTTP request failed: " + context.DeadlineExceeded.Error()
	case errors.Is(e.cause, context.Canceled):
		return "HTTP request failed: " + context.Canceled.Error()
	default:
		return "HTTP request failed, check the URL and connection"
	}
}
func (e requestError) Unwrap() error { return e.cause }

type requestPlan struct {
	method             string
	endpoint           *url.URL
	header             http.Header
	restrictRedirects  bool
	credentialRedactor *strings.Replacer
	body               []byte
	retries            int
	timeout            time.Duration
	webhook            bool
	failOnError        bool
}

func encodedFields(value any) (url.Values, error) {
	obj, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("expected an object of request fields")
	}
	result := make(url.Values, len(obj))
	for key, value := range obj {
		if strings.TrimSpace(key) == "" {
			return nil, fmt.Errorf("request fields need a name")
		}
		if list, ok := value.([]any); ok {
			if len(list) > maxItems {
				return nil, fmt.Errorf("too many values for one request field")
			}
			for _, el := range list {
				result.Add(key, engine.Text(el))
			}
		} else {
			result.Set(key, engine.Text(value))
		}
	}
	return result, nil
}

func buildRequest(n *engine.GraphNode, ec *engine.ExecutionContext, webhook bool) (*requestPlan, error) {
	p := &requestPlan{method: strings.ToUpper(n.GetConfigString("method")), header: http.Header{}, webhook: webhook, failOnError: n.GetConfigBool("failOnError")}
	if p.method == "" {
		p.method = http.MethodGet
		if webhook {
			p.method = http.MethodPost
		}
	}
	switch p.method {
	case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS":
	default:
		return nil, fmt.Errorf("unsupported HTTP method")
	}
	if n.GetConfigString("url") == "" {
		return nil, fmt.Errorf("%s node has no URL configured", n.Type)
	}
	endpoint, err := url.Parse(interpolateVariables(n.GetConfigString("url"), ec))
	if err != nil || endpoint.Hostname() == "" || (endpoint.Scheme != "https" && endpoint.Scheme != "http") {
		return nil, fmt.Errorf("enter a valid HTTP or HTTPS URL")
	}
	p.endpoint = endpoint
	if n.Config["query"] != nil {
		q, err := ec.MapValue(n.Config["query"], nil)
		if err != nil {
			return nil, err
		}
		values, err := encodedFields(q)
		if err != nil {
			return nil, err
		}
		if len(values) != 0 {
			params := endpoint.Query()
			for k, values := range values {
				params[k] = values
			}
			endpoint.RawQuery = params.Encode()
		}
	}
	if n.Config["headers"] != nil {
		headers, err := ec.MapValue(n.Config["headers"], nil)
		if err != nil {
			return nil, err
		}
		fields, ok := headers.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("headers must be an object")
		}
		for k, v := range fields {
			if strings.TrimSpace(k) == "" {
				return nil, fmt.Errorf("headers need a name")
			}
			p.header.Set(k, engine.Text(v))
		}
	}
	credential, err := readCredential(n)
	if err != nil {
		return nil, err
	}
	if credential != nil {
		if err := credential.apply(p, ec.Metadata); err != nil {
			return nil, err
		}
	}
	p.restrictRedirects = len(p.header) > 0 || p.endpoint.User != nil
	contentType := "application/json"
	switch n.GetConfigString("bodyMode") {
	case "", "raw":
		field := "body"
		if webhook {
			field = "bodyTemplate"
		}
		p.body = []byte(interpolateVariables(n.GetConfigString(field), ec))
	case "json", "form":
		value, err := ec.MapValue(n.Config["jsonBody"], nil)
		if err != nil {
			return nil, err
		}
		if value == nil {
			value = map[string]any{}
		}
		if n.GetConfigString("bodyMode") == "form" {
			values, err := encodedFields(value)
			if err != nil {
				return nil, err
			}
			p.body = []byte(values.Encode())
			contentType = "application/x-www-form-urlencoded"
		} else {
			p.body, err = json.Marshal(value)
			if err != nil {
				return nil, fmt.Errorf("invalid JSON request body")
			}
		}
	default:
		return nil, fmt.Errorf("unsupported request body mode")
	}
	if len(p.body) > 0 && p.header.Get("Content-Type") == "" {
		p.header.Set("Content-Type", contentType)
	}
	ms := n.GetConfigInt("timeoutMs")
	if ms <= 0 {
		ms = 30000
		if webhook {
			ms = 10000
		}
	}
	if ms > 300000 {
		return nil, fmt.Errorf("HTTP timeout must be at most 300000 ms")
	}
	p.timeout = time.Duration(ms) * time.Millisecond
	p.retries = n.GetConfigInt("retries")
	if webhook && n.Config["retries"] == nil {
		p.retries = 3
	}
	if p.retries < 0 || p.retries > 3 {
		return nil, fmt.Errorf("choose 0 to 3 retries")
	}
	if !webhook && p.retries > 0 && p.method != "GET" && p.method != "HEAD" {
		return nil, fmt.Errorf("automatic HTTP retries require GET or HEAD")
	}
	return p, nil
}

type requestResult struct {
	status int
	body   []byte
}

var errResponseLimit = fmt.Errorf("HTTP response exceeds %d MiB", maxHTTPNodeResponseBytes>>20)

func (p *requestPlan) once(ctx context.Context, remaining int) (requestResult, error) {
	reqCtx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, p.method, p.endpoint.String(), bytes.NewReader(p.body))
	if err != nil {
		return requestResult{}, requestError{err}
	}
	req.Header = p.header.Clone()
	// Both node types, all pages and every retry go through the same guarded transport.
	client := httpNodeClient
	if p.restrictRedirects {
		guarded := *client
		guarded.CheckRedirect = sameOriginRedirect(client.CheckRedirect)
		client = &guarded
	}
	resp, err := client.Do(req)
	if err != nil {
		return requestResult{}, requestError{err}
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(remaining)+1))
	if err != nil {
		return requestResult{}, requestError{err}
	}
	if len(body) > remaining {
		return requestResult{}, errResponseLimit
	}
	// Avoid passing an echoed credential to an agent, downstream step or pin.
	if p.credentialRedactor != nil {
		body = []byte(p.credentialRedactor.Replace(string(body)))
		if len(body) > remaining {
			return requestResult{}, errResponseLimit
		}
	}
	return requestResult{resp.StatusCode, body}, nil
}

func (p *requestPlan) send(ctx context.Context, remaining int) (requestResult, error) {
	for attempt := 0; ; attempt++ {
		if attempt > 0 {
			delay := 250 * time.Millisecond
			if p.webhook {
				delay = time.Second
			}
			select {
			case <-ctx.Done():
				return requestResult{}, ctx.Err()
			case <-time.After(delay << (attempt - 1)):
			}
		}
		resp, err := p.once(ctx, remaining)
		if errors.Is(err, outboundguard.ErrBlocked) || errors.Is(err, errResponseLimit) || ctx.Err() != nil {
			return resp, err
		}
		retry := err != nil || resp.status >= 500 || !p.webhook && (resp.status == 408 || resp.status == 429)
		if !retry || attempt >= p.retries {
			return resp, err
		}
	}
}

func executeRequest(ctx context.Context, n *engine.GraphNode, ec *engine.ExecutionContext, webhook bool) engine.NodeResult {
	p, err := buildRequest(n, ec, webhook)
	if err != nil {
		return engine.NodeResult{Error: err}
	}
	pages, err := newPagination(n, p)
	if err != nil {
		return engine.NodeResult{Error: err}
	}
	// A callback path often contains a token. Never log it or copy it into
	// production history, even when the request fails.
	origin := p.endpoint.Scheme + "://" + p.endpoint.Host
	ec.SetNodeData("url", origin)
	ec.SetNodeData("method", p.method)
	remaining := maxHTTPNodeResponseBytes
	var resp requestResult
	for {
		resp, err = p.send(ctx, remaining)
		if err != nil {
			return engine.NodeResult{Error: err}
		}
		remaining -= len(resp.body)
		ec.SetNodeData("status_code", strconv.Itoa(resp.status))
		if (resp.status >= 400 && (p.failOnError || pages != nil)) || (p.webhook && resp.status >= 500) {
			return fail("%s returned status %d", n.Type, resp.status)
		}
		if pages == nil {
			break
		}
		more, err := pages.collect(resp.body, p.endpoint)
		if err != nil {
			return engine.NodeResult{Error: err}
		}
		if !more {
			break
		}
	}
	key := n.GetConfigString("responseVariable")
	if key == "" {
		key = "response"
	}
	statusKey := key + "_status"
	if webhook {
		key, statusKey = "webhook_response", "webhook_status"
	}
	body := string(resp.body)
	ec.SetVariable(key, body)
	ec.SetVariable(statusKey, strconv.Itoa(resp.status))
	output := map[string]any{"status_code": resp.status, "body": body, "method": p.method, "url": origin}
	if pages != nil {
		output["items"], output["count"] = pages.items, len(pages.items)
		output["pages"], output["limited"] = pages.count, pages.limited
		ec.SetNodeData("pages", strconv.Itoa(pages.count))
		ec.SetNodeData("count", strconv.Itoa(len(pages.items)))
	}
	return engine.NodeResult{NextHandle: "out", Output: output}
}
