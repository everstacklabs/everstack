// Package gitplan decides whether a tenant's plan allows deploying from
// private GitHub repositories.
//
// It lives outside internal/sandbox on purpose: the entitlement resolver in
// internal/enterprise imports the license monitor in enterprise builds, and
// the license monitor imports internal/sandbox. The sandbox manager receives
// ForTenant through SandboxManager.SetPrivateRepoPolicy instead.
package gitplan

import (
	"context"

	"github.com/everstacklabs/everstack/internal/enterprise"
	"github.com/everstacklabs/everstack/pkg/plans"
)

// Feature is the plan feature that allows authenticated (private) repository fetches.
const Feature = "sandbox_private_repo_deploy"

// Allowed reports whether the plan resolved from ctx includes Feature.
func Allowed(ctx context.Context) bool {
	resolved := enterprise.ResolveEntitlements(ctx, enterprise.LicenseMonitorFromContext(ctx))
	catalog, err := plans.Embedded()
	if err != nil {
		return false
	}
	ent, err := catalog.ResolveEntitlements(resolved.Tier)
	return err == nil && ent.Features[Feature]
}

// ForTenant reports whether tenantID's plan includes Feature. tenantID must be
// the verified sandbox owner; the plan is resolved server side for it.
func ForTenant(ctx context.Context, tenantID string) bool {
	return Allowed(enterprise.WithServerResolvedTenant(ctx, tenantID))
}
