package apps

import (
	"container/list"
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/loghistory"
	"github.com/google/uuid"
)

func journalLine(cursor string, us int64, priority, message string) string {
	return fmt.Sprintf(`{"__CURSOR":%q,"__REALTIME_TIMESTAMP":"%d","PRIORITY":%q,"MESSAGE":%s,"_BOOT_ID":"b"}`, cursor, us, priority, message)
}

func journalOutput(batch, newest string) string {
	enc := base64.StdEncoding.EncodeToString
	return enc([]byte(batch)) + "\n" + enc([]byte(newest))
}

func TestParseJournalOutput(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	us := now.UnixMicro()
	batch := strings.Join([]string{
		journalLine("s=1;i=1", us, "6", `"listening on :3000"`),
		journalLine("s=1;i=2", us+1, "3", `"boom"`),
		journalLine("s=1;i=3", us+2, "4", `[104,105,255]`),
		journalLine("s=1;i=4", us+3, "", `null`),
		journalLine("bad cursor; rm -rf /", us+4, "6", `"ignored"`),
		`-- No entries --`,
		journalLine("s=1;i=5", us+5, "0", `"emerg"`),
	}, "\n") + "\n"
	entries, tail, cut := parseJournalOutput(journalOutput(batch, journalLine("s=1;i=9", us+9, "6", `"newest"`)+"\n"))
	if cut {
		t.Fatal("complete output reported as cut")
	}
	if tail != "s=1;i=9" {
		t.Fatalf("tail = %q", tail)
	}
	want := []struct{ cursor, stream, text string }{
		{"s=1;i=1", loghistory.StreamStdout, "listening on :3000"},
		{"s=1;i=2", loghistory.StreamStderr, "boom"},
		{"s=1;i=3", loghistory.StreamStdout, "hi�"},
		{"s=1;i=4", loghistory.StreamStdout, "[message not kept]"},
		{"s=1;i=5", loghistory.StreamStderr, "emerg"},
	}
	if len(entries) != len(want) {
		t.Fatalf("got %d entries: %+v", len(entries), entries)
	}
	for i, w := range want {
		e := entries[i]
		if e.cursor != w.cursor || e.stream != w.stream || e.text != w.text {
			t.Fatalf("entry %d = %+v, want %+v", i, e, w)
		}
	}
	if !entries[0].at.Equal(now) {
		t.Fatalf("time = %v, want %v", entries[0].at, now)
	}
}

func TestParseJournalOutputDropsCutLine(t *testing.T) {
	full := journalLine("s=1;i=1", 1, "6", `"one"`) + "\n"
	partial := journalLine("s=1;i=2", 2, "6", `"two"`)
	entries, tail, cut := parseJournalOutput(journalOutput(full+partial[:len(partial)/2], ""))
	if !cut || len(entries) != 1 || entries[0].cursor != "s=1;i=1" || tail != "" {
		t.Fatalf("entries=%+v tail=%q cut=%v", entries, tail, cut)
	}
	if entries, _, _ := parseJournalOutput("not base64!\n"); entries != nil {
		t.Fatalf("garbage parsed: %+v", entries)
	}
}

func entriesN(n int, size int, start time.Time) []journalEntry {
	out := make([]journalEntry, n)
	for i := range out {
		out[i] = journalEntry{cursor: fmt.Sprintf("s=1;i=%d", i+1), at: start.Add(time.Duration(i) * time.Millisecond), stream: loghistory.StreamStdout, text: strings.Repeat("x", size)}
	}
	return out
}

func TestJournalApplyAdvancesCursor(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	st, budget := &journalState{}, &minuteBudget{}
	lines := st.apply(entriesN(3, 10, now.Add(-time.Second)), "s=1;i=99", false, budget, now)
	if len(lines) != 3 || st.cursor != "s=1;i=3" || st.dropping {
		t.Fatalf("lines=%d cursor=%q dropping=%v", len(lines), st.cursor, st.dropping)
	}
	// Nothing new: the cursor stays.
	if lines := st.apply(nil, "s=1;i=3", false, budget, now.Add(5*time.Second)); len(lines) != 0 || st.cursor != "s=1;i=3" {
		t.Fatalf("empty poll moved state: %d lines, cursor %q", len(lines), st.cursor)
	}
	for i := 1; i < len(lines); i++ {
		if !lines[i].At.After(lines[i-1].At) {
			t.Fatalf("times out of order: %v", lines)
		}
	}
}

func TestJournalApplyTruncatesOncePerRun(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	st, budget := &journalState{}, &minuteBudget{}
	lines := st.apply(entriesN(journalPollLines+1, 1, now), "s=1;i=999", false, budget, now)
	if len(lines) != journalPollLines+1 || lines[journalPollLines].Text != journalTruncated || lines[journalPollLines].Stream != loghistory.StreamSystem {
		t.Fatalf("want %d lines and a marker, got %d (last %+v)", journalPollLines, len(lines), lines[len(lines)-1])
	}
	if st.cursor != "s=1;i=999" || !st.dropping {
		t.Fatalf("over the cap the cursor must jump to the newest entry: %q dropping=%v", st.cursor, st.dropping)
	}
	// Still over a cap on the next poll (cut by bytes): no second marker.
	lines = st.apply(entriesN(2, 1, now), "s=1;i=2000", true, budget, now.Add(time.Second))
	for _, l := range lines {
		if l.Text == journalTruncated {
			t.Fatal("marker repeated within one run of dropped output")
		}
	}
	// A clean poll ends the run.
	st.apply(entriesN(1, 1, now), "", false, budget, now.Add(2*time.Second))
	if st.dropping {
		t.Fatal("clean poll did not end the dropped run")
	}
}

func TestJournalApplyPollBytes(t *testing.T) {
	now := time.Now()
	st, budget := &journalState{}, &minuteBudget{}
	lines := st.apply(entriesN(4, journalPollBytes/3, now), "s=1;i=9", false, budget, now)
	if len(lines) != 4 || lines[3].Text != journalTruncated {
		t.Fatalf("want 3 lines within the poll byte cap and a marker, got %d", len(lines))
	}
}

func TestJournalMinuteBudget(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	st, budget := &journalState{}, &minuteBudget{}
	total := 0
	for i := 0; i < 10; i++ {
		for _, l := range st.apply(entriesN(journalPollLines, 1, now), "s=1;i=1", false, budget, now) {
			if l.Stream != loghistory.StreamSystem {
				total++
			}
		}
	}
	if total != journalMinuteLines {
		t.Fatalf("kept %d lines in one minute, want %d", total, journalMinuteLines)
	}
	// Half a minute later, half the budget is back.
	got := 0
	for i := 0; i < 5; i++ {
		got += len(st.apply(entriesN(journalPollLines, 1, now), "", false, budget, now.Add(30*time.Second)))
	}
	if got < journalMinuteLines/2 || got > journalMinuteLines/2+1 {
		t.Fatalf("refill kept %d lines, want about %d", got, journalMinuteLines/2)
	}
}

func TestJournalClampsGuestTimes(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	st := &journalState{}
	future := st.clamp(now.Add(48*time.Hour), now)
	if !future.Equal(now) {
		t.Fatalf("future time kept: %v", future)
	}
	// Order wins over the guest's clock: nothing before the previous line.
	if next := st.clamp(now.Add(-time.Hour), now.Add(time.Second)); !next.After(future) {
		t.Fatalf("times did not stay in order: %v after %v", next, future)
	}
	fresh := &journalState{}
	past := fresh.clamp(now.Add(-24*time.Hour), now)
	if !past.Equal(now.Add(-journalMaxLag)) {
		t.Fatalf("past time = %v, want the lag floor", past)
	}
	if zero := fresh.clamp(time.Time{}, now); !zero.Equal(now) {
		t.Fatalf("missing time = %v, want now", zero)
	}
}

func TestJournalCommand(t *testing.T) {
	unit, ok := releaseUnit("0b4f1d4c-3e1a-4a9b-9a51-7f7a3c2d1e0f")
	if !ok || unit != "evs-release-0b4f1d4c-3e1a-4a9b-9a51-7f7a3c2d1e0f.service" {
		t.Fatalf("unit = %q", unit)
	}
	if _, ok := releaseUnit("x; reboot"); ok {
		t.Fatal("non-uuid release key accepted")
	}
	cmd := journalCommand(unit, "s=1;i=2")
	if cmd[0] != "sh" || cmd[2] != journalScript || cmd[4] != unit || cmd[5] != "s=1;i=2" {
		t.Fatalf("command = %q", cmd)
	}
	if cmd := journalCommand(unit, `"; reboot; "`); cmd[5] != "" {
		t.Fatalf("invalid cursor passed through: %q", cmd[5])
	}
}

type fakeHistory struct {
	lines []loghistory.LineBatch
	read  func(sandbox.ExecRequest) (*sandbox.ExecResult, error)
}

func (*fakeHistory) LogHistoryEnabled() bool { return true }
func (h *fakeHistory) ObserveExec(_ context.Context, _, _ string, req sandbox.ExecRequest) (*sandbox.ExecResult, error) {
	return h.read(req)
}
func (h *fakeHistory) RecordSandboxLines(_ context.Context, _, _ string, batch loghistory.LineBatch) {
	h.lines = append(h.lines, batch)
}

func TestRecordUnitTail(t *testing.T) {
	now := time.Now()
	h := &fakeHistory{read: func(req sandbox.ExecRequest) (*sandbox.ExecResult, error) {
		if req.Command[5] != "" {
			return nil, fmt.Errorf("tail read must use the reseed window, got cursor %q", req.Command[5])
		}
		return &sandbox.ExecResult{Stdout: journalOutput(journalLine("s=1;i=1", now.UnixMicro(), "3", `"Error: Cannot find module 'express'"`)+"\n", "")}, nil
	}}
	s := &Service{History: h}
	s.recordUnitTail(context.Background(), job{Tenant: "tenant", Key: uuid.NewString()}, "sbx_1")
	if len(h.lines) != 1 || len(h.lines[0].Lines) != 1 || h.lines[0].Lines[0].Stream != loghistory.StreamStderr || h.lines[0].Source != loghistory.SourceApp {
		t.Fatalf("lines = %+v", h.lines)
	}
}

func TestJournalFollowerKeepsCursorAcrossPolls(t *testing.T) {
	now := time.Now()
	h := &fakeHistory{read: func(req sandbox.ExecRequest) (*sandbox.ExecResult, error) {
		cursor := req.Command[5]
		switch cursor {
		case "":
			return &sandbox.ExecResult{Stdout: journalOutput(journalLine("s=1;i=1", now.UnixMicro(), "6", `"ready"`)+"\n", "")}, nil
		case "s=1;i=1":
			return &sandbox.ExecResult{Stdout: journalOutput(journalLine("s=1;i=2", now.UnixMicro(), "6", `"request handled"`)+"\n", "")}, nil
		default:
			return nil, fmt.Errorf("unexpected cursor %q", cursor)
		}
	}}
	f := &journalFollower{s: &Service{History: h}, watches: map[string]*list.Element{}}
	target := followTarget{Tenant: "t", Sandbox: "sbx_1", Release: "0b4f1d4c-3e1a-4a9b-9a51-7f7a3c2d1e0f", Run: "run"}
	f.pollOne(t.Context(), f.watch(target))
	f.pollOne(t.Context(), f.watch(target))
	if len(h.lines) != 2 || h.lines[0].Lines[0].Text != "ready" || h.lines[1].Lines[0].Text != "request handled" {
		t.Fatalf("lines = %+v", h.lines)
	}
}

func TestPGJournalFollowTargetsAndLead(t *testing.T) {
	s, _ := setup(t)
	ctx := t.Context()
	if _, err := s.Deploy(ctx, "t", "main", deployment()); err != nil {
		t.Fatal(err)
	}
	live := cycle(t, s)
	targets, err := s.followTargets(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 1 || targets[0].Sandbox != "main" || targets[0].Release != live.Active || targets[0].Tenant != "t" || targets[0].Run == "" {
		t.Fatalf("targets = %+v", targets)
	}
	if targets, err = s.followTargets(ctx, "main"); err != nil || len(targets) != 0 {
		t.Fatalf("journal target page repeated: %+v %v", targets, err)
	}
	s.CanaryTenant = "x"
	if targets, err = s.followTargets(ctx, ""); err != nil || len(targets) != 0 {
		t.Fatalf("canary scope ignored: %+v %v", targets, err)
	}
	s.CanaryTenant = ""
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET lifecycle_state='stopped' WHERE id='main'`)
	if targets, err = s.followTargets(ctx, ""); err != nil || len(targets) != 0 {
		t.Fatalf("stopped sandbox still followed: %+v %v", targets, err)
	}

	first := s.keepLead(ctx, nil, journalFollowLock)
	if first == nil {
		t.Fatal("no leader")
	}
	if second := s.keepLead(ctx, nil, journalFollowLock); second != nil {
		releaseLead(second, journalFollowLock)
		t.Fatal("two leaders")
	}
	if again := s.keepLead(ctx, first, journalFollowLock); again != first {
		t.Fatal("leader lost its lead on a healthy connection")
	}
	releaseLead(first, journalFollowLock)
	next := s.keepLead(ctx, nil, journalFollowLock)
	if next == nil {
		t.Fatal("lead not released")
	}
	releaseLead(next, journalFollowLock)
}
