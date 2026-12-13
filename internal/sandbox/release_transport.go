package sandbox

import (
	"context"
	"errors"
	"net"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox/toolbox"
	"github.com/jmoiron/sqlx"
)

// SetReleaseAccess is configured before starting any scheduler or request
// handler. Keep checking durable markers even if hosting is later turned off.
func (m *SandboxManager) SetReleaseAccess(allow func(context.Context, string) bool) {
	m.releaseAccess = allow
}

// UnrestrictedMachine is called only after resolving an owned, canonical
// sandbox ID. A failure to read the marker cannot grant machine access.
func UnrestrictedMachine(ctx context.Context, db *sqlx.DB, id string) bool {
	if db == nil || id == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var protected bool
	err := db.GetContext(ctx, &protected, `SELECT EXISTS(SELECT 1 FROM sandbox_app_private_machines p
 JOIN sandbox_instances s ON s.id=p.sandbox_id AND s.workspace_incarnation=p.incarnation WHERE p.sandbox_id=$1)`, id)
	return err == nil && !protected
}

func (m *SandboxManager) CanAccessMachine(ctx context.Context, tenant, id string) bool {
	return m == nil || m.releaseAccess == nil || m.releaseAccess(ctx, tenant) || UnrestrictedMachine(ctx, m.db, id)
}

// Jobs and incoming webhooks have a tenant but no verifiable current human
// grant. An old job must not inherit access when a VM acquires credentials.
func (m *SandboxManager) AutomationAllowed(ctx context.Context, id string) bool {
	return m.releaseAccess == nil || UnrestrictedMachine(ctx, m.db, id)
}

// ReleaseTarget identifies a single boot at the runner. TenantID is the
// backend tenant, which can differ from the app's effective owner (instance).
type ReleaseTarget struct {
	SandboxID, TenantID, OwnerRunID, ReleaseID string
}

func (t ReleaseTarget) Valid() bool {
	return t.SandboxID != "" && t.TenantID != "" && t.OwnerRunID != "" && toolbox.ValidReleaseID(t.ReleaseID)
}

var ErrReleaseTarget = errors.New("verified release target unavailable")

// ReleaseTransport never falls back to a file upload, TCP forward or HTTP.
// An empty environment removes the file and stops this release's unit.
type ReleaseTransport interface {
	ReleaseTransportEnabled() bool
	InstallReleaseEnvironment(context.Context, ReleaseTarget, []byte) error
	DialReleaseLink(context.Context, ReleaseTarget, []byte) (net.Conn, error)
}
