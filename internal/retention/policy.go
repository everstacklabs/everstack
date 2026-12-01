// Package retention enforces owner-managed organization and instance policies.
package retention

import (
	"context"
	"errors"
	"sync/atomic"
)

type policyKey struct{}
type resolverHolder struct {
	resolve      func(context.Context) (bool, error)
	unscopedLogs func(context.Context) (bool, error)
}

var resolver atomic.Pointer[resolverHolder]

// SetResolver installs the shared policy reader, never a tenant's policy value.
// Set it during startup before serving requests. Passing nil clears it in tests.
func SetResolver(resolve func(context.Context) (bool, error), unscopedLogs ...func(context.Context) (bool, error)) {
	if resolve == nil {
		resolver.Store(nil)
		return
	}
	holder := &resolverHolder{resolve: resolve}
	if len(unscopedLogs) > 0 {
		holder.unscopedLogs = unscopedLogs[0]
	}
	resolver.Store(holder)
}

// WithPolicy carries an immutable decision through a request and its async work.
// Only trusted server-side policy resolution may supply this value.
func WithPolicy(ctx context.Context, enabled bool) context.Context {
	return context.WithValue(ctx, policyKey{}, enabled)
}

// WithoutPolicy is used when trusted internal code switches tenant identity.
// The next boundary must resolve the new tenant instead of inheriting a boolean.
func WithoutPolicy(ctx context.Context) context.Context {
	return context.WithValue(ctx, policyKey{}, struct{}{})
}

// ProtectLogs uses a request decision when present. A log without request
// identity cannot be safely attributed: redact it if any policy is enabled.
// This preserves default diagnostics when no owner has opted in.
func ProtectLogs(ctx context.Context) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	if enabled, ok := ctx.Value(policyKey{}).(bool); ok {
		return enabled
	}
	if r := resolver.Load(); r != nil && r.unscopedLogs != nil {
		enabled, err := r.unscopedLogs(ctx)
		return err != nil || enabled
	}
	return Enabled(ctx)
}

func Enabled(ctx context.Context) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	if enabled, ok := ctx.Value(policyKey{}).(bool); ok {
		return enabled
	}
	if r := resolver.Load(); r != nil {
		enabled, err := r.resolve(ctx)
		// Unresolved identity or unavailable policy storage must never authorize
		// persistence. The reader intentionally has no stale, fail-open cache.
		return err != nil || enabled
	}
	return false
}

var ErrContentPersistence = errors.New("customer content persistence is disabled by the organization or instance data retention policy")

// NumericMetadata is an explicit allowlist, not a search for known sensitive
// keys. New telemetry fields are excluded until reviewed.
func NumericMetadata(key string) bool {
	switch key {
	case "gen_ai.usage.input_tokens", "gen_ai.usage.output_tokens", "gen_ai.usage.total_tokens",
		"llm.usage.prompt_tokens", "llm.usage.completion_tokens", "llm.usage.total_tokens",
		"llm.cost.total", "llm.cost.input", "llm.cost.output",
		"http.status_code", "http.response.status_code", "rpc.grpc.status_code",
		"duration_ms", "latency_ms", "status_code", "input_tokens", "output_tokens", "total_tokens",
		"cost_usd", "cache_hit", "success":
		return true
	}
	return false
}

// IdentityMetadata contains server-assigned identifiers, never caller-provided
// labels, model names, URLs, headers, baggage, messages or arbitrary metadata.
func IdentityMetadata(key string) bool {
	switch key {
	case "tenant.id", "tenant_id", "gateway.org.id", "service.name", "service.version":
		return true
	}
	return false
}
