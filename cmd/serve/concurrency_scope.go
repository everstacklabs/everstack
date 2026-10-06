package serve

import (
	"context"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/enterprise"
	"github.com/everstacklabs/everstack/internal/sandbox"
)

// managedSandboxConcurrencyScope widens a concurrency cap from one tenant id
// to its organization on a managed gateway. It reuses the entitlement
// resolver's cached organization lookup (same aliases, same refusal of
// contested or unknown ids) and reports ok=false when no organization scope
// applies, which keeps the per-tenant count.
func managedSandboxConcurrencyScope(ctx context.Context, tenantID string) (sandbox.TenantScope, bool) {
	lookupCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	scope := enterprise.ResolveCountScope(lookupCtx, tenantID)
	if !strings.HasPrefix(scope.Key, "org:") {
		return sandbox.TenantScope{}, false
	}
	return sandbox.TenantScope{Key: scope.Key, Aliases: scope.Aliases}, true
}
