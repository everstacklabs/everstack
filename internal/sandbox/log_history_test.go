package sandbox

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"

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

func TestExecHistoryDropsPartialLineFromCappedOutput(t *testing.T) {
	const limit = 8192
	const secret = "hunter2"
	const secretPrefix = "hunt"
	firstLine := strings.Repeat("x", limit-len(secretPrefix)-1)
	stdout, stderr := NewCappedWriter(limit), NewCappedWriter(limit)
	stdout.WriteString(firstLine + "\n" + secret)
	stderr.WriteString(strings.Repeat("y", limit))
	result := &ExecResult{
		Stdout: stdout.String(), Stderr: stderr.String(),
		StdoutTruncated: stdout.Truncated(), StderrTruncated: stderr.Truncated(),
	}
	inst := &Instance{ID: "sbx_a", Config: InstanceConfig{SessionID: "sess-a", TenantID: "owner", EnvVars: map[string]string{"PASSWORD": secret}}}
	store := &loghistory.MemStore{}
	recorder := loghistory.NewRecorder(store, loghistory.Options{})
	t.Cleanup(recorder.Close)
	m := &SandboxManager{}
	m.SetLogHistoryRecorder(recorder)
	req := automationRequest(ExecRequest{MaxOutputBytes: limit}, "owner", "cron", "capped")
	m.recordExecHistory(inst, req, "backup", time.Now(), 1, result, nil)
	recorder.Close()

	lines := make(map[string]bool)
	for _, row := range store.Rows() {
		if strings.Contains(row.Line, secretPrefix) {
			t.Fatal("partial password survived into history")
		}
		lines[row.Line] = true
	}
	if !lines[firstLine] || !lines["[more output not kept]"] || !lines[result.Stderr] {
		t.Fatal("history must retain the complete lines and mark the capped stream")
	}
	if !strings.HasSuffix(result.Stdout, secretPrefix) {
		t.Fatal("history modified the original result")
	}
}

type processWatchTestBackend struct {
	Backend
	polled chan string
}

func (b processWatchTestBackend) Exec(_ context.Context, id string, _ ExecRequest) (*ExecResult, error) {
	b.polled <- id
	return &ExecResult{ExitCode: 1}, nil
}

func TestProcessHistoryWatchCaps(t *testing.T) {
	backend := processWatchTestBackend{polled: make(chan string, 256)}
	m := &SandboxManager{backend: backend, instancesBySandbox: make(map[string]*Instance)}
	rec := loghistory.NewRecorder(&loghistory.MemStore{}, loghistory.Options{})
	t.Cleanup(rec.Close)
	m.SetLogHistoryRecorder(rec)
	watch := func(tenant, id string, count int) {
		t.Helper()
		inst := &Instance{ID: id, Status: StatusRunning, Config: InstanceConfig{TenantID: tenant}}
		m.mu.Lock()
		m.instancesBySandbox[id] = inst
		m.mu.Unlock()
		for i := 0; i < count; i++ {
			m.WatchProcessSessionExec(inst, "test", fmt.Sprintf("/test/%d", i), time.Now(), nil, nil)
		}
	}
	watch("tenant", "sandbox-a", 3) // 2 admitted
	if got := rec.Stats().BlocksDropped; got != 1 {
		t.Errorf("sandbox limit dropped %d watches, want 1", got)
	}
	watch("tenant", "sandbox-b", 2) // 2 admitted
	watch("tenant", "sandbox-c", 1) // tenant full
	if got := rec.Stats().BlocksDropped; got != 2 {
		t.Errorf("tenant limit dropped %d watches cumulatively, want 2", got)
	}
	for i := 0; i < 7; i++ {
		tenant := fmt.Sprintf("tenant-%d", i)
		watch(tenant, tenant+"-a", 2)
		watch(tenant, tenant+"-b", 2)
	}
	watch("another-tenant", "another-sandbox", 1) // global full
	if got := rec.Stats().BlocksDropped; got != 3 {
		t.Fatalf("dropped %d watches, want one each at sandbox, tenant and global limits", got)
	}
}

func TestProcessHistoryWatchStopsOnInstanceChange(t *testing.T) {
	for _, state := range []string{"gone", "stopped", "replaced"} {
		t.Run(state, func(t *testing.T) {
			backend := processWatchTestBackend{polled: make(chan string, 32)}
			inst := &Instance{ID: "sandbox", Status: StatusRunning, Config: InstanceConfig{TenantID: "tenant"}}
			m := &SandboxManager{backend: backend, instancesBySandbox: map[string]*Instance{inst.ID: inst}}
			rec := loghistory.NewRecorder(&loghistory.MemStore{}, loghistory.Options{})
			t.Cleanup(rec.Close)
			m.SetLogHistoryRecorder(rec)
			m.WatchProcessSessionExec(inst, "test", "/test", time.Now(), nil, nil)
			select {
			case <-backend.polled:
			case <-time.After(time.Second):
				t.Fatal("watch never polled")
			}
			m.mu.Lock()
			switch state {
			case "gone":
				delete(m.instancesBySandbox, inst.ID)
			case "stopped":
				inst.Status = StatusStopped
			case "replaced":
				replacement := *inst
				m.instancesBySandbox[inst.ID] = &replacement
			}
			m.mu.Unlock()
			deadline := time.NewTimer(2 * time.Second)
			defer deadline.Stop()
			for rec.Stats().BlocksDropped == 0 {
				select {
				case <-backend.polled:
					t.Fatal("watch polled again after sandbox changed")
				case <-deadline.C:
					t.Fatal("watch was not released")
				case <-time.After(10 * time.Millisecond):
				}
			}
		})
	}
}

func TestProcessHistoryWatchDatabaseFallback(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	m := &SandboxManager{db: sqlx.NewDb(db, "sqlmock"), instancesBySandbox: make(map[string]*Instance)}
	now := time.Now()
	inst := &Instance{
		ID: "sandbox", ContainerID: "container", CreatedAt: now, BillingStartedAt: now,
		Status: StatusRunning, Config: InstanceConfig{TenantID: "tenant"},
	}
	active := m.processWatchTarget(inst)
	ctx := context.Background()
	const query = `FROM sandbox_instances WHERE id = \$1 AND tenant_id = \$2 AND destroyed_at IS NULL AND status = 'running'`
	rows := func() *sqlmock.Rows {
		return sqlmock.NewRows([]string{"created_at", "billing_started_at", "container_id"})
	}
	mock.ExpectQuery(query).WithArgs("sandbox", "tenant").WillReturnRows(rows().AddRow(now, now, "container"))
	if !active(ctx) {
		t.Fatal("watch rejected the original running allocation during cache restoration")
	}
	mock.ExpectQuery(query).WithArgs("sandbox", "tenant").WillReturnRows(rows().AddRow(now, now.Add(time.Minute), "container"))
	if active(ctx) {
		t.Fatal("watch followed a restarted allocation")
	}
	mock.ExpectQuery(query).WithArgs("sandbox", "tenant").WillReturnRows(rows())
	if active(ctx) {
		t.Fatal("watch accepted a missing or stopped allocation")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
