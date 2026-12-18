package buckets

import (
	"context"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/storage"
	"github.com/everstacklabs/everstack/pkg/tenant"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

type operation uint8

const (
	read operation = iota
	create
	upload
	deleteFile
	deleteBucket
)

func validID(id string) bool {
	return id != "" && len(id) <= 255 && strings.TrimSpace(id) == id && utf8.ValidString(id) &&
		strings.IndexFunc(id, unicode.IsControl) < 0
}

func canonicalID(id string) bool {
	u, err := uuid.Parse(id)
	return err == nil && u != uuid.Nil && u.String() == id
}

func permitted(d entryaccess.Decision, op operation) bool {
	if op == read {
		return d.Perms.Has("sandboxes.read") && d.Perms.Has("storage.read")
	}
	if (d.Role != "owner" && d.Role != "admin") || !d.Perms.Has("sandboxes.write") {
		return false
	}
	switch op {
	case create, upload:
		return d.Perms.Has("storage.write")
	case deleteFile:
		return d.Perms.Has("storage.delete")
	case deleteBucket:
		return d.Perms.Has("storage.delete") && d.Perms.Has("sandboxes.delete")
	}
	return false
}

func (s *Store) check(ctx context.Context, scope Scope, op operation) (entryaccess.Decision, error) {
	if s == nil || s.access == nil || s.membership == nil || ctx.Err() != nil {
		return entryaccess.Decision{}, ErrUnavailable
	}
	if !validID(scope.Tenant) || contextkeys.GetTenantID(ctx) != scope.Tenant ||
		!canonicalID(scope.Project) || !canonicalID(scope.Environment) ||
		(op != create && !canonicalID(scope.Bucket)) {
		return entryaccess.Decision{}, ErrNotFound
	}
	if !contextkeys.IsDashboardUser(ctx) || contextkeys.AgentHop(ctx) != 0 || sandbox.IsAgentSandbox(ctx) ||
		!validID(scope.Actor) || !entryaccess.HumanPrincipal(scope.Actor) || !validID(scope.Membership) {
		return entryaccess.Decision{}, ErrForbidden
	}
	a := s.access(ctx, scope.Tenant)
	if a.Unavailable {
		return entryaccess.Decision{}, ErrUnavailable
	}
	if !a.Enabled {
		return entryaccess.Decision{}, ErrNotFound
	}
	d, ok := entryaccess.RequestDecision(ctx)
	if !ok || !entryaccess.HumanPrincipal(d.UserID) {
		return entryaccess.Decision{}, ErrForbidden
	}
	d, err := d.RequireVerified(ctx, scope.Tenant)
	if errors.Is(err, entryaccess.ErrPolicyUnavailable) {
		return entryaccess.Decision{}, ErrUnavailable
	}
	if err != nil || d.PlatformUserID != scope.Actor || d.OrgID == "" ||
		(d.MembershipID != "" && d.MembershipID != scope.Membership) || !permitted(d, op) ||
		(op == read && !a.Read) || (op != read && !a.Production) || (op == deleteBucket && !a.Delete) ||
		retention.Enabled(ctx) {
		return entryaccess.Decision{}, ErrForbidden
	}
	return d, nil
}

func (s *Store) freshMembership(ctx context.Context, d entryaccess.Decision) (entryaccess.Decision, error) {
	fresh := s.membership(ctx, s.accounts, d.PlatformUserID, entryaccess.Target{
		InstanceID: d.InstanceID, OrganizationID: d.OrgID,
	})
	if ctx.Err() != nil || fresh.Unavailable || !fresh.Known ||
		(fresh.Mode != entryaccess.Enforce && fresh.Mode != entryaccess.Shadow) {
		return entryaccess.Decision{}, ErrUnavailable
	}
	if !fresh.VerifiedFor(d.InstanceID) || fresh.OrgID != d.OrgID || fresh.PlatformUserID != d.PlatformUserID ||
		fresh.UserID != d.PlatformUserID || !validID(fresh.MembershipID) ||
		d.MembershipID != "" && d.MembershipID != fresh.MembershipID ||
		d.WorkspaceID != "" && d.WorkspaceID != fresh.WorkspaceID {
		return entryaccess.Decision{}, ErrForbidden
	}
	return fresh, nil
}

func (s *Store) checkMembership(ctx context.Context, scope Scope, op operation) (entryaccess.Decision, error) {
	d, err := s.check(ctx, scope, op)
	if err != nil {
		return entryaccess.Decision{}, err
	}
	fresh, err := s.freshMembership(ctx, d)
	if err != nil {
		return entryaccess.Decision{}, err
	}
	if fresh.MembershipID != scope.Membership || !permitted(fresh, op) {
		return entryaccess.Decision{}, ErrForbidden
	}
	return d, nil
}

// authorize runs after waits, including after blob I/O. A replacement
// membership cannot finish an earlier approval even for the same user.
func (s *Store) authorize(ctx context.Context, tx *sqlx.Tx, scope Scope, op operation) (int64, error) {
	d, err := s.checkMembership(ctx, scope, op)
	if err != nil {
		return 0, err
	}
	plan, err := planBytes(ctx, scope.Tenant, d.OrgID)
	if err != nil {
		return 0, err
	}
	check := existingBucket
	if op == create && scope.Bucket == "" {
		check = enrollBucket
	}
	if s.admission == nil || s.admission(ctx, tx, scope.Tenant, d.OrgID, check) != nil {
		return 0, ErrUnavailable
	}
	return plan, nil
}

// The managed entitlement projection omits STORAGE_BYTES, including when
// plan data is missing. Resolve the explicit catalog entry and never infer
// unlimited from an absent limit, an unknown tier or a fallback identity.
func planBytes(ctx context.Context, instance, org string) (int64, error) {
	tc := tenant.ConfigFromContext(ctx)
	if tc == nil || tc.InstanceID != instance || tc.OrganizationID != org || tc.Status != "active" ||
		tc.PausedAt != nil || tc.PlanTier == nil || *tc.PlanTier == "" {
		return 0, ErrUnavailable
	}
	// One limit for the shared counter: the same helper ordinary Storage
	// uses for instances registered with storage.RegisterManagedQuota.
	limit, err := storage.PlanStorageBytes(*tc.PlanTier)
	if err != nil {
		return 0, ErrUnavailable
	}
	return limit, nil
}
