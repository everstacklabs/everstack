package github

import (
	"context"
	"errors"
	"strings"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/pkg/tenant"
)

// ErrTenantNotAuthorized is returned when a request has no verified tenant
// principal, or names a tenant that principal is not authorized for.
var ErrTenantNotAuthorized = errors.New("github: tenant is not authorized for this caller")

// AuthorizedTenantID returns the tenant id GitHub integration rows are keyed
// by for this request, derived from the authenticated principal only.
//
// The caller may still send a tenant_id (the admin UI sends its organization
// id in the body and the x-tenant-id header); it is honored only when it is
// one of the ids the principal already holds:
//
//   - the authenticated tenant id in context (API key org, self-hosted
//     session org, shared-gateway cookie org, or managed instance id), and
//   - on a managed instance, the owning organization id of the tenant config
//     the tenant middleware installed for that same instance. Installations
//     there have always been keyed by organization id, because that is what
//     the admin UI sends.
//
// Anything else is ErrTenantNotAuthorized. With no tenant_id the canonical
// id is the managed organization id when present, else the context tenant.
func AuthorizedTenantID(ctx context.Context, requested string) (string, error) {
	if !contextkeys.HasVerifiedTenantPrincipal(ctx) {
		return "", ErrTenantNotAuthorized
	}
	principal := strings.TrimSpace(contextkeys.GetTenantID(ctx))
	if principal == "" {
		return "", ErrTenantNotAuthorized
	}

	managedOrg := ""
	if tc := tenant.ConfigFromContext(ctx); tc != nil && strings.TrimSpace(tc.InstanceID) == principal {
		managedOrg = strings.TrimSpace(tc.OrganizationID)
	}

	requested = strings.TrimSpace(requested)
	switch {
	case requested == "":
		if managedOrg != "" {
			return managedOrg, nil
		}
		return principal, nil
	case requested == principal:
		return principal, nil
	case managedOrg != "" && requested == managedOrg:
		return managedOrg, nil
	default:
		return "", ErrTenantNotAuthorized
	}
}
