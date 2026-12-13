// Package loghistory persists sandbox command output and lifecycle events so
// the Logs tab can show history beyond the in-memory live buffer, and serves
// tenant-scoped, keyset-paged queries over it.
//
// Design: docs/design/sandbox-log-history.md.
package loghistory

import (
	"context"
	"time"
)

// Streams, matching the live buffer's (internal/sandbox/logbuffer).
const (
	StreamSystem = "system"
	StreamStdout = "stdout"
	StreamStderr = "stderr"
	StreamExit   = "exit"
	StreamShell  = "shell"
)

// Sources say what produced a row.
const (
	SourceExec      = "exec"
	SourceLifecycle = "lifecycle"
	SourceShell     = "shell"
	// SourceApp is a deployed app: release checkout, build and start steps,
	// and the running service's output.
	SourceApp = "app"
	// SourceProcess is a REST process session, read while it runs.
	SourceProcess = "process"
	// SourceAutomation is a cron or webhook run.
	SourceAutomation = "automation"
)

// Levels.
const (
	LevelInfo  = "info"
	LevelError = "error"
)

// Row is one stored line. Every row of an exec block shares TS (the exec
// start time), BlockID, Command and ExitCode; Seq orders rows in the block.
type Row struct {
	TenantID   string    `json:"-"`
	SandboxID  string    `json:"sandbox_id"`
	SessionID  string    `json:"session_id"`
	TS         time.Time `json:"ts"`
	BlockID    string    `json:"block_id"`
	Seq        uint32    `json:"seq"`
	Stream     string    `json:"stream"`
	Source     string    `json:"source"`
	Command    string    `json:"command,omitempty"`
	ExitCode   *int32    `json:"exit_code,omitempty"`
	Level      string    `json:"level"`
	Line       string    `json:"line"`
	IngestedAt time.Time `json:"-"`
	ExpiresAt  time.Time `json:"-"`
}

// ExecBlock is one finished exec as the manager saw it. TenantID must come
// from the manager's own instance record, never from a request or the guest.
type ExecBlock struct {
	TenantID   string
	SandboxID  string
	SessionID  string
	Start      time.Time
	Command    string
	Stdout     string
	Stderr     string
	ExitCode   int
	DurationMs int64
	TimedOut   bool
	// Failed is set when the backend could not run the command at all; the
	// block then has no exit code. The backend error is not stored: it can
	// name internal hosts.
	Failed bool
	// Source labels the block. Empty means SourceExec.
	Source string
	// Part writes the block in several pieces, for output read while the
	// command runs. Nil writes the whole block at once. Start is then the
	// time of this part.
	Part *BlockPart
}

// BlockPart is one piece of a block written in several pieces. Every part
// shares BlockID; Index orders them and spaces their seq numbers so parts
// rendered by different workers never collide.
type BlockPart struct {
	BlockID string
	// Index 0 carries the command row. At most MaxBlockParts parts.
	Index uint32
	// Final parts carry the exit row; earlier parts do not.
	Final bool
}

// MaxBlockParts bounds BlockPart.Index: each part owns 1<<16 seq numbers.
const MaxBlockParts = 1 << 16

// OutputLine is one line captured outside an exec.
type OutputLine struct {
	// At is a gateway-side time. Callers must not pass guest clocks through
	// unchecked: expiry is derived from it.
	At     time.Time
	Stream string
	Text   string
}

// LineBatch is output a gateway follower read in one go, such as a running
// app's journal. Each line is stored as its own block, so filters match
// single lines. TenantID must come from the manager's instance record. The
// recorder redacts every line; a caller that reads one stream in several
// batches should also run it through one Redactor first, so a PEM block split
// between batches is still caught.
type LineBatch struct {
	TenantID  string
	SandboxID string
	SessionID string
	Source    string
	Command   string
	Lines     []OutputLine
}

// Event is one sandbox lifecycle event.
type Event struct {
	TenantID  string
	SandboxID string
	SessionID string
	At        time.Time
	Type      string
	Message   string
	IsError   bool
}

// RetentionResolver returns days and whether the tenant's plan is known.
type RetentionResolver func(ctx context.Context, tenantID string) (days int, known bool)

// Writer stores rows. Insert gets one batch; it must not retain the slice.
type Writer interface {
	Insert(ctx context.Context, rows []Row) error
}

// Direction of a page.
type Direction string

const (
	// Older pages go back in time from the cursor, newest first.
	Older Direction = "older"
	// Newer pages go forward in time from the cursor, oldest first.
	Newer Direction = "newer"
)

// Clause is one filter term compiled from ESQL in the console.
type Clause struct {
	Field string `json:"field"`
	Op    string `json:"op"`
	Value string `json:"value"`
}

// Filter is a disjunction of conjunctions: the block matches when every
// clause of at least one group holds. Empty means everything.
type Filter [][]Clause

// Query asks for one page of one sandbox's history.
type Query struct {
	TenantID  string
	SandboxID string
	// From and To bound TS. Zero From defaults to 24 hours before To.
	// Zero To means now.
	From time.Time
	To   time.Time
	// NotBefore clamps From to the tenant's current plan window.
	NotBefore time.Time
	Direction Direction
	Cursor    *Cursor
	Limit     int
	Filter    Filter
}

// Page is one page of rows in the requested direction's order.
type Page struct {
	Rows       []Row   `json:"rows"`
	NextCursor *Cursor `json:"-"`
	HasMore    bool    `json:"has_more"`
}

// Reader runs history queries.
type Reader interface {
	Query(ctx context.Context, q Query) (*Page, error)
}

// Store reads and writes history.
type Store interface {
	Writer
	Reader
}
