package projects

import (
	"context"
	"errors"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
)

var ErrForbidden = errors.New("production changes require an owner or admin with sandbox access")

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
	admin := d.Role == "owner" || d.Role == "admin"
	write := d.Perms.Has("sandboxes.write")
	return Permissions{
		Read:       d.Perms.Has("sandboxes.read"),
		Write:      write,
		Production: admin && write,
		Delete:     admin && d.Perms.Has("sandboxes.delete"),
	}
}

type denyProductionKey struct{}

// DenyProductionWrite preserves existing unplaced app behavior while carrying
// a failed browser origin check through a concurrent placement.
func DenyProductionWrite(ctx context.Context) context.Context {
	return context.WithValue(ctx, denyProductionKey{}, true)
}
