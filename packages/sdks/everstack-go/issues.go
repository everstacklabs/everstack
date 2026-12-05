package everstack

import (
	"context"
	"fmt"
	"net/url"
)

// IssuesResource provides grouped failure issue operations.
type IssuesResource struct {
	t *Transport
}

// List lists grouped failure issues.
func (r *IssuesResource) List(ctx context.Context, params ...url.Values) (map[string]any, error) {
	var q url.Values
	if len(params) > 0 {
		q = params[0]
	}
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", "/v1/issues", nil, q, &resp)
}

// Get retrieves an issue. Optional params are the GetIssueRequest query
// fields (from, to, interval) for its trend window.
func (r *IssuesResource) Get(ctx context.Context, fingerprint string, params ...url.Values) (map[string]any, error) {
	var q url.Values
	if len(params) > 0 {
		q = params[0]
	}
	var resp map[string]any
	path := fmt.Sprintf("/v1/issues/%s", url.PathEscape(fingerprint))
	return resp, r.t.Request(ctx, "GET", path, nil, q, &resp)
}

// UpdateStatus updates an issue's triage state.
func (r *IssuesResource) UpdateStatus(ctx context.Context, fingerprint string, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	path := fmt.Sprintf("/v1/issues/%s/status", url.PathEscape(fingerprint))
	return resp, r.t.Request(ctx, "POST", path, body, nil, &resp)
}
