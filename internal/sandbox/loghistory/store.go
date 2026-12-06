package loghistory

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

// ErrUnscoped is returned when a query or row lacks a tenant or sandbox id.
// The store refuses to run unscoped: isolation never depends on callers
// remembering a WHERE clause.
var ErrUnscoped = errors.New("loghistory: tenant and sandbox are required")

const table = "sandbox_logs"

const columns = "tenant_id, sandbox_id, session_id, ts, block_id, seq, stream, source, command, exit_code, level, line, ingested_at, expires_at"

// ClickHouseStore is the production Store, over the sandbox_logs table.
type ClickHouseStore struct {
	conn driver.Conn
}

// NewClickHouseStore wraps a ClickHouse connection.
func NewClickHouseStore(conn driver.Conn) *ClickHouseStore {
	return &ClickHouseStore{conn: conn}
}

// Insert writes one batch.
func (s *ClickHouseStore) Insert(ctx context.Context, rows []Row) error {
	if len(rows) == 0 {
		return nil
	}
	batch, err := s.conn.PrepareBatch(ctx, "INSERT INTO "+table+" ("+columns+")")
	if err != nil {
		return fmt.Errorf("prepare batch: %w", err)
	}
	for _, r := range rows {
		if r.TenantID == "" || r.SandboxID == "" {
			_ = batch.Abort()
			return ErrUnscoped
		}
		if err := batch.Append(r.TenantID, r.SandboxID, r.SessionID, r.TS, r.BlockID, r.Seq,
			r.Stream, r.Source, r.Command, r.ExitCode, r.Level, r.Line, r.IngestedAt, r.ExpiresAt); err != nil {
			_ = batch.Abort()
			return fmt.Errorf("append row: %w", err)
		}
	}
	return batch.Send()
}

// Query returns one page.
func (s *ClickHouseStore) Query(ctx context.Context, q Query) (*Page, error) {
	q, err := normalize(q, time.Now())
	if err != nil {
		return nil, err
	}
	if q.To.Before(q.From) {
		return pageOf(nil, q.Limit), nil
	}
	sqlText, args, err := buildQuery(q)
	if err != nil {
		return nil, err
	}
	rows, err := s.conn.Query(ctx, sqlText, args...)
	if err != nil {
		return nil, fmt.Errorf("query sandbox logs: %w", err)
	}
	defer rows.Close()
	var out []Row
	for rows.Next() {
		var r Row
		if err := rows.Scan(&r.SandboxID, &r.SessionID, &r.TS, &r.BlockID, &r.Seq, &r.Stream,
			&r.Source, &r.Command, &r.ExitCode, &r.Level, &r.Line); err != nil {
			return nil, fmt.Errorf("scan sandbox log row: %w", err)
		}
		r.TenantID = q.TenantID
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return pageOf(out, q.Limit), nil
}

// normalize applies defaults and the plan clamp, and rejects unscoped or
// malformed queries.
func normalize(q Query, now time.Time) (Query, error) {
	if q.TenantID == "" || q.SandboxID == "" {
		return q, ErrUnscoped
	}
	if q.Direction == "" {
		q.Direction = Older
	}
	if q.Direction != Older && q.Direction != Newer {
		return q, fmt.Errorf("direction must be %q or %q", Older, Newer)
	}
	if q.Limit <= 0 {
		q.Limit = DefaultPageLimit
	}
	if q.Limit > MaxPageLimit {
		q.Limit = MaxPageLimit
	}
	if q.To.IsZero() || q.To.After(now) {
		q.To = now
	}
	if q.From.IsZero() || (!q.NotBefore.IsZero() && q.From.Before(q.NotBefore)) {
		q.From = q.NotBefore
	}
	if err := q.Filter.Validate(); err != nil {
		return q, err
	}
	return q, nil
}

// buildQuery compiles a normalized query. Tenant and sandbox are always the
// first two predicates, as bound parameters, in both the outer query and the
// block filter subquery.
func buildQuery(q Query) (string, []any, error) {
	scope := "tenant_id = ? AND sandbox_id = ? AND expires_at > now() AND ts <= fromUnixTimestamp64Nano(?)"
	scopeArgs := []any{q.TenantID, q.SandboxID, q.To.UnixNano()}
	if !q.From.IsZero() {
		scope += " AND ts >= fromUnixTimestamp64Nano(?)"
		scopeArgs = append(scopeArgs, q.From.UnixNano())
	}

	var b strings.Builder
	args := append([]any{}, scopeArgs...)
	b.WriteString("SELECT sandbox_id, session_id, ts, block_id, seq, stream, source, command, exit_code, level, line FROM " + table + " WHERE " + scope)

	if q.Cursor != nil {
		cmp := "<"
		if q.Direction == Newer {
			cmp = ">"
		}
		b.WriteString(" AND (ts, block_id, seq) " + cmp + " (fromUnixTimestamp64Nano(?), ?, ?)")
		args = append(args, q.Cursor.TS.UnixNano(), q.Cursor.BlockID, q.Cursor.Seq)
	}

	if len(q.Filter) > 0 {
		having, havingArgs, err := q.Filter.havingSQL()
		if err != nil {
			return "", nil, err
		}
		b.WriteString(" AND block_id IN (SELECT block_id FROM " + table + " WHERE " + scope + " GROUP BY block_id HAVING " + having + ")")
		args = append(args, scopeArgs...)
		args = append(args, havingArgs...)
	}

	order := "DESC"
	if q.Direction == Newer {
		order = "ASC"
	}
	fmt.Fprintf(&b, " ORDER BY ts %s, block_id %s, seq %s LIMIT %d", order, order, order, q.Limit+1)
	return b.String(), args, nil
}

// pageOf trims the look-ahead row and sets the next cursor.
func pageOf(rows []Row, limit int) *Page {
	p := &Page{Rows: rows}
	if len(rows) > limit {
		p.Rows = rows[:limit]
		p.HasMore = true
	}
	if n := len(p.Rows); n > 0 {
		c := CursorOf(p.Rows[n-1])
		p.NextCursor = &c
	}
	if p.Rows == nil {
		p.Rows = []Row{}
	}
	return p
}
