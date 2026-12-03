package lifecycle

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"sync"
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	runtimesandbox "github.com/everstacklabs/everstack/internal/sandbox"
)

// sandbox_instances as on the production gateway DB (pg_dump --schema-only,
// 2026-10-06), minus the notify trigger and the snapshot foreign key, plus
// the sandbox_workspace_incarnation migration.
//
//go:embed testdata/sandbox_instances.sql
var sandboxInstancesDDL string

const (
	sbxOrgA  = "aaaaaaaa-0000-4000-8000-00000000000a"
	sbxInstA = "aaaaaaaa-0000-4000-8000-0000000000a1"
	sbxOrgB  = "bbbbbbbb-0000-4000-8000-00000000000b"
)

var sbxScopeA = runtimesandbox.TenantScope{Key: "org:" + sbxOrgA, Aliases: []string{sbxOrgA, sbxInstA}}

func seedSandbox(t *testing.T, repo *Repository, id, tenant, state string) {
	t.Helper()
	if _, err := repo.db.Exec(`INSERT INTO sandbox_instances (id, session_id, tenant_id, backend, image, lifecycle_state)
		VALUES ($1, $1, $2, 'firecracker', 'img', $3)`, id, tenant, state); err != nil {
		t.Fatalf("seed sandbox: %v", err)
	}
}

func pendingRow(id, tenant string) Row {
	return Row{ID: id, TenantID: tenant, SessionID: id, Status: StatePending, LifecycleState: StatePending,
		DesiredState: DesireRunning, Backend: "firecracker", Image: "img", Config: []byte("{}")}
}

// CONCURRENT_SANDBOXES counts the organization, not one of its ids: running
// sandboxes under the organization id and under its instance fill one cap
// together, while another organization's sandboxes never count.
func TestPGInsertPendingWithLimitCountsTheWholeOrganization(t *testing.T) {
	db := pgscratch.New(t, "sandbox_scope")
	pgscratch.MustExec(t, db, sandboxInstancesDDL)
	repo := NewRepository(db)
	ctx := context.Background()

	seedSandbox(t, repo, "sbx_a1", sbxOrgA, "running")
	seedSandbox(t, repo, "sbx_a2", sbxInstA, "running")
	seedSandbox(t, repo, "sbx_a_sleep", sbxInstA, "sleeping") // holds no slot
	for _, id := range []string{"sbx_b1", "sbx_b2", "sbx_b3", "sbx_b4"} {
		seedSandbox(t, repo, id, sbxOrgB, "running")
	}

	// Cap 3: A uses 2 across two ids, so exactly one more fits.
	if _, err := repo.InsertPendingWithLimit(ctx, pendingRow("sbx_a3", sbxInstA), 3, sbxScopeA); err != nil {
		t.Fatalf("A at 2/3 must fit one more: %v", err)
	}
	_, err := repo.InsertPendingWithLimit(ctx, pendingRow("sbx_a4", sbxOrgA), 3, sbxScopeA)
	if !errors.Is(err, runtimesandbox.ErrConcurrentSandboxLimit) {
		t.Fatalf("A at 3/3 via its own id: err = %v, want ErrConcurrentSandboxLimit", err)
	}

	// B's four running sandboxes are B's alone: with cap 5 B fits one more,
	// and A's three never counted toward it.
	scopeB := runtimesandbox.SingleTenantScope(sbxOrgB)
	if _, err := repo.InsertPendingWithLimit(ctx, pendingRow("sbx_b5", sbxOrgB), 5, scopeB); err != nil {
		t.Fatalf("B at 4/5 must fit one more: %v", err)
	}

	// Reviving A's sleeping sandbox needs a new slot and A is full.
	err = repo.SetDesiredStateWithLimit(ctx, "sbx_a_sleep", DesireRunning, 3, sbxScopeA)
	if !errors.Is(err, runtimesandbox.ErrConcurrentSandboxLimit) {
		t.Fatalf("revive at 3/3: err = %v, want ErrConcurrentSandboxLimit", err)
	}
	// A zero scope (callers without a resolver) counts the sandbox's own
	// tenant only, as before: sbx_a_sleep's tenant (the instance) has 2.
	if err := repo.SetDesiredStateWithLimit(ctx, "sbx_a_sleep", DesireRunning, 3, runtimesandbox.TenantScope{}); err != nil {
		t.Fatalf("tenant-only revive at 2/3: %v", err)
	}
}

// Two ids of one organization racing for its last slot share one advisory
// lock across replicas: exactly one wins.
func TestPGLastSandboxSlotIsSerializedAcrossOrganizationIDs(t *testing.T) {
	db := pgscratch.New(t, "sandbox_race")
	pgscratch.MustExec(t, db, sandboxInstancesDDL)
	repo := NewRepository(db)
	seedSandbox(t, repo, "sbx_a1", sbxOrgA, "running")

	var (
		wg              sync.WaitGroup
		mu              sync.Mutex
		granted, denied int
	)
	start := make(chan struct{})
	for i, tenant := range []string{sbxOrgA, sbxInstA, sbxOrgA, sbxInstA} {
		wg.Add(1)
		go func(i int, tenant string) {
			defer wg.Done()
			<-start
			row := pendingRow("sbx_race_"+string(rune('a'+i)), tenant)
			row.ShortCode = sql.NullString{String: "race" + string(rune('a'+i)), Valid: true}
			_, err := repo.InsertPendingWithLimit(context.Background(), row, 2, sbxScopeA)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				granted++
			case errors.Is(err, runtimesandbox.ErrConcurrentSandboxLimit):
				denied++
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}(i, tenant)
	}
	close(start)
	wg.Wait()
	if granted != 1 || denied != 3 {
		t.Fatalf("granted=%d denied=%d, want exactly one through the last slot", granted, denied)
	}
}

// A shadow-only scope locks and counts the sandbox's own tenant, as the
// pre-existing gate did.
func TestPGShadowScopeCountsTheTenantAlone(t *testing.T) {
	db := pgscratch.New(t, "sandbox_shadow")
	pgscratch.MustExec(t, db, sandboxInstancesDDL)
	repo := NewRepository(db)
	seedSandbox(t, repo, "sbx_a1", sbxOrgA, "running")
	seedSandbox(t, repo, "sbx_a2", sbxOrgA, "running")
	shadow := sbxScopeA
	shadow.ShadowOnly = true
	if _, err := repo.InsertPendingWithLimit(context.Background(), pendingRow("sbx_i1", sbxInstA), 2, shadow); err != nil {
		t.Fatalf("shadow: the instance has no sandboxes of its own and must fit: %v", err)
	}
}
