package sandbox

import (
	"context"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox/loghistory"
)

func TestProcessLogReaderIncremental(t *testing.T) {
	r := &processLogReader{}
	if got := r.feed([]byte("hel")); got != "" {
		t.Fatalf("partial line emitted early: %q", got)
	}
	if got := r.feed([]byte("lo\nwor")); got != "hello\n" {
		t.Fatalf("got %q, want the finished line", got)
	}
	if got := r.feed([]byte("ld\r\n\nnext")); got != "world\n\n" {
		t.Fatalf("got %q, want world and an empty line", got)
	}
	if r.offset != int64(len("hello\nworld\r\n\nnext")) {
		t.Fatalf("offset = %d", r.offset)
	}
	if got := r.finish(); got != "next\n" {
		t.Fatalf("finish = %q, want the unfinished last line", got)
	}
}

func TestProcessLogReaderRedactsAcrossReads(t *testing.T) {
	r := &processLogReader{}
	out := r.feed([]byte("-----BEGIN " + "PRIVATE KEY-----\nMIIEvQIBADAN"))
	out += r.feed([]byte("BgkqhkiG9w0BAQEFAASC\n-----END PRIVATE KEY-----\nafter\n"))
	if strings.Contains(out, "MIIE") {
		t.Fatalf("key body kept across reads: %q", out)
	}
	if !strings.HasSuffix(out, "after\n") {
		t.Fatalf("lines after the key lost: %q", out)
	}
}

func TestProcessLogReaderCutsLongLines(t *testing.T) {
	r := &processLogReader{}
	long := strings.Repeat("a", processLogLineMax+10)
	out := r.feed([]byte(long))
	if out != "[long line not kept]\n" {
		t.Fatalf("partial line was retained: %q", out)
	}
	// The rest of that line is skipped, so a split value never becomes a
	// line of its own.
	if got := r.feed([]byte("tail-of-the-long-line\nnext\n")); got != "next\n" {
		t.Fatalf("got %q, want only the next line", got)
	}
}

func TestProcessLogReaderTotalCap(t *testing.T) {
	r := &processLogReader{}
	line := strings.Repeat("x", 1023) + "\n"
	var out strings.Builder
	for i := 0; i < 300 && !r.done(); i++ {
		out.WriteString(r.feed([]byte(line)))
	}
	if !r.done() {
		t.Fatal("cap never reached")
	}
	kept := out.String()
	if !strings.HasSuffix(kept, processLogOmitted+"\n") || strings.Count(kept, processLogOmitted) != 1 {
		t.Fatalf("want one trailing marker, got %q", kept[len(kept)-64:])
	}
	if strings.Count(kept, "\n")-1 != processHistoryReadLimit/1024 {
		t.Fatalf("kept %d lines", strings.Count(kept, "\n")-1)
	}
	if got := r.feed([]byte(line)) + r.finish(); got != "" {
		t.Fatalf("kept output after the cap: %q", got)
	}
}

// processGuest stands in for the guest: a log that grows between polls and an
// exit marker that appears at the end.
type processGuest struct {
	Backend
	mu    sync.Mutex
	log   []string // appended one entry per poll
	polls int
	exit  string
}

func (g *processGuest) Exec(_ context.Context, _ string, req ExecRequest) (*ExecResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(req.Command) < 3 || req.Command[0] != "sh" || !req.SilentLog {
		return nil, errors.New("unexpected command")
	}
	args := req.Command[4:]
	logText := strings.Join(g.log[:min(g.polls, len(g.log))], "")
	read := func(fromArg, sizeArg string) string {
		from, _ := strconv.Atoi(fromArg)
		size, _ := strconv.Atoi(sizeArg)
		data := logText[min(from-1, len(logText)):]
		if len(data) > size {
			data = data[:size]
		}
		return base64.StdEncoding.EncodeToString([]byte(data))
	}
	if req.Command[2] == processPollScript {
		g.polls++
		logText = strings.Join(g.log[:min(g.polls, len(g.log))], "")
		exit := ""
		if g.polls > len(g.log) {
			exit = g.exit
		}
		chunk := ""
		if args[3] != "0" {
			chunk = read(args[1], args[3])
		}
		return &ExecResult{Stdout: exit + "\n" + chunk}, nil
	}
	if req.Command[2] == processChunkScript {
		return &ExecResult{Stdout: read(args[0], args[2])}, nil
	}
	return nil, errors.New("unexpected script")
}

func TestProcessHistoryRecordsWhileRunning(t *testing.T) {
	fast, busy, idle := processPollFast, processPollBusy, processPollIdle
	processPollFast, processPollBusy, processPollIdle = time.Millisecond, 5*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { processPollFast, processPollBusy, processPollIdle = fast, busy, idle })
	guest := &processGuest{log: []string{"starting\npart", "ial\n", "", "done\n"}, exit: "3\n"}
	inst := &Instance{ID: "sbx_p", Status: StatusRunning, Config: InstanceConfig{TenantID: "owner", SessionID: "sess"}}
	m := &SandboxManager{backend: guest, instancesBySandbox: map[string]*Instance{inst.ID: inst}}
	store := &loghistory.MemStore{}
	rec := loghistory.NewRecorder(store, loghistory.Options{FlushInterval: 10 * time.Millisecond})
	t.Cleanup(rec.Close)
	m.SetLogHistoryRecorder(rec)

	m.WatchProcessSessionExec(inst, "npm run build", "/s/cmd", time.Now(), nil, nil)
	deadline := time.Now().Add(10 * time.Second)
	for {
		var exit bool
		for _, row := range store.Rows() {
			exit = exit || row.Stream == loghistory.StreamExit
		}
		if exit {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no exit row; rows: %+v", store.Rows())
		}
		time.Sleep(20 * time.Millisecond)
	}
	rec.Close()

	rows := store.Rows()
	var lines []string
	blocks := map[string]bool{}
	for _, row := range rows {
		if row.TenantID != "owner" || row.SandboxID != inst.ID || row.Source != loghistory.SourceProcess {
			t.Fatalf("row scope wrong: %+v", row)
		}
		blocks[row.BlockID] = true
		lines = append(lines, row.Stream+":"+row.Line)
	}
	if len(blocks) != 1 {
		t.Fatalf("want one block across parts, got %d", len(blocks))
	}
	got := strings.Join(sortedBySeq(rows), "|")
	want := "system:$ npm run build|stdout:starting|stdout:partial|stdout:done|exit:"
	if !strings.HasPrefix(got, want) || !strings.Contains(got, "exit_code=3") {
		t.Fatalf("rows = %s, want prefix %s and exit_code=3", got, want)
	}
	// Output was recorded before the command exited.
	firstPart := map[string]bool{}
	for _, row := range rows {
		if row.Seq>>16 == 0 {
			firstPart[row.Line] = true
		}
	}
	if !firstPart["starting"] {
		t.Fatalf("first part did not carry the first output line: %v", lines)
	}
}

func sortedBySeq(rows []loghistory.Row) []string {
	sorted := append([]loghistory.Row(nil), rows...)
	for i := range sorted {
		for j := i + 1; j < len(sorted); j++ {
			if sorted[j].Seq < sorted[i].Seq {
				sorted[i], sorted[j] = sorted[j], sorted[i]
			}
		}
	}
	out := make([]string, len(sorted))
	for i, row := range sorted {
		out[i] = row.Stream + ":" + row.Line
	}
	return out
}

func TestSynchronousProcessHistoryStreamsAndRecordsTimeout(t *testing.T) {
	guest := &processGuest{log: []string{"still running in production with configured-value42\n"}}
	inst := &Instance{ID: "sbx_p", Status: StatusRunning, Config: InstanceConfig{TenantID: "owner"}}
	m := &SandboxManager{backend: guest, instancesBySandbox: map[string]*Instance{inst.ID: inst}}
	store := &loghistory.MemStore{}
	rec := loghistory.NewRecorder(store, loghistory.Options{FlushInterval: 10 * time.Millisecond})
	t.Cleanup(rec.Close)
	m.SetLogHistoryRecorder(rec)

	completed := make(chan *ExecResult, 1)
	env := map[string]string{"OPTION": "configured-value42", "NODE_ENV": "production"}
	if !m.WatchProcessSessionExec(inst, "wait", "/s/cmd", time.Now(), env, completed) {
		t.Fatal("did not admit watcher")
	}
	waitForLine := func(want string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			for _, row := range store.Rows() {
				if strings.Contains(row.Line, want) {
					return
				}
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("did not record %q: %v", want, store.Rows())
	}
	waitForLine("still running in production with [REDACTED]")
	completed <- &ExecResult{ExitCode: -1, TimedOut: true}
	waitForLine("timed_out=true")
}

func TestAutomationLabel(t *testing.T) {
	for _, tc := range []struct{ kind, name, want string }{
		{"cron", "nightly", "cron nightly"},
		{"webhook", "  deploy [prod]\nnow ", "webhook deploy prod now"},
		{"cron", "]]", "cron"},
		{"cron", strings.Repeat("é", 80), "cron " + strings.Repeat("é", 64)},
	} {
		if got := AutomationLabel(tc.kind, tc.name); got != tc.want {
			t.Errorf("AutomationLabel(%q, %q) = %q, want %q", tc.kind, tc.name, got, tc.want)
		}
	}
}

func TestAutomationExecAttribution(t *testing.T) {
	inst := &Instance{ID: "sbx_new", Config: InstanceConfig{SessionID: "sess", TenantID: "owner"}}
	m := &SandboxManager{
		backend:            historyTestBackend{},
		instances:          map[string]*Instance{inst.Config.SessionID: inst},
		instancesBySandbox: map[string]*Instance{inst.ID: inst},
	}
	store := &loghistory.MemStore{}
	rec := loghistory.NewRecorder(store, loghistory.Options{})
	t.Cleanup(rec.Close)
	m.SetLogHistoryRecorder(rec)
	req := automationRequest(ExecRequest{Command: []string{"sh", "-c", "backup"}}, "owner", "cron", "nightly")
	if _, err := m.Exec(t.Context(), "missing", req); !errors.Is(err, ErrSandboxNotRunning) {
		t.Fatalf("missing sandbox for automation exec returned %v, want ErrSandboxNotRunning", err)
	}
	foreign := req
	foreign.automationTenant = "other"
	if _, err := m.Exec(t.Context(), inst.Config.SessionID, foreign); !errors.Is(err, ErrSessionOwnedElsewhere) {
		t.Fatalf("foreign automation exec returned %v", err)
	}
	if _, err := m.Exec(context.Background(), inst.Config.SessionID, req); err != nil {
		t.Fatal(err)
	}
	rec.Close()
	rows := store.Rows()
	if len(rows) == 0 {
		t.Fatal("no rows")
	}
	for _, row := range rows {
		if row.Source != loghistory.SourceAutomation || row.Command != "[cron nightly] sh -c backup" {
			t.Fatalf("row not attributed: %+v", row)
		}
		if row.SandboxID != inst.ID || row.TenantID != "owner" {
			t.Fatalf("row scope wrong: %+v", row)
		}
	}

	plain := execHistoryBlock(inst, ExecRequest{}, "ls", time.Now(), 1, &ExecResult{}, nil)
	if plain.Source != "" || plain.Command != "ls" {
		t.Fatalf("plain exec attributed: %+v", plain)
	}
}

func TestCronSkippedHistory(t *testing.T) {
	inst := &Instance{ID: "sbx_a", Config: InstanceConfig{TenantID: "owner", SessionID: "sess"}}
	m := &SandboxManager{instancesBySandbox: map[string]*Instance{inst.ID: inst}}
	store := &loghistory.MemStore{}
	rec := loghistory.NewRecorder(store, loghistory.Options{})
	t.Cleanup(rec.Close)
	m.SetLogHistoryRecorder(rec)
	m.recordCronSkipped(SandboxCron{TenantID: "other", SandboxID: inst.ID, Name: "foreign"}, "instance is paused")
	m.recordCronSkipped(SandboxCron{TenantID: "owner", SandboxID: inst.ID, Name: "nightly"}, "instance is paused")
	rec.Close()
	rows := store.Rows()
	if len(rows) != 1 || rows[0].Source != loghistory.SourceAutomation || rows[0].TenantID != "owner" ||
		rows[0].SandboxID != inst.ID || rows[0].Line != "Cron 'nightly' skipped: instance is paused" {
		t.Fatalf("rows = %+v", rows)
	}
}

func TestRecordSandboxLinesTakesScopeFromInstance(t *testing.T) {
	inst := &Instance{ID: "sbx_app", Status: StatusRunning, Config: InstanceConfig{SessionID: "sess", TenantID: "owner", EnvVars: map[string]string{"CUSTOM": "sensitive-value42"}}}
	m := &SandboxManager{instancesBySandbox: map[string]*Instance{inst.ID: inst}}
	store := &loghistory.MemStore{}
	rec := loghistory.NewRecorder(store, loghistory.Options{})
	t.Cleanup(rec.Close)
	m.SetLogHistoryRecorder(rec)
	ctx := context.Background()
	m.RecordSandboxLines(ctx, "owner", inst.ID, loghistory.LineBatch{
		TenantID: "forged", SandboxID: "forged", Source: loghistory.SourceApp,
		Lines: []loghistory.OutputLine{{At: time.Now(), Stream: loghistory.StreamStdout, Text: "hi sensitive-value42"}},
	})
	m.RecordSandboxLines(ctx, "other", inst.ID, loghistory.LineBatch{
		Source: loghistory.SourceApp, Lines: []loghistory.OutputLine{{Text: "nope"}},
	})
	rec.Close()
	rows := store.Rows()
	if len(rows) != 1 || rows[0].Line != "hi [REDACTED]" {
		t.Fatalf("got %d rows: %+v", len(rows), rows)
	}
	for _, row := range rows {
		if row.TenantID != "owner" || row.SandboxID != inst.ID || row.SessionID != "sess" || row.Source != loghistory.SourceApp {
			t.Fatalf("row scope wrong: %+v", row)
		}
	}
	if rec.Stats().BlocksDropped != 1 {
		t.Fatalf("foreign tenant not counted as dropped: %+v", rec.Stats())
	}
}
