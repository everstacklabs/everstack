package sandbox

import (
	"context"
	"errors"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// ErrSessionOwnedElsewhere is returned when a session id leads to a sandbox
// that belongs to a different tenant than the caller's. The message does not
// say whose sandbox it is.
var ErrSessionOwnedElsewhere = errors.New("session_id is not available")

// SessionUsableByTenant reports whether tenantID may run work in the sandbox
// for sessionID. Cron jobs and webhooks address their sandbox by session id,
// so this is checked when a job is created and again every time one runs.
//
// It refuses when the session belongs to another tenant, in memory or in
// the database. An unknown session is allowed, since an auto-recreate job
// creates its sandbox on first run. A live instance with no tenant yet
// (rehydrated before its tenant was backfilled) proves nothing either way,
// so the database must show the caller owns it. A failed lookup refuses.
func (m *SandboxManager) SessionUsableByTenant(ctx context.Context, sessionID, tenantID string) error {
	if sessionID == "" {
		return nil
	}
	if tenantID == "" {
		return ErrSessionOwnedElsewhere
	}
	mustOwn := false
	m.mu.RLock()
	inst, ok := m.instances[sessionID]
	var instTenant string
	var instID string
	if ok && inst != nil {
		instTenant = inst.Config.TenantID
		instID = inst.ID
	}
	m.mu.RUnlock()
	if ok && inst != nil {
		if !m.AutomationAllowed(ctx, instID) {
			return ErrSessionOwnedElsewhere
		}
		if instTenant == "" {
			mustOwn = true
		} else if instTenant != tenantID {
			return ErrSessionOwnedElsewhere
		}
	}
	if m.db == nil {
		if mustOwn {
			return ErrSessionOwnedElsewhere
		}
		return nil
	}
	dbCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var row struct {
		Foreign bool `db:"other_tenant"`
		Owned   bool `db:"caller_owns"`
	}
	err := m.db.GetContext(dbCtx, &row,
		`SELECT
			EXISTS (SELECT 1 FROM sandbox_instances WHERE session_id = $1 AND tenant_id <> '' AND tenant_id <> $2) AS other_tenant,
			EXISTS (SELECT 1 FROM sandbox_instances WHERE session_id = $1 AND tenant_id = $2) AS caller_owns`,
		sessionID, tenantID)
	if err != nil {
		logger.WithFields("tenant_id", tenantID, "error", err.Error()).
			Warn("sandbox_manager: session ownership lookup failed; refusing")
		return ErrSessionOwnedElsewhere
	}
	if row.Foreign || (mustOwn && !row.Owned) {
		return ErrSessionOwnedElsewhere
	}
	if m.releaseAccess != nil {
		var protected bool
		err := m.db.GetContext(dbCtx, &protected, `SELECT EXISTS(SELECT 1 FROM sandbox_instances s
 JOIN sandbox_app_private_machines p ON p.sandbox_id=s.id AND p.incarnation=s.workspace_incarnation
 WHERE s.session_id=$1 AND s.destroyed_at IS NULL)`, sessionID)
		if err != nil || protected {
			return ErrSessionOwnedElsewhere
		}
	}
	return nil
}

// ownedByAnotherTenant reports whether inst is stamped with a tenant other
// than tenantID. Callers without a tenant (CLI, evals, internal agents) and
// instances without one are left to the caller's own scoping.
func ownedByAnotherTenant(inst *Instance, tenantID string) bool {
	return inst != nil && tenantID != "" && inst.Config.TenantID != "" && inst.Config.TenantID != tenantID
}
