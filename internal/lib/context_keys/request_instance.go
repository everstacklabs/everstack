package contextkeys

import "context"

// RequestInstanceScope is the instance selected by a server-verified request
// hostname. It is routing evidence, not authentication: callers must still
// validate the user, token, and organization membership before installing it
// as the request tenant.
type RequestInstanceScope struct {
	InstanceID       string `db:"instance_id"`
	OrganizationID   string `db:"organization_id"`
	OrganizationSlug string `db:"organization_slug"`
}

type requestInstanceScopeKey struct{}

// WithRequestInstanceScope records a hostname-resolved instance without
// granting tenant access by itself.
func WithRequestInstanceScope(ctx context.Context, scope RequestInstanceScope) context.Context {
	return context.WithValue(ctx, requestInstanceScopeKey{}, scope)
}

// RequestInstanceScopeFromContext returns the verified hostname scope, when
// both the instance and its owning organization were resolved.
func RequestInstanceScopeFromContext(ctx context.Context) (RequestInstanceScope, bool) {
	scope, ok := ctx.Value(requestInstanceScopeKey{}).(RequestInstanceScope)
	if !ok || scope.InstanceID == "" || scope.OrganizationID == "" {
		return RequestInstanceScope{}, false
	}
	return scope, true
}

type tenantAuthRejectedKey struct{}

// WithTenantAuthRejected records that host-based tenant resolution already
// refused this request on a managed gateway: the Host resolved to no tenant,
// or it resolved to a tenant the presented session's user is not a member
// of. Later cookie/session re-authentication paths must not turn such a
// request into "authenticated as the user's own first tenant" (EVS-309).
func WithTenantAuthRejected(ctx context.Context) context.Context {
	return context.WithValue(ctx, tenantAuthRejectedKey{}, true)
}

// IsTenantAuthRejected reports whether WithTenantAuthRejected was applied.
func IsTenantAuthRejected(ctx context.Context) bool {
	v, _ := ctx.Value(tenantAuthRejectedKey{}).(bool)
	return v
}

type sessionUnavailableKey struct{}

// WithSessionUnavailable records that a session cookie on this request could
// not be verified because the session store was unreachable. It always
// accompanies a deny (WithTenantAuthRejected); the flag only lets the layer
// that finally refuses the request answer 503 instead of 401, so an outage
// does not read as a sign-out.
func WithSessionUnavailable(ctx context.Context) context.Context {
	return context.WithValue(ctx, sessionUnavailableKey{}, true)
}

// IsSessionUnavailable reports whether WithSessionUnavailable was applied.
func IsSessionUnavailable(ctx context.Context) bool {
	v, _ := ctx.Value(sessionUnavailableKey{}).(bool)
	return v
}
