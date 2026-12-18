// Package authority rechecks platform membership at an asynchronous action
// boundary. A verdict is not a credential or a grant to operate on a resource.
package authority

import (
	"context"
	"slices"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/jmoiron/sqlx"
)

// Approval must use the server-resolved instance and its current organization.
// Only the initial approval may omit Membership to discover the ID to persist.
// Subsequent actions must require a saved ID and recheck their own scope.
type Approval struct{ Instance, Organization, User, Membership string }

type Verdict int

const (
	Retry Verdict = iota
	Revoke
	Permit
)

// Need is chosen by the action, never by its request.
type Need struct {
	Roles      []string
	Permission string
}

// Decide returns the current membership evidence, including a changed ID on
// revocation. Only Permit satisfies the requested role and permission.
func Decide(ctx context.Context, db *sqlx.DB, a Approval, n Need) (membership, role string, v Verdict) {
	d := lookup(ctx, db, a)
	return d.MembershipID, d.Role, n.Verdict(a, d)
}

// Never expose a login decision or carry it across action boundaries.
func lookup(ctx context.Context, db *sqlx.DB, a Approval) entryaccess.Decision {
	if db == nil || ctx.Err() != nil || a.Instance == "" || a.Organization == "" || a.User == "" || !entryaccess.HumanPrincipal(a.User) {
		return entryaccess.Decision{}
	}
	d := entryaccess.DecideMembership(ctx, db, a.User, entryaccess.Target{OrganizationID: a.Organization, InstanceID: a.Instance})
	if ctx.Err() != nil {
		return entryaccess.Decision{}
	}
	return d
}

// Verdict applies the same policy in shadow and enforce mode. Shadow's
// request admission flag alone cannot authorize an asynchronous action.
func (n Need) Verdict(a Approval, d entryaccess.Decision) Verdict {
	if !d.Known || d.Unavailable || (d.Mode != entryaccess.Enforce && d.Mode != entryaccess.Shadow) ||
		a.Instance == "" || a.Organization == "" || a.User == "" || !entryaccess.HumanPrincipal(a.User) ||
		d.InstanceID != a.Instance || d.OrgID != a.Organization || d.PlatformUserID != a.User || d.UserID != a.User ||
		len(n.Roles) == 0 || slices.Contains(n.Roles, "") || n.Permission == "" {
		return Retry
	}
	if !slices.Contains(n.Roles, d.Role) || !d.Perms.Has(n.Permission) {
		return Revoke
	}
	if d.MembershipID == "" {
		return Retry
	}
	if a.Membership != "" && d.MembershipID != a.Membership {
		return Revoke
	}
	return Permit
}
