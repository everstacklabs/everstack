package v1

import (
	"context"
	"crypto/sha256"
	"errors"

	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/auth/sessionlive"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/retention"
)

// errScopeUnavailable is a transient failure of a reader check. It is never
// a grant and never a 404.
var errScopeUnavailable = errors.New("scoped read unavailable")

// errScopeRetention is the owner's zero-retention policy. Every route that
// returns machine output or machine metrics refuses with it (plan 5.5, R4),
// before any scope lookup, so the refusal cannot confirm a scope exists.
var errScopeRetention = errors.New("scoped read refused by retention policy")

// scopeRetentionRefused resolves the effective instance policy at this
// boundary, as the build-settings branch's servicelogs retention does: a
// request's cached policy is never a grant to read content. Both the
// request's own answer and a fresh one must allow it; an unresolved policy
// refuses.
func scopeRetentionRefused(ctx context.Context, tenant string) bool {
	return retention.Enabled(ctx) || retention.Enabled(contextkeys.WithTenantID(retention.WithoutPolicy(ctx), tenant))
}

// currentScopeReader is the build-settings branch's currentLogReader
// (hosting_log_access.go at fffa3e759), ported under its own name: the
// original credential is still live (session row, or device credentials not
// revoked), and org membership is decided again now and must match the
// original principal (platform user, org, membership id). The fresh
// decision must still hold every permission in perms.
func (s *Server) currentScopeReader(ctx context.Context, tenant string, perms ...string) (entryaccess.Decision, error) {
	var empty entryaccess.Decision
	if !hostingScopeReader(ctx, tenant) || s.sandboxApps == nil || s.sandboxApps.Projects == nil {
		return empty, projects.ErrForbidden
	}
	original, _ := entryaccess.RequestDecision(ctx)
	original, ok := original.AwaitVerified(ctx, tenant)
	if !ok || original.PlatformUserID == "" || !entryaccess.HumanPrincipal(original.PlatformUserID) || original.OrgID == "" {
		return empty, projects.ErrForbidden
	}
	p := s.sandboxApps.Projects
	if p.Accounts == nil || p.DB == nil {
		return empty, errScopeUnavailable
	}
	target := entryaccess.Target{InstanceID: tenant, OrganizationID: original.OrgID}
	if cli, ok := deviceauth.VerifiedLogin(ctx, tenant); cli != (deviceauth.Login{}) {
		// Do not fall through to a cookie on an expired device login.
		if !ok || cli.UserID != original.UserID || cli.OrganizationID != original.OrgID {
			return empty, projects.ErrForbidden
		}
		revoked, err := deviceauth.CredentialsRevoked(ctx, p.Accounts, cli.UserID, cli.IssuedAt)
		if err != nil {
			return empty, errScopeUnavailable
		}
		if revoked {
			return empty, projects.ErrForbidden
		}
	} else {
		db := p.DB
		cloud := contextkeys.CloudUserIDFromContext(ctx) == original.UserID
		if cloud {
			db = p.Accounts
		}
		if err := sessionlive.Recheck(ctx, db, original.UserID); err != nil {
			if sessionlive.IsRejected(err) {
				return empty, projects.ErrForbidden
			}
			return empty, errScopeUnavailable
		}
		if !cloud && p.Accounts != db {
			local := entryaccess.DecideLocalUser(entryaccess.ForRecheck(ctx), p.Accounts, db, original.UserID, target, "http_cookie")
			verified, ok := local.AwaitVerified(ctx, tenant)
			if !ok || verified.PlatformUserID != original.PlatformUserID || verified.OrgID != original.OrgID {
				return empty, projects.ErrForbidden
			}
		}
	}
	current := entryaccess.DecideMembership(ctx, p.Accounts, original.PlatformUserID, target)
	if current.Unavailable || !current.Known {
		return empty, errScopeUnavailable
	}
	if !current.VerifiedFor(tenant) || current.OrgID != original.OrgID || current.PlatformUserID != original.PlatformUserID ||
		current.UserID != original.PlatformUserID || current.MembershipID == "" ||
		original.MembershipID != "" && original.MembershipID != current.MembershipID || !current.Perms.Has("sandboxes.read") {
		return empty, projects.ErrForbidden
	}
	for _, perm := range perms {
		if !current.Perms.Has(perm) || !original.Perms.Has(perm) {
			return empty, projects.ErrForbidden
		}
	}
	current.UserID = original.UserID
	return current, nil
}

// scopeView is the caller's verified view for one machine-output or
// machine-metrics read: the fresh decision's context and the private right.
type scopeView struct {
	ctx     context.Context
	private bool
	member  string
	user    string
}

// machineScopeView runs, in order: the zero-retention refusal, the current
// reader re-check, and the private right on both the original and fresh
// decisions. The private right is the branch's: Write and AllowVariables
// (canManageAppVariables, the same function master's CanAccessMachine uses
// through SetReleaseAccess). Owner decision 2 (pending, recommended
// default): a member with read access reads Production output; private
// machines stay hidden from them.
func (s *Server) machineScopeView(ctx context.Context, tenant string, perms ...string) (scopeView, error) {
	if scopeRetentionRefused(ctx, tenant) {
		return scopeView{}, errScopeRetention
	}
	current, err := s.currentScopeReader(ctx, tenant, perms...)
	if err != nil {
		return scopeView{}, err
	}
	fresh := entryaccess.WithDecision(ctx, current)
	allow := s.sandboxApps.AllowVariables
	private := allow != nil && projects.Access(ctx, tenant).Write && projects.Access(fresh, tenant).Write &&
		allow(ctx, tenant) && allow(fresh, tenant)
	return scopeView{ctx: fresh, private: private, member: current.MembershipID, user: current.PlatformUserID}, nil
}

// withMembership binds a visible set's fence to the membership it was
// computed for: a new membership, even for the same person, needs a fresh
// page or stream.
func withMembership(fence [32]byte, membership string, days int) [32]byte {
	return sha256.Sum256(append(append(fence[:], membership...), byte(days), byte(days>>8)))
}
