package v1

import (
	"database/sql"
	"testing"
	"time"

	agentsquery "github.com/everstacklabs/everstack/internal/query/handlers/agents"
	"github.com/everstacklabs/everstack/internal/sandbox"
)

func TestSandboxReadModelIsStalePending(t *testing.T) {
	oldPending := &agentsquery.SandboxInstanceReadModel{
		Status:    string(sandbox.StatusPending),
		CreatedAt: time.Now().Add(-11 * time.Minute).Format(time.RFC3339Nano),
		LifecycleState: sql.NullString{
			Valid:  true,
			String: "pending",
		},
	}
	if !sandboxReadModelIsStalePending(oldPending, 10*time.Minute) {
		t.Fatal("expected old pending sandbox row to be stale")
	}

	recentPending := &agentsquery.SandboxInstanceReadModel{
		Status:    string(sandbox.StatusPending),
		CreatedAt: time.Now().Add(-2 * time.Minute).Format(time.RFC3339Nano),
	}
	if sandboxReadModelIsStalePending(recentPending, 10*time.Minute) {
		t.Fatal("expected recent pending sandbox row to remain in-flight")
	}

	oldReviving := &agentsquery.SandboxInstanceReadModel{
		Status:    string(sandbox.StatusPending),
		CreatedAt: time.Now().Add(-11 * time.Minute).Format(time.RFC3339Nano),
		LifecycleState: sql.NullString{
			Valid:  true,
			String: sandbox.LifecycleReviving,
		},
	}
	if sandboxReadModelIsStalePending(oldReviving, 10*time.Minute) {
		t.Fatal("expected non-create lifecycle states to be left alone")
	}
}
