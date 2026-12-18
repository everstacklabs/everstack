package loghistory

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/google/uuid"

	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// Options configures a Recorder. Zero values take defaults.
type Options struct {
	// MaxBatch rows trigger an immediate flush.
	MaxBatch int
	// FlushInterval bounds how long a row waits when traffic is light.
	FlushInterval time.Duration
	// MaxPendingRows and MaxPendingBytes cap rendered rows, including the
	// batch in flight. Blocks that exceed either limit are dropped and counted.
	MaxPendingRows  int
	MaxPendingBytes int
	// QueueSize caps blocks waiting to be rendered.
	QueueSize int
	// Workers render blocks (policy check, redaction, caps).
	Workers int

	// SandboxBytesPerMinute is each sandbox's output budget.
	SandboxBytesPerMinute int
	// BlockMaxLines and BlockMaxBytes cap one exec's output.
	BlockMaxLines int
	BlockMaxBytes int
	// LineMaxBytes cuts a single line.
	LineMaxBytes int

	// Allowed reports whether customer content may be persisted for the
	// tenant (false under a zero data retention policy, or when the policy
	// cannot be resolved). Nil allows everything.
	Allowed func(ctx context.Context, tenantID string) bool
	// RetentionDays returns the tenant's SANDBOX_LOG_RETENTION_DAYS and
	// whether the plan was known. Nil, or unknown, uses DefaultRetentionDays.
	RetentionDays RetentionResolver
	// DefaultRetentionDays applies when the plan is unknown: the longest
	// standard window, so a lookup failure never stamps a short, irreversible
	// expiry on a paying tenant. Reads are clamped to the current plan.
	DefaultRetentionDays int

	// Now overrides the clock in tests.
	Now func() time.Time
}

const (
	defaultRecorderBatch     = 1000
	defaultRecorderFlush     = time.Second
	defaultRecorderPending   = 50000
	defaultPendingBytes      = 64 << 20
	defaultRecorderQueue     = 4096
	maxInputBytes            = 16 << 20
	defaultRecorderWorkers   = 4
	defaultSandboxBytesPerMn = 2 << 20
	defaultBlockMaxLines     = 2000
	defaultBlockMaxBytes     = 256 << 10
	defaultLineMaxBytes      = 16 << 10
	defaultRetentionDays     = 90
	retentionCacheTTL        = 5 * time.Minute
	flushTimeout             = 10 * time.Second
)

// Messages written in place of content that was not kept.
const (
	msgBudgetExceeded = "output not kept: sandbox log budget exceeded"
	msgExecFailed     = "the command could not be run"
)

// Stats counts what the recorder did. Counts only, never content.
type Stats struct {
	RowsWritten   int64
	BlocksDropped int64
	RowsDropped   int64
	BudgetHits    int64
	FlushErrors   int64
	PolicySkipped int64
}

type job struct {
	exec  *ExecBlock
	event *Event
	lines *LineBatch
	bytes int64
}

type bucket struct {
	tokens float64
	last   time.Time
}

type retentionEntry struct {
	days    int
	fetched time.Time
}

// Recorder captures sandbox output off the request path and writes it in
// batches. It never blocks a caller: when the queue or buffer is full, or
// the store is down, data is dropped and counted.
type Recorder struct {
	w      Writer
	opts   Options
	ctx    context.Context
	cancel context.CancelFunc

	queue      chan job
	wake       chan struct{}
	drained    chan struct{}
	done       chan struct{}
	wg         sync.WaitGroup
	once       sync.Once
	inputBytes atomic.Int64

	// closeMu guards closed: enqueue holds it shared while sending so Close
	// never closes the queue under a sender.
	closeMu sync.RWMutex
	closed  bool

	mu           sync.Mutex
	pending      [][]Row
	pendingRows  int
	flushingRows int
	bufferBytes  int // includes the current insert batch

	budgetMu sync.Mutex
	budgets  map[[2]string]*bucket

	retMu     sync.Mutex
	retention map[string]retentionEntry

	rowsWritten, blocksDropped, rowsDropped, budgetHits, flushErrors, policySkipped atomic.Int64
	lastWarn                                                                        atomic.Int64
}

// NewRecorder starts a recorder writing to w. Call Close to drain it.
func NewRecorder(w Writer, opts Options) *Recorder {
	if opts.MaxBatch <= 0 {
		opts.MaxBatch = defaultRecorderBatch
	}
	if opts.FlushInterval <= 0 {
		opts.FlushInterval = defaultRecorderFlush
	}
	if opts.MaxPendingRows <= 0 {
		opts.MaxPendingRows = defaultRecorderPending
	}
	if opts.MaxPendingBytes <= 0 {
		opts.MaxPendingBytes = defaultPendingBytes
	}
	if opts.QueueSize <= 0 {
		opts.QueueSize = defaultRecorderQueue
	}
	if opts.Workers <= 0 {
		opts.Workers = defaultRecorderWorkers
	}
	if opts.SandboxBytesPerMinute <= 0 {
		opts.SandboxBytesPerMinute = defaultSandboxBytesPerMn
	}
	if opts.BlockMaxLines <= 0 {
		opts.BlockMaxLines = defaultBlockMaxLines
	}
	if opts.BlockMaxBytes <= 0 {
		opts.BlockMaxBytes = defaultBlockMaxBytes
	}
	if opts.LineMaxBytes <= 0 {
		opts.LineMaxBytes = defaultLineMaxBytes
	}
	if opts.DefaultRetentionDays <= 0 {
		opts.DefaultRetentionDays = defaultRetentionDays
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := &Recorder{
		ctx: ctx, cancel: cancel,
		w:         w,
		opts:      opts,
		queue:     make(chan job, opts.QueueSize),
		wake:      make(chan struct{}, 1),
		drained:   make(chan struct{}),
		done:      make(chan struct{}),
		budgets:   map[[2]string]*bucket{},
		retention: map[string]retentionEntry{},
	}
	for i := 0; i < opts.Workers; i++ {
		r.wg.Add(1)
		go r.work()
	}
	go r.flushLoop()
	return r
}

// RecordExec queues one finished exec. It never blocks.
func (r *Recorder) RecordExec(b ExecBlock) {
	if r == nil || b.TenantID == "" || b.SandboxID == "" {
		return
	}
	r.enqueue(job{exec: &b, bytes: int64(len(b.Command) + len(b.Stdout) + len(b.Stderr))})
}

// RecordLines queues output read outside an exec. It never blocks.
func (r *Recorder) RecordLines(b LineBatch) {
	if r == nil || b.TenantID == "" || b.SandboxID == "" || len(b.Lines) == 0 {
		return
	}
	n := len(b.Command)
	for _, l := range b.Lines {
		n += len(l.Text)
	}
	r.enqueue(job{lines: &b, bytes: int64(n)})
}

// RecordEvent queues one lifecycle event. It never blocks.
func (r *Recorder) RecordEvent(e Event) {
	if r == nil || e.TenantID == "" || e.SandboxID == "" {
		return
	}
	r.enqueue(job{event: &e, bytes: int64(len(e.Message))})
}

func (r *Recorder) enqueue(j job) {
	r.closeMu.RLock()
	defer r.closeMu.RUnlock()
	if r.closed {
		r.blocksDropped.Add(1)
		return
	}
	if r.inputBytes.Add(j.bytes) <= maxInputBytes {
		select {
		case r.queue <- j:
			return
		default:
		}
	}
	r.inputBytes.Add(-j.bytes)
	r.blocksDropped.Add(1)
}

// DropBlock counts a capture that was dropped before it could be enqueued.
func (r *Recorder) DropBlock() {
	r.blocksDropped.Add(1)
}

// Done is closed when the recorder stops, including pending flushes.
func (r *Recorder) Done() <-chan struct{} {
	return r.done
}

// RedactCommand prepares command text for bounded storage while an exec is
// still running. The recorder also redacts commands before rendering rows.
func RedactCommand(command string) string {
	return strings.Clone(truncate(RedactString(command), defaultLineMaxBytes-2))
}

// Stats returns counters.
func (r *Recorder) Stats() Stats {
	return Stats{
		RowsWritten:   r.rowsWritten.Load(),
		BlocksDropped: r.blocksDropped.Load(),
		RowsDropped:   r.rowsDropped.Load(),
		BudgetHits:    r.budgetHits.Load(),
		FlushErrors:   r.flushErrors.Load(),
		PolicySkipped: r.policySkipped.Load(),
	}
}

// Close stops accepting work, renders what is queued and flushes it.
func (r *Recorder) Close() {
	_ = r.Shutdown(context.Background())
}

// Shutdown drains the recorder until its caller's deadline.
func (r *Recorder) Shutdown(ctx context.Context) error {
	r.once.Do(func() {
		r.closeMu.Lock()
		r.closed = true
		close(r.queue)
		r.closeMu.Unlock()
		go func() {
			r.wg.Wait()
			close(r.drained)
		}()
	})
	select {
	case <-r.done:
		r.cancel()
		return nil
	case <-ctx.Done():
		r.cancel()
		return ctx.Err()
	}
}

func (r *Recorder) work() {
	defer r.wg.Done()
	for j := range r.queue {
		if r.ctx.Err() == nil {
			r.render(j)
		} else {
			r.blocksDropped.Add(1)
		}
		r.inputBytes.Add(-j.bytes)
	}
}

func (r *Recorder) render(j job) {
	if j.exec != nil {
		if r.allowed(j.exec.TenantID) {
			r.add(r.renderExec(*j.exec))
		}
	} else if j.lines != nil {
		if r.allowed(j.lines.TenantID) {
			r.add(r.renderLines(*j.lines))
		}
	} else if r.allowed(j.event.TenantID) {
		r.add(r.renderEvent(*j.event))
	}
}

func (r *Recorder) allowed(tenantID string) bool {
	if r.opts.Allowed == nil {
		return true
	}
	ctx, cancel := context.WithTimeout(r.ctx, 3*time.Second)
	defer cancel()
	if r.opts.Allowed(ctx, tenantID) {
		return true
	}
	r.policySkipped.Add(1)
	return false
}

func rowBytes(rows []Row) int {
	// Account for the rendered row and the copy assembled for each insert.
	// Count column values per row, even when Go strings share backing bytes.
	size := len(rows) * 2 * int(unsafe.Sizeof(Row{}))
	for _, row := range rows {
		size += len(row.TenantID) + len(row.SandboxID) + len(row.SessionID) + len(row.BlockID) +
			len(row.Stream) + len(row.Source) + len(row.Command) + len(row.Level) + len(row.Line)
	}
	return size
}

func (r *Recorder) add(rows []Row) {
	if len(rows) == 0 {
		return
	}
	size := rowBytes(rows)
	r.mu.Lock()
	if r.pendingRows+r.flushingRows+len(rows) > r.opts.MaxPendingRows ||
		size > r.opts.MaxPendingBytes-r.bufferBytes {
		r.mu.Unlock()
		r.blocksDropped.Add(1)
		r.rowsDropped.Add(int64(len(rows)))
		return
	}
	r.pending = append(r.pending, rows)
	r.pendingRows += len(rows)
	r.bufferBytes += size
	full := r.pendingRows >= r.opts.MaxBatch
	r.mu.Unlock()
	if full {
		select {
		case r.wake <- struct{}{}:
		default:
		}
	}
}

func (r *Recorder) flushLoop() {
	defer close(r.done)
	t := time.NewTicker(r.opts.FlushInterval)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			r.flushReady(true)
			r.prune(r.opts.Now())
		case <-r.wake:
			r.flushReady(false)
		case <-r.drained:
			r.flushReady(true)
			return
		}
	}
}

// Flush the rows present at entry. New arrivals can wake the loop again.
func (r *Recorder) flushReady(partial bool) {
	r.mu.Lock()
	remaining := r.pendingRows
	r.mu.Unlock()
	for remaining > 0 && (partial || remaining >= r.opts.MaxBatch) {
		remaining -= r.flushBatch()
	}
}

func (r *Recorder) flushBatch() int {
	r.mu.Lock()
	n, count := 1, len(r.pending[0])
	for n < len(r.pending) && count+len(r.pending[n]) <= r.opts.MaxBatch {
		count += len(r.pending[n])
		n++
	}
	blocks := append([][]Row(nil), r.pending[:n]...)
	clear(r.pending[:n])
	r.pending = r.pending[n:]
	r.pendingRows -= count
	r.flushingRows = count
	r.mu.Unlock()

	r.writeBlocks(blocks, count)

	size := 0
	for _, block := range blocks {
		size += rowBytes(block)
	}
	r.mu.Lock()
	r.bufferBytes -= size
	r.flushingRows = 0
	r.mu.Unlock()
	return count
}

func (r *Recorder) writeBlocks(blocks [][]Row, count int) {
	ctx, cancel := context.WithTimeout(r.ctx, flushTimeout)
	defer cancel()
	policies := make(map[string]bool)
	rows := make([]Row, 0, count)
	now := r.opts.Now().UTC()
	for _, block := range blocks {
		tenantID := block[0].TenantID
		allowed, checked := policies[tenantID]
		if !checked {
			allowed = r.opts.Allowed == nil || (ctx.Err() == nil && r.opts.Allowed(ctx, tenantID))
			policies[tenantID] = allowed
		}
		if !allowed {
			r.policySkipped.Add(1)
			continue
		}
		for i := range block {
			block[i].IngestedAt = now
		}
		rows = append(rows, block...)
	}
	if len(rows) == 0 {
		return
	}
	if err := r.w.Insert(ctx, rows); err != nil {
		r.flushErrors.Add(1)
		r.rowsDropped.Add(int64(len(rows)))
		r.warn(len(rows))
		return
	}
	r.rowsWritten.Add(int64(len(rows)))
}

// warn logs at most once a minute, with counts only.
func (r *Recorder) warn(rows int) {
	now := r.opts.Now().Unix()
	last := r.lastWarn.Load()
	if now-last < 60 || !r.lastWarn.CompareAndSwap(last, now) {
		return
	}
	logger.WithFields("rows", rows, "dropped_total", r.rowsDropped.Load()).
		Warn("sandbox log history: flush failed, batch dropped")
}

func (r *Recorder) expiry(tenantID string, ts time.Time) time.Time {
	return ts.UTC().AddDate(0, 0, r.retentionDays(tenantID))
}

func (r *Recorder) retentionDays(tenantID string) int {
	if r.opts.RetentionDays == nil {
		return r.opts.DefaultRetentionDays
	}
	now := r.opts.Now()
	r.retMu.Lock()
	e, ok := r.retention[tenantID]
	r.retMu.Unlock()
	if ok && now.Sub(e.fetched) < retentionCacheTTL {
		return e.days
	}
	ctx, cancel := context.WithTimeout(r.ctx, 3*time.Second)
	defer cancel()
	days, known := r.opts.RetentionDays(ctx, tenantID)
	if !known || days <= 0 {
		return r.opts.DefaultRetentionDays
	}
	r.retMu.Lock()
	r.retention[tenantID] = retentionEntry{days: days, fetched: now}
	r.retMu.Unlock()
	return days
}

func (r *Recorder) renderEvent(e Event) []Row {
	at := e.At
	if at.IsZero() {
		at = r.opts.Now()
	}
	level := LevelInfo
	if e.IsError {
		level = LevelError
	}
	source := e.Source
	if source == "" {
		source = SourceLifecycle
	}
	line := strings.TrimSpace(RedactString(e.Message))
	if line == "" {
		line = e.Type
	}
	return []Row{{
		TenantID:  e.TenantID,
		SandboxID: e.SandboxID,
		SessionID: e.SessionID,
		TS:        at.UTC(),
		BlockID:   uuid.NewString(),
		Stream:    StreamSystem,
		Source:    source,
		Level:     level,
		Line:      strings.Clone(truncate(line, r.opts.LineMaxBytes)),
		ExpiresAt: r.expiry(e.TenantID, at),
	}}
}

type outLine struct {
	stream string
	text   string
}

func (r *Recorder) renderExec(b ExecBlock) []Row {
	start := b.Start
	if start.IsZero() {
		start = r.opts.Now()
	}
	start = start.UTC()
	command := truncate(RedactString(b.Command), r.opts.LineMaxBytes-2)

	var exitCode *int32
	failed := b.Failed || b.TimedOut
	if !b.Failed {
		c := int32(b.ExitCode)
		exitCode = &c
		failed = failed || b.ExitCode != 0
	}

	out, size := r.renderOutput(b.Stdout, b.Stderr)
	if len(out) > 0 && !r.spend([2]string{b.TenantID, b.SandboxID}, size+len(out)) {
		r.budgetHits.Add(1)
		out = []outLine{{StreamSystem, msgBudgetExceeded}}
	}

	source := b.Source
	if source == "" {
		source = SourceExec
	}
	// A whole block is one part that is both first and final.
	part := BlockPart{BlockID: uuid.NewString(), Final: true}
	if b.Part != nil {
		part = *b.Part
		if part.BlockID == "" || part.Index >= MaxBlockParts {
			r.blocksDropped.Add(1)
			return nil
		}
		if !part.Final {
			exitCode = nil
		}
	}
	if !part.Final && len(out) == 0 && part.Index > 0 {
		return nil
	}

	expires := r.expiry(b.TenantID, start)
	base := part.Index << 16
	rows := make([]Row, 0, len(out)+2)
	add := func(stream, level, line string) {
		rows = append(rows, Row{
			TenantID:  b.TenantID,
			SandboxID: b.SandboxID,
			SessionID: b.SessionID,
			TS:        start,
			BlockID:   part.BlockID,
			Seq:       base + uint32(len(rows)),
			Stream:    stream,
			Source:    source,
			Command:   command,
			ExitCode:  exitCode,
			Level:     level,
			Line:      line,
			ExpiresAt: expires,
		})
	}
	if part.Index == 0 {
		add(StreamSystem, LevelInfo, "$ "+command)
	}
	for _, l := range out {
		level := LevelInfo
		if l.stream == StreamStderr {
			level = LevelError
		}
		add(l.stream, level, l.text)
	}
	if !part.Final {
		return rows
	}
	if b.Failed {
		add(StreamSystem, LevelError, msgExecFailed)
		return rows
	}
	exit := fmt.Sprintf("exit_code=%d duration_ms=%d", b.ExitCode, b.DurationMs)
	if b.TimedOut {
		exit += " timed_out=true"
	}
	level := LevelInfo
	if failed {
		level = LevelError
	}
	add(StreamExit, level, exit)
	return rows
}

// renderLines stores each line as its own block, in the order given. Lines
// are redacted with one Redactor, cut to the line cap and charged to the
// sandbox budget as a whole; over budget, one system row says so.
func (r *Recorder) renderLines(b LineBatch) []Row {
	source := b.Source
	if source == "" {
		source = SourceExec
	}
	command := truncate(RedactString(b.Command), r.opts.LineMaxBytes-2)
	red := &Redactor{}
	type kept struct {
		at           time.Time
		stream, text string
	}
	out := make([]kept, 0, min(len(b.Lines), r.opts.BlockMaxLines))
	size := 0
	for _, l := range b.Lines {
		if len(out) == r.opts.BlockMaxLines || size >= r.opts.BlockMaxBytes {
			r.rowsDropped.Add(int64(len(b.Lines) - len(out)))
			break
		}
		at := l.At
		if at.IsZero() {
			at = r.opts.Now()
		}
		stream := l.Stream
		switch stream {
		case StreamStdout, StreamStderr, StreamSystem:
		default:
			stream = StreamStdout
		}
		text := strings.Clone(truncate(red.Line(strings.TrimRight(l.Text, "\r\n")), r.opts.LineMaxBytes))
		out = append(out, kept{at.UTC(), stream, text})
		size += len(text)
	}
	if len(out) == 0 {
		return nil
	}
	if !r.spend([2]string{b.TenantID, b.SandboxID}, size+len(out)) {
		r.budgetHits.Add(1)
		out = []kept{{out[0].at, StreamSystem, msgBudgetExceeded}}
	}
	rows := make([]Row, 0, len(out))
	for _, l := range out {
		level := LevelInfo
		if l.stream == StreamStderr {
			level = LevelError
		}
		rows = append(rows, Row{
			TenantID:  b.TenantID,
			SandboxID: b.SandboxID,
			SessionID: b.SessionID,
			TS:        l.at,
			BlockID:   uuid.NewString(),
			Stream:    l.stream,
			Source:    source,
			Command:   command,
			Level:     level,
			Line:      l.text,
			ExpiresAt: r.expiry(b.TenantID, l.at),
		})
	}
	return rows
}

// renderOutput keeps the beginning of the output and counts the marker
// against both caps. It redacts each complete line before cutting it.
func (r *Recorder) renderOutput(stdout, stderr string) ([]outLine, int) {
	const omitted = "[more output not kept]"
	var out []outLine
	size := 0
	red := &Redactor{}
	for _, input := range []outLine{{StreamStdout, stdout}, {StreamStderr, stderr}} {
		rest := strings.TrimRight(input.text, "\n")
		for more := rest != ""; more; {
			var line string
			line, rest, more = strings.Cut(rest, "\n")
			line = truncate(red.Line(strings.TrimSuffix(line, "\r")), r.opts.LineMaxBytes)
			if len(out) == r.opts.BlockMaxLines || size+len(line) > r.opts.BlockMaxBytes {
				marker := truncate(omitted, min(r.opts.LineMaxBytes, r.opts.BlockMaxBytes))
				for len(out) > 0 && (len(out) == r.opts.BlockMaxLines || size+len(marker) > r.opts.BlockMaxBytes) {
					size -= len(out[len(out)-1].text)
					out = out[:len(out)-1]
				}
				return append(out, outLine{StreamSystem, marker}), size + len(marker)
			}
			out = append(out, outLine{input.stream, strings.Clone(line)})
			size += len(line)
		}
	}
	return out, size
}

// spend takes n bytes from the sandbox's token bucket.
func (r *Recorder) spend(scope [2]string, n int) bool {
	now := r.opts.Now()
	capacity := float64(r.opts.SandboxBytesPerMinute)
	r.budgetMu.Lock()
	defer r.budgetMu.Unlock()
	b, ok := r.budgets[scope]
	if !ok {
		b = &bucket{tokens: capacity, last: now}
		r.budgets[scope] = b
	}
	b.tokens = min(capacity, b.tokens+max(0, now.Sub(b.last).Seconds())*capacity/60)
	b.last = now
	if float64(n) > b.tokens {
		return false
	}
	b.tokens -= float64(n)
	return true
}

func (r *Recorder) prune(now time.Time) {
	r.budgetMu.Lock()
	for id, b := range r.budgets {
		if now.Sub(b.last) > 10*time.Minute {
			delete(r.budgets, id)
		}
	}
	r.budgetMu.Unlock()
	r.retMu.Lock()
	for tenant, entry := range r.retention {
		if now.Sub(entry.fetched) >= retentionCacheTTL {
			delete(r.retention, tenant)
		}
	}
	r.retMu.Unlock()
}

func truncate(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	const marker = " [line truncated]"
	if limit <= len(marker) {
		return marker[:max(0, limit)]
	}
	cut := limit - len(marker)
	for cut > 0 && (s[cut]&0xC0) == 0x80 {
		cut--
	}
	return s[:cut] + marker
}
