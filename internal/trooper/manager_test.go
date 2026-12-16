package trooper_test

import (
	"database/sql"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/database/migrations/migratedpg"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/trooper"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

func TestUnlistedAgentWakeUsesLegacyLookup(t *testing.T) {
	raw, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = raw.Close() })
	mgr := &sandbox.SandboxManager{}
	mgr.SetProductionPolicy(&projects.Store{Instances: projects.Instances{"listed": {}}})
	waker := trooper.NewManager(mgr, sqlx.NewDb(raw, "sqlmock"))

	// The legacy wake looks up a single globally unique ID. An unrelated
	// allowlist must neither add a tenant predicate nor translate no rows.
	mock.ExpectQuery(`^SELECT sandbox_id FROM troopers WHERE id = \$1 AND deleted_at IS NULL$`).
		WithArgs("missing").WillReturnError(sql.ErrNoRows)
	err = waker.WakeForAgent(t.Context(), "missing", "outside")
	require.ErrorIs(t, err, sql.ErrNoRows)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestAgentWakeChecksColdMachineOwner(t *testing.T) {
	db := migratedpg.New(t, "agent_wake")
	mgr := &sandbox.SandboxManager{}
	mgr.SetDBForTest(db)
	mgr.SetSandboxBillingResolver(func(string) bool { return false })
	waker := trooper.NewManager(mgr, db)
	backend, listed, id := uuid.NewString(), uuid.NewString(), uuid.NewString()
	_, err := db.Exec(`INSERT INTO troopers(id,tenant_id,sandbox_id,name,model) VALUES ($1,$2,'machine','test','test')`, id, backend)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO sandbox_instances(id,tenant_id,instance_id,session_id,backend,image,lifecycle_state)
        VALUES ('machine',$1,$2,'session','firecracker','test','stopped')`, backend, listed)
	require.NoError(t, err)

	// Stop at the normal billing gate for an unlisted destination. The
	// same backend tenant cannot auto-wake a listed instance through it.
	require.ErrorIs(t, waker.WakeForAgent(t.Context(), id, backend), sandbox.ErrSandboxBillingRequired)
	store := &projects.Store{Instances: projects.Instances{uuid.NewString(): {}}}
	mgr.SetProductionPolicy(store)
	require.ErrorIs(t, waker.WakeForAgent(t.Context(), id, backend), sandbox.ErrSandboxBillingRequired)
	store.Instances[listed] = struct{}{}
	require.ErrorIs(t, waker.WakeForAgent(t.Context(), id, backend), sandbox.ErrSessionOwnedElsewhere)
	require.ErrorIs(t, waker.WakeForAgent(t.Context(), id, listed), sandbox.ErrSessionOwnedElsewhere)
}
