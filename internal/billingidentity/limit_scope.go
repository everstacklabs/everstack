package billingidentity

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jmoiron/sqlx"
)

// ErrNoOrganization means no live organization claims the tenant id.
var ErrNoOrganization = errors.New("tenant maps to no organization")

// ErrContestedTenant means more than one organization claims the tenant id,
// so its rows cannot be attributed to either one.
var ErrContestedTenant = errors.New("tenant is claimed by more than one organization")

// LimitScope is the unit a plan cap is counted over: one organization and
// every tenant id whose rows belong to it.
type LimitScope struct {
	Organization
	Aliases []string
	// Exempt marks an internal organization: plan caps do not apply. It is
	// read from organizations.plan_limit_exempt, which only migrations and
	// ops tooling write; no customer API can reach it.
	Exempt bool
}

// ResolveLimitScope maps a tenant id (organization, managed instance or
// tenant-config instance) to the organization a plan cap is counted over.
//
// It refuses rather than guesses: a tenant id no live organization claims
// returns ErrNoOrganization, and one that two organizations claim (now or
// through a deleted instance) returns ErrContestedTenant. Callers treat both
// as "no organization scope", never as some other organization's scope.
func ResolveLimitScope(ctx context.Context, db *sqlx.DB, tenantID string) (LimitScope, error) {
	tenantID = strings.ToLower(strings.TrimSpace(tenantID))
	if db == nil || tenantID == "" {
		return LimitScope{}, fmt.Errorf("managed organization database and tenant ID are required")
	}

	var owners []struct {
		Organization
		Exempt bool `db:"plan_limit_exempt"`
	}
	if err := db.SelectContext(ctx, &owners, activeOwnersQuery, tenantID); err != nil {
		return LimitScope{}, fmt.Errorf("resolve tenant owner: %w", err)
	}
	switch len(owners) {
	case 0:
		return LimitScope{}, ErrNoOrganization
	case 1:
	default:
		return LimitScope{}, ErrContestedTenant
	}

	var aliases []string
	if err := db.SelectContext(ctx, &aliases, uncontestedAliasesQuery, owners[0].Organization.ID); err != nil {
		return LimitScope{}, fmt.Errorf("list organization aliases: %w", err)
	}
	found := false
	for i, alias := range aliases {
		aliases[i] = strings.ToLower(strings.TrimSpace(alias))
		if aliases[i] == tenantID {
			found = true
		}
	}
	if !found {
		// The tenant is live for this organization but another one also
		// claims it (through a deleted instance), so its rows are not this
		// organization's alone.
		return LimitScope{}, ErrContestedTenant
	}
}
