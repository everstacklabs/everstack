package sandbox

import (
	"context"
	"testing"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/sandbox/loghistory"
)

type historyTestBackend struct {
	Backend
}

func (historyTestBackend) Exec(_ context.Context, _ string, req ExecRequest) (*ExecResult, error) {
	return &ExecResult{Stdout: req.Command[0], Stderr: "password=1234", ExitCode: 8}, nil
}

func TestManagerCapturesLogHistory(t *testing.T) {
	inst := &Instance{ID: "sbx_a", Config: InstanceConfig{SessionID: "sess-a", TenantID: "owner"}}
	m := &SandboxManager{
		backend:            historyTestBackend{},
		instances:          map[string]*Instance{inst.Config.SessionID: inst},
		instancesBySandbox: map[string]*Instance{inst.ID: inst},
	}
	store := &loghistory.MemStore{}
	recorder := loghistory.NewRecorder(store, loghistory.Options{})
	t.Cleanup(recorder.Close)
	m.SetLogHistoryRecorder(recorder)
	ctx := contextkeys.WithTenantID(context.Background(), "caller")
	for _, cmd := range []struct {
		name   string
		exec   func(context.Context, string, ExecRequest) (*ExecResult, error)
		id     string
		silent bool
	}{
		{"by-session", m.Exec, inst.Config.SessionID, false},
		{"by-id", m.ExecBySandboxID, inst.ID, false},
		{"silent-session", m.Exec, inst.Config.SessionID, true},
		{"silent-id", m.ExecBySandboxID, inst.ID, true},
	} {
		if _, err := cmd.exec(ctx, cmd.id, ExecRequest{Command: []string{cmd.name}, SilentLog: cmd.silent}); err != nil {
			t.Fatal(err)
		}
	}
	m.recordEvent(inst.ID, inst.Config.SessionID, inst.Config.TenantID, EventReady, "Sandbox ready", nil, nil, "")
	recorder.Close()

	rows := store.Rows()
	if len(rows) != 9 {
		t.Fatalf("got %d rows, want two 4-row exec blocks and one lifecycle row", len(rows))
	}
	lines := make(map[string]int)
	for _, row := range rows {
		if row.TenantID != "owner" || row.SandboxID != inst.ID || row.SessionID != inst.Config.SessionID {
			t.Fatalf("row has wrong identity: %+v", row)
		}
		lines[row.Line]++
	}
	if lines["by-session"] != 1 || lines["by-id"] != 1 ||
		lines["password="+loghistory.Redacted] != 2 || lines["Sandbox ready"] != 1 {
		t.Fatalf("unexpected history lines: %v", lines)
	}
}
