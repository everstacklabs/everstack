package everstack

import "context"

// IdentityResource provides authenticated identity operations.
type IdentityResource struct {
	t *Transport
}

// Whoami returns the authenticated user and organization.
func (r *IdentityResource) Whoami(ctx context.Context) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", "/v1/cli/whoami", nil, nil, &resp)
}
