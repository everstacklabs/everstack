package projects

import (
	"context"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/hosting/pushauth"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/sandbox"
)

var ErrForbidden = sandbox.ErrProductionForbidden
var errAccessUnavailable = sandbox.ErrProductionUnavailable

type Permissions struct {
	Read       bool
	Write      bool
	Production bool
	Delete     bool
}

// CLI logins carry the same instance decision as dashboard sessions. Ignore
// the local role, and never let a key borrow a human's attached decision.
func Access(ctx context.Context, tenant string) Permissions {
	if !contextkeys.IsDashboardUser(ctx) {
		return Permissions{}
	}
	d, ok := entryaccess.RequestDecision(ctx)
	if !ok {
		return Permissions{}
	}
	d, ok = d.AwaitVerified(ctx, tenant)
	if !ok {
		return Permissions{}
	}
	// Agent tools cannot inherit a human initiator's production rights.
	admin := (d.Role == "owner" || d.Role == "admin") && !sandbox.IsAgentSandbox(ctx) && contextkeys.AgentHop(ctx) == 0
	write := d.Perms.Has("sandboxes.write")
	return Permissions{
		Read:       d.Perms.Has("sandboxes.read"),
		Write:      write,
		Production: admin && write,
		Delete:     admin && d.Perms.Has("sandboxes.delete"),
	}
}

type denyProductionKey struct{}

// PushAccess grants only the Production publish check. It never confers
// dashboard, resource management or deletion permissions.
func PushAccess(proof *pushauth.PushAuthority, tenant, id, incarnation string) Permissions {
	return Permissions{Production: proof.Machine(tenant, id, incarnation)}
}

// DenyProductionWrite preserves existing unplaced app behavior while carrying
// a failed browser origin check through a concurrent placement.
func DenyProductionWrite(ctx context.Context) context.Context {
	return context.WithValue(ctx, denyProductionKey{}, true)
}

// WithLoginDecision binds credentials verified inside a handler, such as a
// signed SSH request, to the user whose decision the handler just obtained.
// Never borrow a decision attached to an outer request.
func WithLoginDecision(ctx context.Context, d entryaccess.Decision) context.Context {
	if d.InstanceID == "" || d.UserID == "" || !entryaccess.HumanPrincipal(d.UserID) {
		return DenyProductionWrite(ctx)
	}
	ctx = contextkeys.WithTenantAuthenticated(contextkeys.WithUserID(contextkeys.WithTenantID(ctx, d.InstanceID), d.UserID))
	return entryaccess.WithDecision(ctx, d)
}
