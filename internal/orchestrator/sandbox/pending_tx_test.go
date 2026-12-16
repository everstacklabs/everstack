package lifecycle

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/stretchr/testify/require"
)

func TestPGInsertPendingTxAdmissionAndCollisions(t *testing.T) {
	db := pgscratch.New(t, "pending_tx")
	pgscratch.MustExec(t, db, sandboxInstancesDDL)
	repo := NewRepository(db)
	ctx := t.Context()
	row := pendingRow("sbx_server_id", sbxInstA)
	row.CreateFingerprint = "reviewed"
	row.ShortCode = sql.NullString{String: "abcdefgh", Valid: true}
	tx := db.MustBegin()
	defer tx.Rollback()
	_, err := repo.InsertPendingTx(ctx, tx, row, 0, sbxScopeA)
	require.ErrorIs(t, err, sandbox.ErrConcurrentSandboxLimit)
	require.NoError(t, tx.Rollback())
	denied := errors.New("mount refused")
	_, err = repo.InsertPendingWithAdmission(ctx, row, 1, sbxScopeA, func(admission *sql.Tx) error {
		_, err := admission.Exec(`INSERT INTO sandbox_instances(id,session_id,tenant_id,backend,image)
 VALUES ('blocked','blocked',$1,'firecracker','img')`, sbxInstA)
		require.NoError(t, err)
		return denied
	})
	require.ErrorIs(t, err, denied)
	var count int
	require.NoError(t, db.Get(&count, "SELECT count(*) FROM sandbox_instances"))
	require.Zero(t, count)

	tx = db.MustBegin()
	defer tx.Rollback()
	// Force a real short-code collision with an earlier write in this tx.
	tx.MustExec(`INSERT INTO sandbox_instances(id,session_id,tenant_id,backend,image,short_code)
 VALUES ('sibling','sibling',$1,'firecracker','img',$2)`, sbxOrgA, row.ShortCode)
	got, err := repo.InsertPendingTx(ctx, tx, row, 2, sbxScopeA)
	require.NoError(t, err)
	require.NotEqual(t, row.ShortCode, got.ShortCode)
	require.True(t, IsShortCode(got.ShortCode.String))
	require.NotEmpty(t, got.Incarnation)
	require.Equal(t, row.CreateFingerprint, got.CreateFingerprint)
	require.JSONEq(t, "{}", string(got.Labels))
	require.NoError(t, tx.Get(&count, "SELECT count(*) FROM sandbox_instances"))
	require.Equal(t, 2, count)
	require.NoError(t, db.Get(&count, "SELECT count(*) FROM sandbox_instances"))
	require.Zero(t, count)
	require.NoError(t, tx.Commit())

	// A matching retry is resolved before counting the full organization.
	tx = db.MustBegin()
	defer tx.Rollback()
	same, err := repo.InsertPendingTx(ctx, tx, row, 2, sbxScopeA)
	require.NoError(t, err)
	require.Equal(t, got.Incarnation, same.Incarnation)
	require.Equal(t, got.ShortCode, same.ShortCode)
	require.NoError(t, tx.Commit())
	foreign, changed := row, row
	foreign.TenantID = sbxOrgB
	changed.CreateFingerprint = "changed"
	for _, conflict := range []Row{foreign, changed} {
		tx := db.MustBegin()
		out, err := repo.InsertPendingTx(ctx, tx, conflict, sandbox.UnlimitedSandboxLimit, sandbox.SingleTenantScope(conflict.TenantID))
		require.NoError(t, tx.Rollback())
		require.ErrorIs(t, err, ErrIdentityConflict)
		require.Empty(t, out)
	}
	replay, err := repo.InsertPendingWithLimit(ctx, row, 2, sbxScopeA)
	require.NoError(t, err)
	require.Equal(t, got.Incarnation, replay.Incarnation)
	_, err = db.Exec(`UPDATE sandbox_instances SET lifecycle_state='terminated' WHERE id=$1`, row.ID)
	require.NoError(t, err)
	tx = db.MustBegin()
	defer tx.Rollback()
	terminal, err := repo.InsertPendingTx(ctx, tx, row, 2, sbxScopeA)
	require.NoError(t, tx.Rollback())
	require.ErrorIs(t, err, ErrTerminalRow)
	require.Equal(t, got.Incarnation, terminal.Incarnation)
}

func TestPGInsertPendingTxChecksEffectiveOwnerOnReplay(t *testing.T) {
	db := pgscratch.New(t, "pending_owner")
	pgscratch.MustExec(t, db, sandboxInstancesDDL)
	repo := NewRepository(db)
	ctx := t.Context()
	row := pendingRow("reserved", sbxInstA)
	row.CreateFingerprint = "same-review"
	created, err := repo.InsertPendingWithLimit(ctx, row, 1, sbxScopeA)
	require.NoError(t, err)

	for _, state := range []string{"running", "terminated"} {
		_, err := db.Exec(`UPDATE sandbox_instances SET instance_id=$1, lifecycle_state=$2 WHERE id=$3`, sbxOrgB, state, row.ID)
		require.NoError(t, err)
		tx := db.MustBegin()
		got, err := repo.InsertPendingTx(ctx, tx, row, 1, sbxScopeA)
		require.NoError(t, tx.Rollback())
		require.ErrorIs(t, err, ErrIdentityConflict)
		require.Empty(t, got)
	}
	// Legacy callers still use raw tenant identity.
	got, err := repo.InsertPendingWithLimit(ctx, row, 1, sbxScopeA)
	require.ErrorIs(t, err, ErrTerminalRow)
	require.Equal(t, created.Incarnation, got.Incarnation)
}

func TestPGInsertPendingTxSharesOrganizationSlot(t *testing.T) {
	db := pgscratch.New(t, "pending_slot_tx")
	pgscratch.MustExec(t, db, sandboxInstancesDDL)
	repo := NewRepository(db)
	ctx := t.Context()
	tx := db.MustBegin()
	defer tx.Rollback()
	start := make(chan struct{})
	results := make(chan error, 2)
	go func() {
		<-start
		_, err := repo.InsertPendingWithLimit(ctx, pendingRow("standalone", sbxOrgA), 1, sbxScopeA)
		results <- err
	}()
	go func() {
		<-start
		_, err := repo.InsertPendingTx(ctx, tx, pendingRow("reserved", sbxInstA), 1, sbxScopeA)
		if err == nil {
			err = tx.Commit()
		} else {
			_ = tx.Rollback()
		}
		results <- err
	}()
	close(start)
	a, b := <-results, <-results
	if a != nil {
		a, b = b, a
	}
	require.NoError(t, a)
	require.ErrorIs(t, b, sandbox.ErrConcurrentSandboxLimit)
	var n int
	require.NoError(t, db.Get(&n, "SELECT count(*) FROM sandbox_instances"))
	require.Equal(t, 1, n)
}

func TestPGInsertPendingTxRetryLimit(t *testing.T) {
	db := pgscratch.New(t, "pending_retries")
	// Sequence increments survive savepoint rollbacks. Force every proposed
	// code to collide and count how many times the insert actually ran.
	pgscratch.MustExec(t, db, sandboxInstancesDDL, `
CREATE SEQUENCE attempts;
CREATE FUNCTION collide() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 PERFORM nextval('attempts');
 NEW.short_code := 'abcdefgh';
 RETURN NEW;
END $$;
CREATE TRIGGER force_collision BEFORE INSERT ON sandbox_instances
 FOR EACH ROW WHEN (NEW.id='forced') EXECUTE FUNCTION collide()`)
	tx := db.MustBegin()
	defer tx.Rollback()
	repo := NewRepository(db)
	first := pendingRow("first", sbxInstA)
	first.ShortCode = sql.NullString{String: "abcdefgh", Valid: true}
	_, err := repo.InsertPendingTx(t.Context(), tx, first, 2, sbxScopeA)
	require.NoError(t, err)
	_, err = repo.InsertPendingTx(t.Context(), tx, pendingRow("forced", sbxInstA), 2, sbxScopeA)
	require.ErrorContains(t, err, "could not allocate a unique short code")
	var attempts, pending int
	require.NoError(t, tx.QueryRow("SELECT last_value, (SELECT count(*) FROM sandbox_instances) FROM attempts").Scan(&attempts, &pending))
	require.Equal(t, 5, attempts)
	require.Equal(t, 1, pending)
	require.NoError(t, tx.Rollback())
	require.NoError(t, db.Get(&pending, "SELECT count(*) FROM sandbox_instances"))
	require.Zero(t, pending)
}
