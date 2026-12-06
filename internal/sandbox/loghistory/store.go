package loghistory

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

// ErrUnscoped is returned when a query or row lacks a tenant or sandbox id.
// The store refuses to run unscoped: isolation never depends on callers
// remembering a WHERE clause.
var ErrUnscoped = errors.New("loghistory: tenant and sandbox are required")

// ClickHouseErrorCode returns the server exception code without exposing its
// message, which may contain the query or connection details.
func ClickHouseErrorCode(err error) int32 {
	var exception *clickhouse.Exception
	if errors.As(err, &exception) {
		return exception.Code
	}
	return 0
}

// IsRangeTooLarge reports whether ClickHouse hit a read, memory, or time limit.
func IsRangeTooLarge(err error) bool {
	switch ClickHouseErrorCode(err) {
	case 158, 307, 241, 159:
		return true
	default:
		return false
	}
}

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

// SchemaReady checks whether the configured database has the history table.
func (s *ClickHouseStore) SchemaReady(ctx context.Context) (bool, error) {
	var exists uint8
	err := s.conn.QueryRow(ctx, "EXISTS TABLE "+table).Scan(&exists)
	return exists == 1, err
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
	sqlText, params, err := buildQuery(q)
	if err != nil {
		return nil, err
	}
	ctx = clickhouse.Context(ctx, clickhouse.WithParameters(params))
	rows, err := s.conn.Query(ctx, sqlText)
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
	if q.From.IsZero() {
		q.From = q.To.Add(-24 * time.Hour)
	}
	if q.From.Before(q.NotBefore) {
		q.From = q.NotBefore
	}
	// ClickHouse 24.8 does not use the tuple cursor comparison to prune
	// marks by ts. Bound it explicitly and keep the cursor timestamp
	// inclusive so the remaining rows at that timestamp stay visible.
	if q.Cursor != nil {
		if q.Direction == Older && q.Cursor.TS.Before(q.To) {
			q.To = q.Cursor.TS
		}
		if q.Direction == Newer && q.Cursor.TS.After(q.From) {
			q.From = q.Cursor.TS
		}
	}
	if err := q.Filter.Validate(); err != nil {
		return q, err
	}
	return q, nil
}

// buildQuery compiles a normalized query. Tenant and sandbox are always the
// first two predicates, as bound parameters, in both the outer query and the
// block filter subquery.
func buildQuery(q Query) (string, clickhouse.Parameters, error) {
	const scope = "tenant_id = unhex({tenant:String}) AND sandbox_id = unhex({sandbox:String})" +
		" AND expires_at > now() AND ts <= fromUnixTimestamp64Nano({to:Int64}) AND ts >= fromUnixTimestamp64Nano({from:Int64})"
	params := clickhouse.Parameters{
		"tenant":  hex.EncodeToString([]byte(q.TenantID)),
		"sandbox": hex.EncodeToString([]byte(q.SandboxID)),
		"from":    strconv.FormatInt(q.From.UnixNano(), 10),
		"to":      strconv.FormatInt(q.To.UnixNano(), 10),
	}
	order, cmp := "DESC", "<"
	if q.Direction == Newer {
		order, cmp = "ASC", ">"
	}

	var b strings.Builder
	b.WriteString("SELECT sandbox_id, session_id, ts, block_id, seq, stream, source, command, exit_code, level, line FROM " + table + " WHERE " + scope)
	if q.Cursor != nil {
		b.WriteString(" AND (ts, block_id, seq) " + cmp + " (fromUnixTimestamp64Nano({cursor_ts:Int64}), unhex({cursor_block:String}), {cursor_seq:UInt32})")
		params["cursor_ts"] = strconv.FormatInt(q.Cursor.TS.UnixNano(), 10)
		params["cursor_block"] = hex.EncodeToString([]byte(q.Cursor.BlockID))
		params["cursor_seq"] = strconv.FormatUint(uint64(q.Cursor.Seq), 10)
	}

	if len(q.Filter) > 0 {
		b.WriteString(" AND (ts, block_id) IN (SELECT ts, block_id FROM " + table + " WHERE " + scope)
		blockLimit := q.Limit + 1
		if q.Cursor != nil {
			// Keep the cursor block's full contents available to the filter.
			// It can qualify even when none of its rows remain on this page.
			b.WriteString(" AND (ts, block_id) " + cmp + "= (fromUnixTimestamp64Nano({cursor_ts:Int64}), unhex({cursor_block:String}))")
			blockLimit++
		}
		if len(q.Filter) == 1 && len(q.Filter[0]) == 1 && !q.Filter[0][0].negated() {
			predicate, err := q.Filter[0][0].bindPredicate(params)
			if err != nil {
				return "", nil, err
			}
			// One positive predicate only needs the first matching row per
			// block. Read in sort-key order and stop after enough blocks.
			b.WriteString(" AND " + predicate)
			fmt.Fprintf(&b, " ORDER BY ts %s, block_id %s LIMIT 1 BY ts, block_id LIMIT %d)", order, order, blockLimit)
		} else {
			having, err := q.Filter.havingSQL(params)
			if err != nil {
				return "", nil, err
			}
			// Group on the sort-key prefix so ClickHouse can finalize
			// aggregates in order, with only a page of matching block keys.
			b.WriteString(" GROUP BY tenant_id, sandbox_id, ts, block_id HAVING " + having)
			fmt.Fprintf(&b, " ORDER BY ts %s, block_id %s LIMIT %d)", order, order, blockLimit)
		}
	}

	fmt.Fprintf(&b, " ORDER BY ts %s, block_id %s, seq %s LIMIT %d", order, order, order, q.Limit+1)
	// The native driver derives max_execution_time from the caller's context
	// deadline. SQL SETTINGS take precedence over those driver settings.
	b.WriteString(" SETTINGS max_execution_time = 3, timeout_overflow_mode = 'throw', max_memory_usage = 536870912," +
		" max_threads = 2, optimize_aggregation_in_order = 1, log_queries = 0")
	return b.String(), params, nil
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
