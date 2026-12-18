package apps

import (
	"bytes"
	"container/list"
	"context"
	"database/sql/driver"
	"encoding/base64"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/loghistory"
)

// History is what the controller needs from the sandbox log history. The
// sandbox manager implements it; tenant and sandbox for every record come
// from its instance record, never from here or from the guest.
type History interface {
	LogHistoryEnabled() bool
	// ObserveExec runs a silent read that does not count as activity.
	ObserveExec(ctx context.Context, tenantID, sandboxID string, req sandbox.ExecRequest) (*sandbox.ExecResult, error)
	RecordSandboxLines(ctx context.Context, tenantID, sandboxID string, batch loghistory.LineBatch)
}

// Journal following. A running release is a systemd unit in the guest whose
// output goes to the guest journal. One gateway replica, the holder of a
// session advisory lock, polls each running target's unit every few
// seconds and records new lines as source app.
//
// Cursors live in the leader's memory. A new leader (failover or restart)
// starts each unit from the last journalFollowReseed of output, at most
// journalPollLines lines: a small, bounded overlap or gap at the seam.
const (
	journalFollowLock   = "sandbox_app_journal_follower"
	journalPollInterval = 5 * time.Second
	journalPollTimeout  = 5 * time.Second
	journalFollowReseed = "-90s"
	journalParallel     = 8
	journalPageSize     = 64
	journalTrackedLimit = 4096

	// Per poll and per sandbox per minute. The minute budget stays well
	// under the recorder's per-sandbox budget so a chatty app cannot starve
	// exec history.
	journalPollLines   = 300
	journalPollBytes   = 256 << 10
	journalMinuteLines = 1500
	journalMinuteBytes = 768 << 10
	// The batch and cursor must fit under the guest agent’s 1 MiB output
	// limit after base64 encoding, even on backends that ignore MaxOutputBytes.
	journalReadBytes       = 512 << 10
	journalCursorReadBytes = 4096
	// Guest timestamps are clamped to this window before now.
	journalMaxLag = 2 * time.Minute

	journalTruncated = "some app output was not kept: app log limit reached"
)

// journalScript prints up to $3 journal entries of unit $1 after cursor $2
// (or from the reseed window when $2 is empty), then a newline, then the
// unit's newest cursor. The batch and cursor are capped at $4 and $5 bytes,
// respectively, and base64 encoded:
// a byte cap can end inside a character, and the agent's output fields are
// strings. Unit and cursor are positional arguments, never script text.
const journalScript = `if [ -n "$2" ]; then from="--after-cursor=$2"; else from="--since=` + journalFollowReseed + `"; fi
journalctl -q -a -o json --output-fields=MESSAGE,PRIORITY --no-pager "$from" "_SYSTEMD_UNIT=$1" _TRANSPORT=stdout 2>/dev/null | head -n "$3" | head -c "$4" | base64 -w0
echo
journalctl -q -o json --output-fields=__CURSOR --no-pager -n 1 "_SYSTEMD_UNIT=$1" _TRANSPORT=stdout 2>/dev/null | head -c "$5" | base64 -w0`

var journalCursorPattern = regexp.MustCompile(`^[A-Za-z0-9=;_-]{1,512}$`)

func releaseUnit(key string) (string, bool) {
	if _, err := uuid.Parse(key); err != nil {
		return "", false
	}
	return "evs-release-" + key + ".service", true
}

func journalCommand(unit, cursor string) []string {
	if !journalCursorPattern.MatchString(cursor) {
		cursor = ""
	}
	return []string{"sh", "-c", journalScript, "sh", unit, cursor,
		strconv.Itoa(journalPollLines + 1), strconv.Itoa(journalReadBytes), strconv.Itoa(journalCursorReadBytes)}
}

type journalEntry struct {
	cursor string
	at     time.Time
	stream string
	text   string
}

// parseJournalOutput reads journalScript's output. It returns the entries
// that parsed in full, the newest entry's cursor, and whether the read was
// cut by the byte cap. A line cut by the cap is dropped, never half read.
func parseJournalOutput(stdout string) (entries []journalEntry, tail string, cut bool) {
	head, newest, _ := strings.Cut(stdout, "\n")
	batch, err := base64.StdEncoding.DecodeString(strings.TrimSpace(head))
	if err != nil {
		return nil, "", false
	}
	if len(batch) > 0 && batch[len(batch)-1] != '\n' {
		cut = true
		if i := bytes.LastIndexByte(batch, '\n'); i >= 0 {
			batch = batch[:i+1]
		} else {
			batch = nil
		}
	}
	for _, line := range bytes.Split(batch, []byte("\n")) {
		if e, ok := parseJournalEntry(line); ok {
			entries = append(entries, e)
		}
	}
	if raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(newest)); err == nil {
		line, _, _ := bytes.Cut(raw, []byte("\n"))
		if e, ok := parseJournalEntry(line); ok {
			tail = e.cursor
		}
	}
	return entries, tail, cut
}

// parseJournalEntry reads one `journalctl -o json` line. MESSAGE can be a
// string, an array of bytes (binary or invalid UTF-8) or null (too large);
// PRIORITY and __REALTIME_TIMESTAMP are strings.
func parseJournalEntry(line []byte) (journalEntry, bool) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 || line[0] != '{' {
		return journalEntry{}, false
	}
	var raw struct {
		Cursor   string          `json:"__CURSOR"`
		Realtime string          `json:"__REALTIME_TIMESTAMP"`
		Priority string          `json:"PRIORITY"`
		Message  json.RawMessage `json:"MESSAGE"`
	}
	if json.Unmarshal(line, &raw) != nil || !journalCursorPattern.MatchString(raw.Cursor) {
		return journalEntry{}, false
	}
	e := journalEntry{cursor: raw.Cursor, stream: loghistory.StreamStdout}
	if p, err := strconv.Atoi(raw.Priority); err == nil && p <= 3 {
		e.stream = loghistory.StreamStderr
	}
	if us, err := strconv.ParseInt(raw.Realtime, 10, 64); err == nil && us > 0 {
		e.at = time.UnixMicro(us)
	}
	var text string
	var data []int
	switch msg := bytes.TrimSpace(raw.Message); {
	case len(msg) == 0 || string(msg) == "null":
		e.text = "[message not kept]"
	case json.Unmarshal(msg, &text) == nil:
		e.text = text
	case json.Unmarshal(msg, &data) == nil:
		b := make([]byte, 0, len(data))
		for _, n := range data {
			b = append(b, byte(n))
		}
		e.text = strings.ToValidUTF8(string(b), "\uFFFD")
	default:
		e.text = "[message not kept]"
	}
	return e, true
}

// minuteBudget is a token bucket of lines and bytes refilled per minute.
type minuteBudget struct {
	lines, bytes float64
	last         time.Time
}

func (b *minuteBudget) refill(now time.Time) {
	if b.last.IsZero() {
		b.lines, b.bytes, b.last = journalMinuteLines, journalMinuteBytes, now
		return
	}
	elapsed := max(0, now.Sub(b.last).Minutes())
	b.lines = min(journalMinuteLines, b.lines+elapsed*journalMinuteLines)
	b.bytes = min(journalMinuteBytes, b.bytes+elapsed*journalMinuteBytes)
	b.last = now
}

func (b *minuteBudget) take(n int) bool {
	if b.lines < 1 || b.bytes < float64(n) {
		return false
	}
	b.lines--
	b.bytes -= float64(n)
	return true
}

// journalState follows one release unit on one sandbox run.
type journalState struct {
	cursor   string
	last     time.Time
	dropping bool
	red      loghistory.Redactor
}

// apply turns one poll into lines to record and advances the cursor. Lines
// beyond the poll caps or the sandbox's minute budget are dropped and the
// cursor jumps to the newest entry, so a chatty app never builds a backlog;
// one system line marks each run of dropped output. Times are the guest's,
// clamped to [now - journalMaxLag, now] and kept in order.
func (st *journalState) apply(entries []journalEntry, tail string, cut bool, budget *minuteBudget, now time.Time) []loghistory.OutputLine {
	budget.refill(now)
	truncated := cut || len(entries) > journalPollLines
	var out []loghistory.OutputLine
	pollBytes := 0
	kept := 0
	for _, e := range entries {
		if kept == journalPollLines || pollBytes+len(e.text) > journalPollBytes || !budget.take(len(e.text)) {
			truncated = true
			break
		}
		pollBytes += len(e.text)
		kept++
		out = append(out, loghistory.OutputLine{At: st.clamp(e.at, now), Stream: e.stream, Text: st.red.Line(e.text)})
		st.cursor = e.cursor
	}
	if truncated {
		if tail != "" {
			st.cursor = tail
		} else if len(entries) > 0 {
			st.cursor = entries[len(entries)-1].cursor
		}
		if !st.dropping {
			out = append(out, loghistory.OutputLine{At: st.clamp(now, now), Stream: loghistory.StreamSystem, Text: journalTruncated})
		}
	}
	st.dropping = truncated
	return out
}

func (st *journalState) clamp(at, now time.Time) time.Time {
	lower := now.Add(-journalMaxLag)
	if next := st.last.Add(time.Nanosecond); next.After(lower) {
		lower = next
	}
	if at.IsZero() || at.After(now) {
		at = now
	}
	if at.Before(lower) {
		at = lower
	}
	st.last = at
	return at
}

type followTarget struct {
	Label   string `db:"label"`
	Version string `db:"version"`
	Sandbox string `db:"sandbox_id"`
	Release string `db:"release_id"`
	Run     string `db:"run_id"`
	Tenant  string `db:"tenant_id"`
}

type journalWatch struct {
	target followTarget
	state  journalState
	budget minuteBudget
}

type journalFollower struct {
	s       *Service
	recent  list.List
	watches map[string]*list.Element
}

// follow runs the journal follower on the replica that holds the lock.
func (s *Service) follow(ctx context.Context) {
	if s.History == nil || s.DB == nil {
		return
	}
	f := &journalFollower{s: s, watches: map[string]*list.Element{}}
	var lead *sqlx.Conn
	after := ""
	defer func() { releaseLead(lead, journalFollowLock) }()
	ticker := time.NewTicker(journalPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if !s.History.LogHistoryEnabled() {
			releaseLead(lead, journalFollowLock)
			lead = nil
			f.reset()
			after = ""
			continue
		}
		if lead = s.keepLead(ctx, lead, journalFollowLock); lead == nil {
			f.reset()
			after = ""
			continue
		}
		targets, err := s.followTargets(ctx, after)
		if err != nil {
			if ctx.Err() == nil {
				logError("journal targets", err)
			}
			continue
		}
		f.poll(ctx, targets)
		after = ""
		if len(targets) == journalPageSize {
			after = targets[len(targets)-1].Sandbox
		}
	}
}

// followTargets lists the next page of published, wanted release targets on their
// original sandbox run. The page cursor rotates through the full fleet.
func (s *Service) followTargets(ctx context.Context, after string) ([]followTarget, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var targets []followTarget
	err := s.DB.SelectContext(ctx, &targets, `SELECT t.sandbox_id,t.release_id,t.run_id,a.tenant_id,a.label,
 COALESCE(r.spec->>'variable_version','') AS version FROM sandbox_app_targets t
 JOIN sandbox_apps a ON a.active_release=t.release_id AND a.published
 JOIN sandbox_app_releases r ON r.id=t.release_id AND r.app_label=a.label
 JOIN sandbox_instances origin ON origin.id=a.sandbox_id AND origin.workspace_incarnation=a.incarnation
   AND COALESCE(NULLIF(origin.instance_id,''),origin.tenant_id)=a.tenant_id
 JOIN sandbox_instances s ON s.id=t.sandbox_id AND s.workspace_incarnation=t.incarnation AND s.workspace_run_id=t.run_id
 WHERE a.tenant_id=`+owner+` AND `+live+` AND `+eligibleTarget+` AND t.wanted AND t.run_id<>''
 AND ($1::text='' OR a.tenant_id=$1) AND t.sandbox_id>$2
 AND (a.label NOT LIKE 'worker-%' OR a.tenant_id=ANY($4::text[]))
 ORDER BY t.sandbox_id LIMIT $3`, s.CanaryTenant, after, journalPageSize, s.hostingInstances())
	return targets, err
}

// keepLead returns the connection holding the follower lock, taking the lock
// when free. A connection that stops answering loses the lead.
func (s *Service) keepLead(ctx context.Context, lead *sqlx.Conn, lock string) *sqlx.Conn {
	if lead != nil {
		pingCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		err := lead.PingContext(pingCtx)
		cancel()
		if err == nil {
			return lead
		}
		releaseLead(lead, lock)
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	conn, err := s.DB.Connx(ctx)
	if err != nil {
		return nil
	}
	var locked bool
	if err := conn.GetContext(ctx, &locked, `SELECT pg_try_advisory_lock(hashtext($1))`, lock); err != nil {
		// The server may have acquired the session lock before the error.
		_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		_ = conn.Close()
		return nil
	}
	if !locked {
		_ = conn.Close()
		return nil
	}
	return conn
}

// releaseLead unlocks and then discards the physical connection, so a lock
// whose unlock failed can never stay behind on a pooled connection.
func releaseLead(lead *sqlx.Conn, lock string) {
	if lead == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, _ = lead.ExecContext(ctx, `SELECT pg_advisory_unlock(hashtext($1))`, lock)
	_ = lead.Raw(func(any) error { return driver.ErrBadConn })
	_ = lead.Close()
}

func (f *journalFollower) reset() {
	clear(f.watches)
	f.recent.Init()
}

func (f *journalFollower) watch(t followTarget) *journalWatch {
	elem := f.watches[t.Sandbox]
	if elem == nil {
		if len(f.watches) == journalTrackedLimit {
			oldest := f.recent.Back()
			delete(f.watches, oldest.Value.(*journalWatch).target.Sandbox)
			f.recent.Remove(oldest)
		}
		watch := &journalWatch{target: t}
		f.watches[t.Sandbox] = f.recent.PushFront(watch)
		return watch
	}
	f.recent.MoveToFront(elem)
	watch := elem.Value.(*journalWatch)
	if watch.target != t {
		if watch.target.Tenant != t.Tenant {
			watch.budget = minuteBudget{}
		}
		watch.target = t
		watch.state = journalState{}
	}
	return watch
}

func (f *journalFollower) poll(ctx context.Context, targets []followTarget) {
	slots := make(chan struct{}, journalParallel)
	var wg sync.WaitGroup
	defer wg.Wait()
	for _, t := range targets {
		if f.s.Runtime.RequireSandboxBilling(t.Tenant) != nil {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case slots <- struct{}{}:
		}
		watch := f.watch(t)
		wg.Go(func() {
			defer func() { <-slots }()
			f.pollOne(ctx, watch)
		})
	}
}

func (f *journalFollower) pollOne(ctx context.Context, watch *journalWatch) {
	t := watch.target
	unit, ok := releaseUnit(t.Release)
	if !ok {
		return
	}
	st := &watch.state
	lines, ok := f.s.readJournal(ctx, t.Tenant, t.Sandbox, unit, st.cursor, func(entries []journalEntry, tail string, cut bool) []loghistory.OutputLine {
		if len(entries) > 0 && t.Version != "" {
			env, err := f.s.releaseEnvironment(ctx, t.Tenant, t.Label, t.Version, t.Release)
			if err != nil {
				return nil // never persist unredacted output on a key or database failure
			}
			redactEntries(entries, env.redactor())
		}
		return st.apply(entries, tail, cut, &watch.budget, time.Now())
	})
	if ok && len(lines) > 0 {
		f.s.History.RecordSandboxLines(ctx, t.Tenant, t.Sandbox, loghistory.LineBatch{Source: loghistory.SourceApp, Command: "release " + t.Release, Lines: lines})
	}
}

func (s *Service) readJournal(ctx context.Context, tenantID, sandboxID, unit, cursor string, apply func([]journalEntry, string, bool) []loghistory.OutputLine) ([]loghistory.OutputLine, bool) {
	ctx, cancel := context.WithTimeout(ctx, journalPollTimeout)
	defer cancel()
	res, err := s.History.ObserveExec(ctx, tenantID, sandboxID, sandbox.ExecRequest{Command: journalCommand(unit, cursor), Timeout: journalPollTimeout, MaxOutputBytes: base64.StdEncoding.EncodedLen(journalReadBytes) + base64.StdEncoding.EncodedLen(journalCursorReadBytes) + 1})
	if err != nil || res == nil || res.ExitCode != 0 || res.TimedOut {
		return nil, false
	}
	entries, tail, cut := parseJournalOutput(res.Stdout)
	return apply(entries, tail, cut), true
}

// recordUnitTail records what a release unit printed in the reseed window,
// for a release that never became ready and is about to be stopped.
func (s *Service) recordUnitTail(ctx context.Context, j job, id string) {
	tenantID, key := j.Tenant, j.Key
	history := s.History
	unit, ok := releaseUnit(key)
	if history == nil || !ok || !history.LogHistoryEnabled() {
		return
	}
	st, budget := &journalState{}, &minuteBudget{}
	lines, ok := s.readJournal(ctx, tenantID, id, unit, "", func(entries []journalEntry, tail string, cut bool) []loghistory.OutputLine {
		redactEntries(entries, j.redact)
		return st.apply(entries, tail, cut, budget, time.Now())
	})
	if ok && len(lines) > 0 {
		history.RecordSandboxLines(ctx, tenantID, id, loghistory.LineBatch{Source: loghistory.SourceApp, Command: "release " + key, Lines: lines})
	}
}

func redactEntries(entries []journalEntry, redact func(string) string) {
	if redact != nil {
		for i := range entries {
			entries[i].text = redact(entries[i].text)
		}
	}
}
