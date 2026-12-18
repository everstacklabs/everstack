package appservices

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/database/migrations/migratedpg"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/lib/access"
	lifecycle "github.com/everstacklabs/everstack/internal/orchestrator/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/services/encryption"
	"github.com/stretchr/testify/require"
)

// Exercise the actual placement FKs, activity writer and both work queues
// across independent connections to the migrated gateway database.
func TestPGHostingReservationTx(t *testing.T) {
	db := migratedpg.New(t, "hosting_reserve")
	ctx := projects.WithLoginDecision(t.Context(), entryaccess.Decision{
		InstanceID: "one", OrgID: "org", UserID: "owner", PlatformUserID: "verified", Role: "owner",
		Mode: entryaccess.Enforce, Known: true, Allowed: true, Perms: access.Set{"sandboxes.write": {}},
	})
	store := &projects.Store{DB: db, Instances: projects.Instances{"one": {}}}
	repo := lifecycle.NewRepository(db)
	cipher, err := encryption.NewCredentialCipher("test", map[string]string{"test": strings.Repeat("k", 32)}, "", false)
	require.NoError(t, err)
	d := &driver{}
	m := &Manager{DB: db, AllInstances: true, PoolLimit: 1, Limit: 1, Driver: d, Cipher: cipher,
		Authorize:   func(context.Context, string, Action) bool { return true },
		CheckAccess: func(context.Context, string) (bool, error) { return true, nil },
	}
	// Probe from another connection. Each successful probe releases its
	// transaction lock at the end of the statement.
	assertLocks := func(pool, concurrency bool) {
		t.Helper()
		var groupFree, poolFree, tenantFree, slotFree bool
		require.NoError(t, db.QueryRowContext(ctx, `SELECT
 pg_try_advisory_xact_lock_shared(hashtextextended('hosting-projects/one',0)),
 pg_try_advisory_xact_lock(hashtextextended('app-services-pool',0)),
 pg_try_advisory_xact_lock(hashtextextended('app-services/one',0)),
 pg_try_advisory_xact_lock(hashtext($1))`, sandbox.SingleTenantScope("one").LockName()).
			Scan(&groupFree, &poolFree, &tenantFree, &slotFree))
		require.False(t, groupFree)
		require.Equal(t, !pool, poolFree)
		require.Equal(t, !pool, tenantFree)
		require.Equal(t, !concurrency, slotFree)
	}
	m.HasStorage = func(context.Context, map[string]string) (bool, error) {
		assertLocks(true, false)
		return true, nil
	}
	assertInvisible := func() {
		t.Helper()
		rows, err := repo.ClaimDue(ctx, "leader", "test", 1, time.Minute)
		require.NoError(t, err)
		require.Empty(t, rows)
		work, err := m.reconcile(ctx)
		require.NoError(t, err)
		require.False(t, work)
		require.Empty(t, d.request)
		var count int
		require.NoError(t, db.Get(&count, `SELECT
 (SELECT count(*) FROM hosting_projects) + (SELECT count(*) FROM hosting_environments) +
 (SELECT count(*) FROM hosting_components) + (SELECT count(*) FROM hosting_placements) +
 (SELECT count(*) FROM hosting_activity) + (SELECT count(*) FROM sandbox_instances) +
 (SELECT count(*) FROM sandbox_app_services)`))
		require.Zero(t, count)
	}

	req := ReserveRequest{Name: "store", Kind: Postgres}
	for _, commit := range []bool{false, true} {
		require.NoError(t, m.CheckReserve(ctx, "one", req))
		tx, err := projects.BeginReservationTx(ctx, db)
		require.NoError(t, err)
		defer tx.Rollback()
		require.NoError(t, projects.LockGroupingTx(ctx, tx, "one"))
		p, err := store.CreateTx(ctx, tx, "one", "owner", "", "Shop")
		require.NoError(t, err)
		require.Equal(t, "shop", p.Slug)
		assertLocks(false, false)
		service, existing, err := m.ReserveTx(ctx, tx, "one", req)
		require.NoError(t, err)
		require.False(t, existing)
		require.Equal(t, "provisioning", service.Status)
		machine, err := repo.InsertPendingTx(ctx, tx, lifecycle.Row{
			ID: "sbx_web", SessionID: "web", TenantID: "one", Backend: "firecracker", Image: "test", Config: []byte("{}"),
			Status: lifecycle.StatePending, LifecycleState: lifecycle.StatePending, DesiredState: lifecycle.DesireRunning,
		}, sandbox.UnlimitedSandboxLimit, sandbox.TenantScope{})
		require.NoError(t, err)
		require.NotEmpty(t, machine.Incarnation)
		assertLocks(true, true)
		web, err := store.PlaceTx(ctx, tx, "one", &p, p.ProductionID, projects.Placement{Name: "Site", Slug: "site", SandboxID: machine.ID})
		require.NoError(t, err)
		data, err := store.PlaceTx(ctx, tx, "one", &p, p.ProductionID, projects.Placement{Name: "Data", Slug: "data", ServiceID: service.ID})
		require.NoError(t, err)
		require.EqualValues(t, 1, web.Revision)
		require.Equal(t, web.Revision, data.Revision)
		require.NotEmpty(t, web.PlacementID)
		require.NotEmpty(t, data.PlacementID)
		require.NotEqual(t, web.PlacementID, data.PlacementID)
		var events int
		require.NoError(t, tx.Get(&events, `SELECT count(*) FROM hosting_activity
 WHERE tenant_id='one' AND project_id=$1 AND environment_id=$2 AND actor_id='verified' AND action='resource_added'
 AND ((placement_id=$3 AND component_id=$4 AND sandbox_id=$5 AND incarnation=$6)
   OR (placement_id=$7 AND component_id=$8 AND service_id=$9))`,
			p.ID, p.ProductionID, web.PlacementID, web.ComponentID, machine.ID, machine.Incarnation,
			data.PlacementID, data.ComponentID, service.ID))
		require.Equal(t, 2, events)
		assertInvisible()
		if !commit {
			// A final duplicate slot must roll back even the earlier allocations.
			_, err = store.PlaceTx(ctx, tx, "one", &p, p.ProductionID, projects.Placement{ComponentID: data.ComponentID, ServiceID: service.ID})
			require.ErrorIs(t, err, projects.ErrConflict)
			require.NoError(t, tx.Rollback())
			assertInvisible()
			continue
		}
		require.NoError(t, tx.Commit())
		list, err := store.List(ctx, "one", "")
		require.NoError(t, err)
		require.Len(t, list.Projects, 1)
		require.Equal(t, web.Revision, list.Projects[0].Revision)
		rows, err := repo.ClaimDue(ctx, "leader", "test", 2, time.Minute)
		require.NoError(t, err)
		require.Len(t, rows, 1)
		require.Equal(t, machine.Incarnation, rows[0].Incarnation)
		work, err := m.reconcile(ctx)
		require.NoError(t, err)
		require.True(t, work)
		require.Equal(t, "prepare", d.request)
		require.Equal(t, service.ID, d.last.ID)
	}
}

func TestPGReserveTxChecksAndNameOwnership(t *testing.T) {
	m, _ := fixture(t)
	ctx := t.Context()
	req := ReserveRequest{Name: "orders", Kind: Postgres}
	require.ErrorIs(t, m.CheckReserve(ctx, "other", req), ErrForbidden)
	require.ErrorIs(t, m.CheckReserve(ctx, "one", ReserveRequest{Name: "invalid!", Kind: Redis}), ErrInvalid)
	m.Authorize = func(_ context.Context, _ string, action Action) bool { return action != Provision }
	require.ErrorIs(t, m.CheckReserve(ctx, "one", req), ErrForbidden)
	m.Authorize = func(_ context.Context, tenant string, action Action) bool {
		return tenant == "one" && action == Provision
	}
	m.CheckAccess = func(context.Context, string) (bool, error) { return false, nil }
	require.ErrorIs(t, m.CheckReserve(ctx, "one", req), ErrUnavailable)
	m.CheckAccess = func(context.Context, string) (bool, error) { return true, nil }
	require.NoError(t, m.CheckReserve(ctx, "one", req))

	// Do not re-enter external authorization or account callbacks under locks.
	authorize, active := m.Authorize, m.CheckAccess
	m.Authorize = func(context.Context, string, Action) bool { t.Fatal("authorization in tx"); return false }
	m.CheckAccess = func(context.Context, string) (bool, error) { t.Fatal("account check in tx"); return false, nil }
	tx := m.DB.MustBegin()
	defer tx.Rollback()
	_, _, err := m.ReserveTx(ctx, tx, "other", req)
	require.ErrorIs(t, err, ErrForbidden)
	_, _, err = m.ReserveTx(ctx, tx, "one", ReserveRequest{Name: "orders", Kind: "invalid"})
	require.ErrorIs(t, err, ErrInvalid)
	first, existing, err := m.ReserveTx(ctx, tx, "one", req)
	require.NoError(t, err)
	require.False(t, existing)
	require.NoError(t, tx.Commit())
	m.Authorize, m.CheckAccess = authorize, active
	retry, err := m.Create(ctx, "one", req.Name, req.Kind)
	require.NoError(t, err)
	require.Equal(t, first.ID, retry.ID)

	// Postgres enforces that an idempotent lookup performs no writes.
	require.NoError(t, m.CheckReserve(ctx, "one", req))
	tx = m.DB.MustBegin()
	defer tx.Rollback()
	tx.MustExec("SET TRANSACTION READ ONLY")
	got, existing, err := m.ReserveTx(ctx, tx, "one", req)
	require.NoError(t, err)
	require.True(t, existing)
	require.Equal(t, first, got)
	require.NoError(t, tx.Commit())

	// The same name in a second enabled instance reserves its own row.
	m.AllInstances, m.Tenant, m.PoolLimit = true, "", 2
	m.HasStorage = func(context.Context, map[string]string) (bool, error) { return true, nil }
	m.Authorize = func(_ context.Context, tenant string, action Action) bool {
		return tenant == "two" && action == Provision
	}
	require.NoError(t, m.CheckReserve(ctx, "two", req))
	tx = m.DB.MustBegin()
	defer tx.Rollback()
	other, existing, err := m.ReserveTx(ctx, tx, "two", req)
	require.NoError(t, err)
	require.False(t, existing)
	require.NotEqual(t, first.ID, other.ID)
	require.NoError(t, tx.Rollback())
}

func TestPGReserveTxSharesLastPoolSlotWithCreate(t *testing.T) {
	m, _ := fixture(t)
	m.AllInstances, m.Tenant, m.PoolLimit, m.Limit = true, "", 1, 1
	m.HasStorage = func(context.Context, map[string]string) (bool, error) { return true, nil }
	ctx := t.Context()
	req := ReserveRequest{Name: "store", Kind: Postgres}
	require.NoError(t, m.CheckReserve(ctx, "one", req))
	tx, err := projects.BeginReservationTx(ctx, m.DB)
	require.NoError(t, err)
	defer tx.Rollback()
	// Combined operations can already have read a receipt before contention.
	var count int
	require.NoError(t, tx.Get(&count, "SELECT count(*) FROM sandbox_app_services"))
	require.Zero(t, count)
	start := make(chan struct{})
	results := make(chan error, 2)
	go func() {
		<-start
		_, err := m.Create(ctx, "two", "store", Postgres)
		results <- err
	}()
	go func() {
		<-start
		_, _, err := m.ReserveTx(ctx, tx, "one", req)
		if err == nil {
			err = tx.Commit()
		} else {
			_ = tx.Rollback()
		}
		results <- err
	}()
	close(start)
	require.ElementsMatch(t, []error{nil, ErrPoolFull}, []error{<-results, <-results})
}

func TestPGReserveTxSeesCommittedCapacityAfterEarlierRead(t *testing.T) {
	m, _ := fixture(t)
	m.AllInstances, m.Tenant, m.PoolLimit, m.Limit = true, "", 1, 1
	m.HasStorage = func(context.Context, map[string]string) (bool, error) { return true, nil }
	ctx := t.Context()
	req := ReserveRequest{Name: "store", Kind: Postgres}
	require.NoError(t, m.CheckReserve(ctx, "one", req))

	// Make sure the reservation helper overrides a stricter session default.
	m.DB.SetMaxOpenConns(1)
	_, err := m.DB.ExecContext(ctx, "SET default_transaction_isolation = 'repeatable read'")
	require.NoError(t, err)
	tx, err := projects.BeginReservationTx(ctx, m.DB)
	require.NoError(t, err)
	defer tx.Rollback()
	m.DB.SetMaxOpenConns(3)
	var isolation string
	require.NoError(t, tx.Get(&isolation, "SHOW transaction_isolation"))
	require.Equal(t, "read committed", isolation)
	var count int
	require.NoError(t, tx.Get(&count, "SELECT count(*) FROM sandbox_app_services"))
	require.Zero(t, count)
	_, err = m.Create(ctx, "two", "other", Postgres)
	require.NoError(t, err)
	_, _, err = m.ReserveTx(ctx, tx, "one", req)
	require.ErrorIs(t, err, ErrPoolFull)
	require.NoError(t, tx.Rollback())
	require.NoError(t, m.DB.Get(&count, "SELECT count(*) FROM sandbox_app_services"))
	require.Equal(t, 1, count)
}

func TestPGReserveTxLocksPoolBeforeInstance(t *testing.T) {
	m, _ := fixture(t)
	m.AllInstances, m.Tenant, m.PoolLimit = true, "", 2
	m.HasStorage = func(context.Context, map[string]string) (bool, error) { return true, nil }
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	req := ReserveRequest{Name: "store", Kind: Postgres}
	require.NoError(t, m.CheckReserve(ctx, "one", req))

	// Block just the instance lock. Once the reservation waits on it, an
	// independent transaction must find the shared pool already locked.
	blocker := m.DB.MustBegin()
	defer blocker.Rollback()
	blocker.MustExec(`SELECT pg_advisory_xact_lock(hashtextextended('app-services/one',0))`)
	tx, err := projects.BeginReservationTx(ctx, m.DB)
	require.NoError(t, err)
	defer tx.Rollback()
	var pid int
	require.NoError(t, tx.Get(&pid, "SELECT pg_backend_pid()"))
	done := make(chan error, 1)
	go func() {
		_, _, err := m.ReserveTx(ctx, tx, "one", req)
		done <- err
	}()
	require.Eventually(t, func() bool {
		var waiting bool
		return m.DB.GetContext(ctx, &waiting, `SELECT EXISTS (
 SELECT 1 FROM pg_locks WHERE pid=$1 AND locktype='advisory' AND NOT granted)`, pid) == nil && waiting
	}, 5*time.Second, 10*time.Millisecond)
	var poolFree bool
	require.NoError(t, m.DB.GetContext(ctx, &poolFree, `SELECT pg_try_advisory_xact_lock(hashtextextended('app-services-pool',0))`))
	require.NoError(t, blocker.Commit())
	require.NoError(t, <-done)
	require.False(t, poolFree)
	require.NoError(t, tx.Commit())
}
