package projects

import (
	"context"
	"database/sql"
	"testing"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/lib/access"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

func TestMachineGuardsResolveOwnedTargets(t *testing.T) {
	s, p, in := groupingFixture(t)
	ctx := t.Context()
	pgscratch.MustExec(t, s.DB, `INSERT INTO sandbox_instances(id,session_id,tenant_id,instance_id,backend,image,lifecycle_state,workspace_incarnation)
 VALUES ('peer','peer-session','backend','one','firecracker','test','running','another'),
 ('foreign','other','one','two','firecracker','test','running','other')`)
	var ops []MachineOp
	var ids [][]string
	var caller *sql.Tx
	s.Guards.Machine("first", func(_ context.Context, _ *sql.Tx, _ string, ids []string, _ MachineOp) error {
		ids[0] = "changed"
		return nil
	})
	s.Guards.Machine("second", func(ctx context.Context, tx *sql.Tx, tenant string, targets []string, op MachineOp) error {
		require.Equal(t, "one", tenant)
		require.NotNil(t, tx)
		if caller != nil {
			require.Same(t, caller, tx)
			var incarnation string
			require.NoError(t, tx.QueryRowContext(ctx, `SELECT workspace_incarnation FROM sandbox_instances
 WHERE COALESCE(NULLIF(instance_id,''),tenant_id)=$1 AND id=$2`, tenant, targets[0]).Scan(&incarnation))
			require.Equal(t, "new", incarnation)
		} else {
			var readOnly bool
			require.NoError(t, tx.QueryRowContext(ctx, `SELECT current_setting('transaction_read_only')::boolean`).Scan(&readOnly))
			require.True(t, readOnly)
		}
		ops = append(ops, op)
		ids = append(ids, targets)
		return ErrBusy
	})
	s.Guards.Machine("third", func(context.Context, *sql.Tx, string, []string, MachineOp) error {
		t.Fatal("guard ran after veto")
		return nil
	})
	require.NoError(t, s.CheckMachines(ctx, "one", []string{"foreign", "absent"}, false))
	require.NoError(t, s.CheckMachines(ctx, "unlisted", []string{"main"}, false))
	require.Empty(t, ops)
	require.ErrorIs(t, s.CheckSession(ctx, "one", "peer-session", []string{"main", "main", "foreign"}, false), ErrBusy)
	require.ErrorIs(t, s.CheckSession(ctx, "one", "peer-session", nil, true), ErrBusy)
	require.ErrorIs(t, s.CheckWorkload(ctx, "one", []string{"main"}, []string{"peer-session"}, "main"), ErrBusy)
	require.ErrorIs(t, s.CheckWorkload(ctx, "one", []string{"peer"}, nil, ""), ErrBusy)
	tx, err := s.DB.BeginTxx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	caller = tx.Tx
	_, err = tx.ExecContext(ctx, "UPDATE sandbox_instances SET workspace_incarnation='new' WHERE id='main' AND instance_id='one'")
	require.NoError(t, err)
	require.ErrorIs(t, s.CheckMachinesTx(ctx, tx.Tx, "one", []string{"main"}, false), ErrBusy)
	require.NoError(t, tx.Rollback())
	caller = nil
	_, err = s.Place(ctx, "one", p.ID, p.ProductionID, in)
	require.NoError(t, err)
	pgscratch.MustExec(t, s.DB, `INSERT INTO sandbox_apps(sandbox_id,tenant_id,incarnation,run_id,label,port,health_path,keep_running,published,revision)
 SELECT id,'one',workspace_incarnation,workspace_run_id,'app-main',3000,'/',true,true,1 FROM sandbox_instances WHERE id='main'`)
	require.ErrorIs(t, s.CheckMachines(ctx, "one", []string{"main"}, false), ErrForbidden, "the guard cannot replace production authorization")
	// An approved schedule or a non-destructive recovery can pass
	// Production checks. Neither exempts the target from feature guards.
	admin := WithLoginDecision(ctx, entryaccess.Decision{UserID: "u", InstanceID: "one", OrgID: "org", Role: "admin", Mode: entryaccess.Enforce, Known: true, Allowed: true, Perms: access.Set{"sandboxes.write": {}}})
	require.ErrorIs(t, s.CheckWorkload(ctx, "one", nil, []string{"main"}, "main"), ErrBusy)
	require.ErrorIs(t, s.CheckWorkload(admin, "one", nil, []string{"main"}, ""), ErrForbidden)
	require.ErrorIs(t, s.CheckRecovery(ctx, "one", "main"), ErrForbidden)
	require.ErrorIs(t, s.CheckRecovery(admin, "one", "main"), ErrBusy)
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET desired_state='terminated' WHERE instance_id='one' AND id IN ('main','peer')`)
	require.ErrorIs(t, s.CheckRecovery(admin, "one", "main"), ErrForbidden)
	require.ErrorIs(t, s.CheckRecovery(admin, "one", "peer"), ErrBusy)
	require.Equal(t, []MachineOp{MachineSession, MachineDestroy, MachineWorkload, MachineWorkload, MachineWrite, MachineWorkload, MachineWrite, MachineDestroy}, ops)
	require.Equal(t, [][]string{{"main", "peer"}, {"peer"}, {"main", "peer"}, {"peer"}, {"main"}, {"main"}, {"main"}, {"peer"}}, ids)
}

func TestRemovalGuardsShareTheEditTransaction(t *testing.T) {
	s, p, in := groupingFixture(t)
	ctx := t.Context()
	placed, err := s.Place(ctx, "one", p.ID, p.ProductionID, in)
	require.NoError(t, err)
	remove := Removal{Revision: placed.Revision}
	var checks []RemovalCheck
	block := true
	s.Guards.Removal(30, "plan_hold", func(context.Context, *sqlx.Tx, RemovalCheck) (*Conflict, error) {
		if block {
			t.Fatal("guard ran after conflict")
		}
		return nil, nil
	})
	s.Guards.Removal(20, "image_service_in_use", func(context.Context, *sqlx.Tx, RemovalCheck) (*Conflict, error) {
		if !block {
			return nil, nil
		}
		return &Conflict{Message: "Still in use."}, nil
	})
	s.Guards.Removal(10, "settings_pending", func(ctx context.Context, tx *sqlx.Tx, c RemovalCheck) (*Conflict, error) {
		if !block {
			return nil, nil
		}
		var revision int64
		require.NoError(t, tx.GetContext(ctx, &revision, "SELECT revision FROM hosting_projects WHERE tenant_id=$1 AND id=$2", c.Tenant, c.Project))
		require.Equal(t, placed.Revision+1, revision, "the new revision is visible only in this transaction")
		checks = append(checks, c)
		return nil, nil
	})
	require.ErrorIs(t, s.Delete(ctx, "two", p.ID, remove), ErrNotFound)
	require.ErrorIs(t, s.Delete(ctx, "one", p.ID, Removal{Revision: 1}), ErrChanged)
	_, err = s.Remove(ctx, "one", p.ID, p.ProductionID, "missing", remove)
	require.ErrorIs(t, err, ErrNotFound)
	require.Empty(t, checks)
	remove.AutomationFingerprint = "malformed"
	_, err = s.Remove(ctx, "one", p.ID, p.ProductionID, placed.ComponentID, remove)
	conflict := &Conflict{Code: "image_service_in_use", Message: "Still in use."}
	require.Equal(t, conflict, err, "removal guards run before confirmation")
	require.Equal(t, conflict, s.Delete(ctx, "one", p.ID, remove))
	require.Equal(t, []RemovalCheck{{Tenant: "one", Project: p.ID, Environment: p.ProductionID, Component: placed.ComponentID}, {Tenant: "one", Project: p.ID, WholeProject: true}}, checks)
	block = false
	require.ErrorIs(t, s.Delete(ctx, "one", p.ID, remove), ErrInvalid)
	remove.AutomationFingerprint = ""
	out, err := s.Remove(ctx, "one", p.ID, p.ProductionID, placed.ComponentID, remove)
	require.NoError(t, err, "a veto must leave both component and revision untouched")
	require.NoError(t, s.Delete(ctx, "one", p.ID, Removal{Revision: out.Revision}))
}

func TestGuardRegistrationAndEnvironmentPolicy(t *testing.T) {
	s := &Store{Instances: Instances{"one": {}}}
	check := func(context.Context, *sql.Tx, string, []string, MachineOp) error { return nil }
	remove := func(context.Context, *sqlx.Tx, RemovalCheck) (*Conflict, error) { return nil, nil }
	s.Guards.Machine("first", check)
	s.Guards.Removal(10, "settings_pending", remove)
	require.Panics(t, func() { s.Guards.Machine("first", check) })
	require.Panics(t, func() { s.Guards.Machine("nil", nil) })
	require.Panics(t, func() { s.Guards.Removal(10, "second", remove) })
	require.Panics(t, func() { s.Guards.Removal(20, "settings_pending", remove) })
	write := func(Permissions) bool { return true }
	require.Panics(t, func() { s.Guards.EnvironmentKind("production", write) })
	s.Guards.EnvironmentKind("preview", write)
	ctx := WithLoginDecision(t.Context(), entryaccess.Decision{UserID: "u", InstanceID: "one", OrgID: "org", Role: "owner", Mode: entryaccess.Enforce, Known: true, Allowed: true, Perms: access.Set{"sandboxes.write": {}}})
	require.True(t, s.CanWriteEnvironment(ctx, "one", "production"))
	require.False(t, s.CanWriteEnvironment(DenyProductionWrite(ctx), "one", "production"))
	require.False(t, s.CanWriteEnvironment(ctx, "one", "unknown"))
	require.False(t, s.CanWriteEnvironment(ctx, "unlisted", "preview"))
	require.False(t, s.CanWriteEnvironment(t.Context(), "one", "preview"))
	member := overviewReader(t.Context(), "sandboxes.write")
	require.True(t, s.CanWriteEnvironment(member, "one", "preview"))
	require.False(t, s.CanWriteEnvironment(member, "one", "production"))
	require.Panics(t, func() { s.Guards.Machine("late", check) })
	require.Panics(t, func() { s.Guards.Removal(30, "late", remove) })
	require.Panics(t, func() { s.Guards.EnvironmentKind("new", write) })
}
