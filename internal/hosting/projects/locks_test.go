package projects

import (
	"context"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/receipts"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

func TestOperationLockOrder(t *testing.T) {
	// apps.lockPushPhase: LockPushPool takes the shared group and machines,
	// then loadPushApp, checkPushLease, lockPushRule and loadPushRun.
	push := []LockStep{StepGrouping, StepMachines, StepMachines, StepMachines, StepPush, StepPush, StepPush}
	// A creation can take the database pool, instance and sandbox
	// concurrency locks in that order, all within StepPools.
	create := []LockStep{StepReceipt, StepAdmission, StepGrouping, StepProjects, StepPools, StepPools,
		StepPools, StepMachines, StepSettings, StepServices, StepPush, StepPreviewPlan}
	for _, order := range [][]LockStep{push, create} {
		l := NewLocks(nil, "one")
		for _, step := range order {
			require.NoError(t, l.Enter(step))
		}
		require.ErrorIs(t, l.Enter(StepReceipt), ErrLockOrder)
		require.ErrorIs(t, l.Enter(StepProjects), ErrLockOrder)
		require.ErrorIs(t, l.Enter(StepPreviewPlan+1), ErrLockOrder)
	}
}

func lockFixture(t *testing.T) *sqlx.DB {
	t.Helper()
	db := newStore(t).DB
	pgscratch.MustExec(t, db, `
 INSERT INTO hosting_projects(id,tenant_id,slug,name,created_by)
 VALUES ('z','one','zz','Z','owner'), ('a','one','aa','A','owner'), ('foreign','two','ff','F','owner');
 INSERT INTO sandbox_instances(id,session_id,tenant_id,instance_id,backend,image,lifecycle_state)
 VALUES ('z','z','legacy','one','firecracker','test','running'),
        ('a','a','one','','firecracker','test','running'),
        ('foreign','foreign','one','two','firecracker','test','running')`)
	return db
}

func TestOperationLocksScope(t *testing.T) {
	ctx := t.Context()
	db := lockFixture(t)
	for _, id := range []string{"foreign", "missing"} {
		tx := db.MustBegin()
		defer tx.Rollback()
		l := NewLocks(tx, "one")
		require.ErrorIs(t, l.Projects(ctx, id), ErrNotFound)
		require.ErrorIs(t, l.Machines(ctx, []string{id}, true), ErrNotFound)
		require.NoError(t, l.Machines(ctx, []string{id}, false))
		require.ErrorIs(t, l.Projects(ctx, "a"), ErrLockOrder)
	}
	// A foreign row was never locked, including when its legacy tenant matched.
	pgscratch.MustExec(t, db, `SELECT id FROM hosting_projects WHERE id='foreign' FOR UPDATE NOWAIT`,
		`SELECT id FROM sandbox_instances WHERE id='foreign' FOR UPDATE NOWAIT`)

	tx := db.MustBegin()
	defer tx.Rollback()
	l := NewLocks(tx, "one")
	require.NoError(t, l.Grouping(ctx, false))
	var timeout string
	require.NoError(t, tx.Get(&timeout, "SHOW lock_timeout"))
	require.Equal(t, "5s", timeout)
	var ok bool
	require.NoError(t, db.Get(&ok, `SELECT pg_try_advisory_xact_lock_shared(hashtextextended('hosting-projects/one',0))`))
	require.True(t, ok)
	require.NoError(t, db.Get(&ok, `SELECT pg_try_advisory_xact_lock(hashtextextended('hosting-projects/one',0))`))
	require.False(t, ok)
	require.NoError(t, db.Get(&ok, `SELECT pg_try_advisory_xact_lock(hashtextextended('hosting-projects/two',0))`))
	require.True(t, ok)
	require.ErrorIs(t, l.Projects(ctx, ""), ErrInvalid)
	require.ErrorIs(t, l.Machines(ctx, []string{""}, false), ErrInvalid)
}

func TestOperationLocksPostgresOrder(t *testing.T) {
	db := lockFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	key := receipts.Key{Tenant: "one", RequestID: uuid.NewString()}
	// Hold every lock on an independent connection. The worker must block
	// on each one in order despite reversed input and physical row order.
	blocks := []struct {
		query string
		arg   string
		tx    *sqlx.Tx
		pid   int
	}{
		{query: `SELECT pg_advisory_xact_lock(hashtextextended('hosting-receipt/one/'||$1,0))`, arg: key.RequestID},
		{query: lockDeployment, arg: key.Tenant},
		{query: `UPDATE hosting_projects SET revision=2 WHERE id=$1`, arg: "a"},
		{query: `SELECT id FROM hosting_projects WHERE id=$1 FOR UPDATE`, arg: "z"},
		{query: `SELECT id FROM sandbox_instances WHERE id=$1 FOR UPDATE`, arg: "a"},
		{query: `SELECT id FROM sandbox_instances WHERE id=$1 FOR UPDATE`, arg: "z"},
	}
	for i := range blocks {
		b := &blocks[i]
		b.tx = db.MustBegin()
		defer b.tx.Rollback()
		require.NoError(t, b.tx.Get(&b.pid, "SELECT pg_backend_pid()"))
		b.tx.MustExec(b.query, b.arg)
	}
	tx := db.MustBegin()
	defer tx.Rollback()
	var pid int
	require.NoError(t, tx.Get(&pid, "SELECT pg_backend_pid()"))
	l := NewLocks(tx, key.Tenant)
	store := receipts.Store{DB: db}
	ids := []string{"z", "a", "z"}
	done := make(chan error, 1)
	go func() {
		err := l.Enter(StepReceipt)
		if err == nil {
			err = store.LockTx(ctx, tx, key)
		}
		if err == nil {
			err = l.Grouping(ctx, true)
		}
		if err == nil {
			err = l.Projects(ctx, ids...)
		}
		if err == nil {
			err = l.Machines(ctx, ids, true)
		}
		done <- err
	}()
	for i, b := range blocks {
		require.Eventually(t, func() bool {
			var blocked bool
			return db.GetContext(ctx, &blocked, `SELECT $1=ANY(pg_blocking_pids($2))`, b.pid, pid) == nil && blocked
		}, 3*time.Second, 10*time.Millisecond, "expected blocker %d", i)
		require.NoError(t, b.tx.Commit())
	}
	require.NoError(t, <-done)
	require.Equal(t, []string{"z", "a", "z"}, ids)
	var revision int
	require.NoError(t, tx.Get(&revision, `SELECT revision FROM hosting_projects WHERE tenant_id='one' AND id='a'`))
	require.Equal(t, 2, revision)
	require.NoError(t, tx.Rollback())
	pgscratch.MustExec(t, db, `SELECT id FROM hosting_projects FOR UPDATE NOWAIT`,
		`SELECT id FROM sandbox_instances FOR UPDATE NOWAIT`)
}
