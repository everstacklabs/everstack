// Package dbinspect previews data on a single, already authorized, private
// database connection. It never resolves a target or reconnects.
package dbinspect

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/everstacklabs/everstack/internal/sandbox/dbwire"
)

const (
	Postgres = "postgres"
	Redis    = "redis"

	timeout      = 5 * time.Second
	maxWireBytes = 4 << 20
	maxRows      = 50
	maxCellBytes = 512
)

var (
	ErrInvalid     = errors.New("invalid database inspection request")
	ErrUnavailable = errors.New("database inspection unavailable")
	ErrNotFound    = errors.New("database object not found")
)

// Request selects an operation, never a destination. Both engines support
// "probe". PostgreSQL supports "tables" and "rows" (Table required, Schema
// defaults to public). Redis supports "keys" (optional decimal Cursor) and
// "value" (Key is the unpadded base64url token returned by "keys").
type Request struct {
	Action string `json:"action"`
	Schema string `json:"schema,omitempty"`
	Table  string `json:"table,omitempty"`
	Key    string `json:"key,omitempty"`
	Cursor string `json:"cursor,omitempty"`
}

// Result uses nil cells for SQL NULL. NextCursor continues a Redis scan.
// Truncated indicates clipped or omitted data within this preview. Redis
// collection values are samples and TTL is in seconds (-1 means persistent).
type Result struct {
	Columns    []string    `json:"columns"`
	Rows       [][]*string `json:"rows"`
	NextCursor string      `json:"next_cursor,omitempty"`
	Truncated  bool        `json:"truncated,omitempty"`
}

func result(columns ...string) Result {
	return Result{Columns: append([]string{}, columns...), Rows: [][]*string{}}
}

func cell(s string) *string { return &s }

// Inspect takes ownership of conn even on invalid requests. The caller must
// supply a fresh socket and password for the same tenant-validated resource.
// All failures at the protocol boundary are deliberately opaque.
func Inspect(ctx context.Context, kind string, conn net.Conn, password string, req Request) (Result, error) {
	if conn == nil {
		return Result{}, ErrUnavailable
	}
	closeConn := sync.OnceFunc(func() { _ = conn.Close() })
	defer closeConn()
	if !validRequest(kind, req) {
		return Result{}, ErrInvalid
	}
	if ctx.Err() != nil {
		return Result{}, ErrUnavailable
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	stop := context.AfterFunc(ctx, closeConn)
	defer stop()
	deadline, _ := ctx.Deadline()
	// Open authenticates the supplied socket only (SCRAM-SHA-256 for
	// PostgreSQL, ACL AUTH for Redis). It clears its handshake deadline.
	if _, err := dbwire.Open(ctx, kind, conn, password); err != nil || conn.SetDeadline(deadline) != nil {
		return Result{}, ErrUnavailable
	}

	var out Result
	var err error
	reader := io.LimitReader(conn, maxWireBytes)
	switch kind {
	case Postgres:
		out, err = inspectPostgres(reader, conn, req)
	case Redis:
		out, err = inspectRedis(reader, conn, req)
	}
	if ctx.Err() != nil || (err != nil && err != ErrNotFound) {
		return Result{}, ErrUnavailable
	}
	if err != nil {
		return Result{}, err
	}
	return out, nil
}

func validRequest(kind string, req Request) bool {
	if kind != Postgres && kind != Redis {
		return false
	}
	switch req.Action {
	case "probe":
		return req == (Request{Action: "probe"})
	case "tables":
		return kind == Postgres && req == (Request{Action: "tables"})
	case "rows":
		return kind == Postgres && req.Key == "" && req.Cursor == "" &&
			(req.Schema == "" || validSchema(req.Schema)) && validIdentifier(req.Table)
	case "keys":
		return kind == Redis && req.Schema == "" && req.Table == "" && req.Key == "" &&
			(req.Cursor == "" || validCursor(req.Cursor))
	case "value":
		return kind == Redis && req.Schema == "" && req.Table == "" && req.Cursor == "" && validKey(req.Key)
	default:
		return false
	}
}

// preview bounds the returned bytes and avoids splitting a UTF-8 code point.
func preview(b []byte) (string, bool) {
	s := strings.ToValidUTF8(string(b), "�")
	if len(s) <= maxCellBytes {
		return s, len(b) > maxCellBytes
	}
	end := maxCellBytes
	for !utf8.RuneStart(s[end]) {
		end--
	}
	return strings.Clone(s[:end]), true
}
