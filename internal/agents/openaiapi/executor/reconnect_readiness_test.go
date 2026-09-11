package executor

import (
	"context"
	"testing"

	"github.com/everstacklabs/everstack/internal/sandbox"
)

type reconnectBackend struct{ *fakeBackend }

func (b *reconnectBackend) Exec(ctx context.Context, owner Ownership, id string, cmd Command) (*sandbox.ExecResult, error) {
	if err := b.VerifyOwnership(ctx, owner, id); err != nil {
		return nil, err
	}
	b.mu.Lock()
	b.commands = append(b.commands, cmd)
	b.mu.Unlock()
	if len(cmd.Argv) == 2 && cmd.Argv[0] == "codex" && cmd.Argv[1] == "--version" {
		return &sandbox.ExecResult{Stdout: "codex-cli " + ExecutorVersion, ExitCode: 0}, nil
	}
	select {
	case <-b.started:
	default:
		close(b.started)
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestReconcileAfterRelinquishRequiresFreshObservation(t *testing.T) {
	owner := Ownership{OrganizationID: "org-1", InstanceID: "inst-1"}
	backend := &reconnectBackend{fakeBackend: newFakeBackend(owner)}
	manager := New(backend)
	req := ReconcileRequest{
		Ownership: owner,
		Environment: Environment{
			SandboxID:             backend.instance.ID,
			LocalSessionID:        "local-reconnect",
			UpstreamEnvironmentID: "env-reconnect",
			Status:                StatusConnected,
		},
		RemoteURL:      "https://api.openai.com/reconnect",
		ExecutorAPIKey: "executor-secret",
	}
	if _, err := manager.Reconcile(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Observe(context.Background(), ObserveRequest{Ownership: owner, LocalSessionID: req.Environment.LocalSessionID, Status: StatusConnected}); err != nil {
		t.Fatal(err)
	}
	if err := manager.Relinquish(context.Background(), owner, req.Environment.LocalSessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Reconcile(context.Background(), req); err != nil {
		t.Fatal(err)
	}

	got, err := manager.Status(context.Background(), owner, req.Environment.LocalSessionID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusPending {
		t.Fatalf("pre-failover observation marked replacement binding %s, want pending", got.Status)
	}

	if _, err = manager.Observe(context.Background(), ObserveRequest{Ownership: owner, LocalSessionID: req.Environment.LocalSessionID, Status: StatusConnected}); err != nil {
		t.Fatal(err)
	}
	got, err = manager.Status(context.Background(), owner, req.Environment.LocalSessionID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusConnected {
		t.Fatalf("post-reconcile observation left replacement binding %s, want connected", got.Status)
	}
	if err := manager.Delete(context.Background(), owner, req.Environment.LocalSessionID); err != nil {
		t.Fatal(err)
	}
}
