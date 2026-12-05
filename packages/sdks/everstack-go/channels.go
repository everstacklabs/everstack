package everstack

import (
	"context"
	"fmt"
	"net/url"
)

// ChannelsResource provides messaging channel operations.
type ChannelsResource struct {
	t *Transport
}

// Create creates a channel binding.
func (r *ChannelsResource) Create(ctx context.Context, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", "/v1/channels", body, nil, &resp)
}

// Get retrieves a channel binding.
func (r *ChannelsResource) Get(ctx context.Context, id string) (map[string]any, error) {
	var resp map[string]any
	path := fmt.Sprintf("/v1/channels/%s", url.PathEscape(id))
	return resp, r.t.Request(ctx, "GET", path, nil, nil, &resp)
}

// Update updates a channel binding.
func (r *ChannelsResource) Update(ctx context.Context, id string, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	path := fmt.Sprintf("/v1/channels/%s", url.PathEscape(id))
	return resp, r.t.Request(ctx, "PATCH", path, body, nil, &resp)
}

// Delete deletes a channel binding.
func (r *ChannelsResource) Delete(ctx context.Context, id string) error {
	path := fmt.Sprintf("/v1/channels/%s", url.PathEscape(id))
	return r.t.Request(ctx, "DELETE", path, nil, nil, nil)
}

// List lists channel bindings.
func (r *ChannelsResource) List(ctx context.Context, params ...url.Values) (map[string]any, error) {
	var q url.Values
	if len(params) > 0 {
		q = params[0]
	}
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", "/v1/channels", nil, q, &resp)
}

// Test tests channel connectivity.
func (r *ChannelsResource) Test(ctx context.Context, id string, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	path := fmt.Sprintf("/v1/channels/%s/test", url.PathEscape(id))
	return resp, r.t.Request(ctx, "POST", path, body, nil, &resp)
}

// ListStatuses lists channel runtime statuses.
func (r *ChannelsResource) ListStatuses(ctx context.Context) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", "/v1/channels/statuses", nil, nil, &resp)
}

// ListSessions lists sessions created by a channel.
func (r *ChannelsResource) ListSessions(ctx context.Context, channelID string, params ...url.Values) (map[string]any, error) {
	var q url.Values
	if len(params) > 0 {
		q = params[0]
	}
	var resp map[string]any
	path := fmt.Sprintf("/v1/channels/%s/sessions", url.PathEscape(channelID))
	return resp, r.t.Request(ctx, "GET", path, nil, q, &resp)
}

// ListPlatformChannels lists channels from the connected platform.
func (r *ChannelsResource) ListPlatformChannels(ctx context.Context, channelConfigID string) (map[string]any, error) {
	var resp map[string]any
	path := fmt.Sprintf("/v1/channels/%s/platform-channels", url.PathEscape(channelConfigID))
	return resp, r.t.Request(ctx, "GET", path, nil, nil, &resp)
}
