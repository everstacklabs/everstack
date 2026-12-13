package lifecycle

import (
	"context"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox/snapshot"
)

func TestPGSleepReceiptBoundToRunAndFirstCause(t *testing.T) {
	db := pgscratch.New(t, "sleep_receipt")
	pgscratch.MustExec(t, db, sandboxInstancesDDL)
	repo := NewRepository(db)
	ctx := t.Context()
	seedSandbox(t, repo, "sandbox", sbxOrgA, StateRunning)
	if _, err := db.ExecContext(ctx, setDesiredStateQuery, "sandbox", DesireSleeping, "idle_timeout"); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetDesiredState(ctx, "sandbox", DesireSleeping); err != nil {
		t.Fatal(err)
	}
	row, err := repo.GetByID(ctx, "sandbox")
	if err != nil || row.SleepReason.String != "idle_timeout" {
		t.Fatalf("duplicate overwrote cause: %v %v", row.SleepReason, err)
	}
	owner := snapshot.WorkspaceOwner{TenantID: row.TenantID, SandboxID: row.ID, Incarnation: row.Incarnation, RunID: row.WorkspaceRunID}
	ref := snapshot.WorkspaceRef{Key: snapshot.RunPrefix(owner) + "saved.tar.gz", SHA256: strings.Repeat("c", 64), SizeBytes: 777}
	ex := &fakeBackend{stopFn: func(context.Context, string) (string, error) { return ref.String(), nil }}
	next, err := Step(ctx, ex, row)
	if err != nil || !next.WorkspaceVerifiedAt.Valid {
		t.Fatalf("verified result missing timestamp: %v %v", next.WorkspaceVerifiedAt, err)
	}
	if err = repo.ApplyTransition(ctx, "", next); err != nil {
		t.Fatal(err)
	}
	if err = repo.SetDesiredState(ctx, row.ID, DesireRunning); err != nil {
		t.Fatal(err)
	}
	row, err = repo.GetByID(ctx, row.ID)
	if err != nil || row.LifecycleState != StateReviving || row.SleepReason.String != "idle_timeout" || !row.WorkspaceVerifiedAt.Valid {
		t.Fatalf("missing sleep evidence on wake: %v %v", row, err)
	}
	next, err = Step(ctx, ex, row)
	if err != nil {
		t.Fatal(err)
	}
	if err = repo.ApplyTransition(ctx, "", next); err != nil {
		t.Fatal(err)
	}
	row, err = repo.GetByID(ctx, row.ID)
	if err != nil || row.WorkspaceArchiveRef.Valid || row.SleepReason.Valid || !row.WorkspaceVerifiedAt.Valid || row.WorkspaceRunID == owner.RunID {
		t.Fatalf("invalid state after wake: %v %v", row, err)
	}
	if err = repo.SetDesiredState(ctx, row.ID, DesireSleeping); err != nil {
		t.Fatal(err)
	}
	row, err = repo.GetByID(ctx, row.ID)
	if err != nil || row.SleepReason.String != "requested" {
		t.Errorf("missing requested reason, %v", err)
	}
	next, err = Step(ctx, ex, row)
	if err != nil || next.WorkspaceVerifiedAt != row.WorkspaceVerifiedAt {
		t.Error("old run refreshed verification timestamp")
	}
}
