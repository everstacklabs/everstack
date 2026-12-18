package loghistory

import (
	"cmp"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/ext"
)

const (
	ScopePageLimit   = 500
	ScopeSearchBytes = 256
	// ScopeMaxWindows bounds one predicate. Callers refuse larger scopes.
	ScopeMaxWindows = 800
	// ScopeMaxCountWindows bounds one count. Counts send their windows as an
	// external table, so the query text does not grow with them.
	ScopeMaxCountWindows = 4000
	// ScopeLevels is the number of count levels a window can carry.
	ScopeLevels = 4
	// ScopeLiveLag bounds a live poll by event time: it reads lines with ts
	// no older than its Since minus this lag. A line whose ts lags its
	// ingestion by more is left to history.
	ScopeLiveLag = 10 * time.Minute
)

// ScopeWindow is one stretch of one machine's output a caller may read.
// Only the gateway builds windows, from placement history; a request can
// never name a machine or a tenant.
type ScopeWindow struct {
	SandboxID string
	Tenants   []string
	From, To  time.Time
	// Levels is a bit set: bit i counts the window in level i.
	Levels uint8
}

// ScopeQuery reads machine output over a set of windows. History pages go
// newest first by event time; a nonzero Since selects the live path, which
// reads by ingestion time in (Since, Through], with ts no older than Since
// minus ScopeLiveLag, oldest ingestion first, paged by LiveAfter.
type ScopeQuery struct {
	Windows        []ScopeWindow
	From, To       time.Time
	Since, Through time.Time
	Cursor         *ScopeCursor
	LiveAfter      *ScopeLiveCursor
	Search         string
	ErrorsOnly     bool
}

// ScopeLiveCursor is a keyset position in ingestion order.
type ScopeLiveCursor struct {
	Ingested  time.Time
	SandboxID string
	TS        time.Time
	BlockID   string
	Seq       uint32
}

// ScopeCursor is a keyset position. It carries the machine because several
// machines share one page.
type ScopeCursor struct {
	TS        time.Time
	SandboxID string
	BlockID   string
	Seq       uint32
}

// ScopeLine is the public projection: no command, session or exit code.
// BlockID and Seq are not sent as JSON fields, but the block id is not
// hidden: the line ID (sandbox.block.seq) and the page tokens carry it in
// clear. Block ids are random, and master's per-machine history route
// returns them too. Shell output is never read at scope.
type ScopeLine struct {
	ID         string    `json:"id"`
	TS         time.Time `json:"ts"`
	SandboxID  string    `json:"sandbox_id"`
	Source     string    `json:"source"`
	Stream     string    `json:"stream"`
	Level      string    `json:"level"`
	Line       string    `json:"line"`
	IngestedAt time.Time `json:"-"`
	BlockID    string    `json:"-"`
	Seq        uint32    `json:"-"`
}

func (l ScopeLine) Cursor() ScopeCursor {
	return ScopeCursor{TS: l.TS, SandboxID: l.SandboxID, BlockID: l.BlockID, Seq: l.Seq}
}

func (l ScopeLine) LiveCursor() ScopeLiveCursor {
	return ScopeLiveCursor{Ingested: l.IngestedAt, SandboxID: l.SandboxID, TS: l.TS, BlockID: l.BlockID, Seq: l.Seq}
}

type ScopePage struct {
	Rows []ScopeLine
	More bool
}

// ScopeReader is implemented by the ClickHouse store.
type ScopeReader interface {
	QueryScope(context.Context, ScopeQuery) (ScopePage, error)
	CountScope(context.Context, ScopeQuery) ([ScopeLevels]uint64, error)
}

// ErrEmptyScope means there is nothing the caller may read. Callers answer
// with an empty page; the store never runs an unscoped query.
var ErrEmptyScope = errors.New("loghistory: empty scope")

func validTime(t time.Time) bool { return !t.IsZero() && t.Year() >= 1970 && t.Year() <= 2261 }

// predicate binds every window as its own (machine, tenants, time range)
// tuple, never the cross product of machines and tenants, behind a leading
// tenant_id IN / sandbox_id IN prefix for the sort key. levels, when set,
// returns one predicate per level for countIf.
func (q ScopeQuery) predicate(p clickhouse.Parameters) (string, []string, error) {
	if len(q.Windows) == 0 {
		return "", nil, ErrEmptyScope
	}
	if len(q.Windows) > ScopeMaxWindows || !validTime(q.From) || !validTime(q.To) || q.To.Before(q.From) {
		return "", nil, ErrUnscoped
	}
	bind := map[string]string{}
	param := func(prefix, value string) string {
		if name, ok := bind[prefix+value]; ok {
			return name
		}
		name := prefix + strconv.Itoa(len(bind))
		p[name] = hex.EncodeToString([]byte(value))
		ref := "unhex({" + name + ":String})"
		bind[prefix+value] = ref
		return ref
	}
	var tenants, machines, all []string
	levels := make([][]string, ScopeLevels)
	seenTenant, seenMachine := map[string]bool{}, map[string]bool{}
	for i, w := range q.Windows {
		if w.SandboxID == "" || len(w.Tenants) == 0 || len(w.Tenants) > 2 || !validTime(w.From) || !validTime(w.To) || w.To.Before(w.From) {
			return "", nil, ErrUnscoped
		}
		machine := param("m", w.SandboxID)
		if !seenMachine[machine] {
			seenMachine[machine] = true
			machines = append(machines, machine)
		}
		var ts []string
		for _, t := range w.Tenants {
			if t == "" {
				return "", nil, ErrUnscoped
			}
			ref := param("t", t)
			ts = append(ts, ref)
			if !seenTenant[ref] {
				seenTenant[ref] = true
				tenants = append(tenants, ref)
			}
		}
		n := strconv.Itoa(i)
		p["wf"+n] = strconv.FormatInt(w.From.UnixNano(), 10)
		p["wt"+n] = strconv.FormatInt(w.To.UnixNano(), 10)
		clause := "(sandbox_id = " + machine + " AND tenant_id IN (" + strings.Join(ts, ",") + ")" +
			" AND ts >= fromUnixTimestamp64Nano({wf" + n + ":Int64}) AND ts <= fromUnixTimestamp64Nano({wt" + n + ":Int64}))"
		all = append(all, clause)
		for l := 0; l < ScopeLevels; l++ {
			if w.Levels&(1<<l) != 0 {
				levels[l] = append(levels[l], clause)
			}
		}
	}
	p["from"] = strconv.FormatInt(q.From.UnixNano(), 10)
	p["to"] = strconv.FormatInt(q.To.UnixNano(), 10)
	scope := "tenant_id IN (" + strings.Join(tenants, ",") + ") AND sandbox_id IN (" + strings.Join(machines, ",") + ")" +
		" AND expires_at > now() AND ts >= fromUnixTimestamp64Nano({from:Int64}) AND ts <= fromUnixTimestamp64Nano({to:Int64})" +
		" AND source <> 'shell' AND stream <> 'shell'" +
		" AND (" + strings.Join(all, " OR ") + ")"
	out := make([]string, ScopeLevels)
	for l, cs := range levels {
		out[l] = "0"
		if len(cs) > 0 {
			out[l] = "(" + strings.Join(cs, " OR ") + ")"
		}
	}
	return scope, out, nil
}

func (q ScopeQuery) match(p clickhouse.Parameters) (string, error) {
	if len(q.Search) > ScopeSearchBytes || !utf8.ValidString(q.Search) || strings.IndexByte(q.Search, 0) >= 0 {
		return "", ErrBadCursor
	}
	match := "1"
	if q.ErrorsOnly {
		match = "(level = 'error' OR stream = 'stderr')"
	}
	if q.Search != "" {
		p["search"] = hex.EncodeToString([]byte(q.Search))
		match += " AND positionCaseInsensitiveUTF8(line, unhex({search:String})) > 0"
	}
	return match, nil
}

const scopeSettings = " SETTINGS max_execution_time = 3, timeout_overflow_mode = 'throw', max_memory_usage = 536870912," +
	" max_threads = 2, log_queries = 0"

// scopeContext raises the parser limits for one scoped read: a history page
// at the window cap is one ordered subquery per (tenant, machine).
func scopeContext(ctx context.Context, p clickhouse.Parameters) context.Context {
	return clickhouse.Context(ctx, clickhouse.WithParameters(p), clickhouse.WithSettings(clickhouse.Settings{
		"max_query_size":            8 << 20,
		"max_ast_elements":          1_000_000,
		"max_expanded_ast_elements": 2_000_000,
	}))
}

const scopeColumns = "ts, sandbox_id, block_id, seq, toString(stream) AS stream_name, toString(source) AS source_name," +
	" toString(level) AS level_name, line, ingested_at"

// scopeGroup is every window of one (tenant, machine) pair. Every stored
// line has exactly one pair, so a line is read by at most one group, however
// the windows overlap.
type scopeGroup struct {
	tenant, machine string
	windows         []ScopeWindow
}

func (q ScopeQuery) groups() ([]scopeGroup, error) {
	if len(q.Windows) == 0 {
		return nil, ErrEmptyScope
	}
	if !validTime(q.From) || !validTime(q.To) || q.To.Before(q.From) {
		return nil, ErrUnscoped
	}
	index := map[[2]string]int{}
	var out []scopeGroup
	for _, w := range q.Windows {
		if w.SandboxID == "" || len(w.Tenants) == 0 || len(w.Tenants) > 2 || !validTime(w.From) || !validTime(w.To) || w.To.Before(w.From) {
			return nil, ErrUnscoped
		}
		for _, t := range w.Tenants {
			if t == "" {
				return nil, ErrUnscoped
			}
			key := [2]string{t, w.SandboxID}
			i, ok := index[key]
			if !ok {
				i = len(out)
				index[key] = i
				out = append(out, scopeGroup{tenant: t, machine: w.SandboxID})
			}
			out[i].windows = append(out[i].windows, w)
		}
	}
	slices.SortFunc(out, func(a, b scopeGroup) int {
		if c := strings.Compare(a.machine, b.machine); c != 0 {
			return c
		}
		return strings.Compare(a.tenant, b.tenant)
	})
	return out, nil
}

func hexParam(p clickhouse.Parameters, name, value string) string {
	p[name] = hex.EncodeToString([]byte(value))
	return "unhex({" + name + ":String})"
}

func nanoParam(p clickhouse.Parameters, name string, t time.Time) string {
	p[name] = strconv.FormatInt(t.UnixNano(), 10)
	return "fromUnixTimestamp64Nano({" + name + ":Int64})"
}

// scopeHistoryBatch bounds the subqueries of one history query: each holds
// its own read buffers, so a page over many machines runs as several
// queries whose pages are merged in Go.
var scopeHistoryBatch = 64

// history builds one page as a union of per-(tenant, machine) subqueries.
// Each has equality on the sort-key prefix and orders by the rest of the key
// in reverse, so ClickHouse reads it in order and stops after a page; the
// outer query re-sorts the union on the whole cursor tuple.
func (q ScopeQuery) history(p clickhouse.Parameters, match string, groups []scopeGroup) (string, error) {
	c := q.Cursor
	if c != nil && (!validTime(c.TS) || c.SandboxID == "" || c.BlockID == "" || len(c.BlockID) > 128 || len(c.SandboxID) > 255) {
		return "", ErrBadCursor
	}
	if c != nil {
		nanoParam(p, "cts", c.TS)
		p["cseq"] = strconv.FormatUint(uint64(c.Seq), 10)
		hexParam(p, "cb", c.BlockID)
	}
	var subs []string
	for gi, g := range groups {
		from, to := g.windows[0].From, g.windows[0].To
		var ranges []string
		for wi, w := range g.windows {
			if w.From.Before(from) {
				from = w.From
			}
			if w.To.After(to) {
				to = w.To
			}
			n := strconv.Itoa(gi) + "_" + strconv.Itoa(wi)
			ranges = append(ranges, "(ts >= "+nanoParam(p, "wf"+n, w.From)+" AND ts <= "+nanoParam(p, "wt"+n, w.To)+")")
		}
		if from.Before(q.From) {
			from = q.From
		}
		if to.After(q.To) {
			to = q.To
		}
		if to.Before(from) {
			continue
		}
		n := strconv.Itoa(gi)
		where := "tenant_id = " + hexParam(p, "t"+n, g.tenant) + " AND sandbox_id = " + hexParam(p, "m"+n, g.machine) +
			" AND ts >= " + nanoParam(p, "gf"+n, from) + " AND ts <= " + nanoParam(p, "gt"+n, to) +
			" AND (" + strings.Join(ranges, " OR ") + ")" +
			" AND expires_at > now() AND source <> 'shell' AND stream <> 'shell' AND " + match
		if c != nil {
			// The outer order is (ts, sandbox_id, block_id, seq) descending.
			// sandbox_id is fixed here, so the tuple test reduces to ts for
			// another machine.
			switch strings.Compare(g.machine, c.SandboxID) {
			case 0:
				where += " AND ts <= fromUnixTimestamp64Nano({cts:Int64}) AND (ts, block_id, seq) < (fromUnixTimestamp64Nano({cts:Int64}), unhex({cb:String}), {cseq:UInt32})"
			case -1:
				where += " AND ts <= fromUnixTimestamp64Nano({cts:Int64})"
			default:
				where += " AND ts < fromUnixTimestamp64Nano({cts:Int64})"
			}
		}
		subs = append(subs, "(SELECT "+scopeColumns+" FROM "+table+" WHERE "+where+
			fmt.Sprintf(" ORDER BY ts DESC, block_id DESC, seq DESC LIMIT %d)", ScopePageLimit+1))
	}
	if len(subs) == 0 {
		return "", ErrEmptyScope
	}
	return "SELECT ts, sandbox_id, block_id, seq, stream_name, source_name, level_name, line, ingested_at FROM (" +
		strings.Join(subs, " UNION ALL ") + ")" +
		fmt.Sprintf(" ORDER BY ts DESC, sandbox_id DESC, block_id DESC, seq DESC LIMIT %d", ScopePageLimit+1), nil
}

// live builds one live page: lines ingested in (Since, Through] after the
// cursor, with ts no older than Since minus ScopeLiveLag, so a poll reads
// minutes of data, never the whole window.
func (q ScopeQuery) live(p clickhouse.Parameters, match string) (string, error) {
	scope, _, err := q.predicate(p)
	if err != nil {
		return "", err
	}
	if !validTime(q.Through) || q.Since.After(q.Through) {
		return "", ErrBadCursor
	}
	floor := q.Since.Add(-ScopeLiveLag)
	if floor.Before(q.From) {
		floor = q.From
	}
	p["since"] = strconv.FormatInt(q.Since.UnixMicro(), 10)
	p["through"] = strconv.FormatInt(q.Through.UnixMicro(), 10)
	query := "SELECT " + scopeColumns + " FROM " + table + " WHERE " + scope + " AND " + match +
		" AND ts >= " + nanoParam(p, "livefloor", floor) +
		" AND ingested_at > fromUnixTimestamp64Micro({since:Int64}) AND ingested_at <= fromUnixTimestamp64Micro({through:Int64})"
	if c := q.LiveAfter; c != nil {
		if !validTime(c.Ingested) || !validTime(c.TS) || c.SandboxID == "" || c.BlockID == "" || len(c.BlockID) > 128 || len(c.SandboxID) > 255 {
			return "", ErrBadCursor
		}
		p["lci"] = strconv.FormatInt(c.Ingested.UnixMicro(), 10)
		p["lcseq"] = strconv.FormatUint(uint64(c.Seq), 10)
		query += " AND (ingested_at, sandbox_id, ts, block_id, seq) > (fromUnixTimestamp64Micro({lci:Int64}), " +
			hexParam(p, "lcm", c.SandboxID) + ", " + nanoParam(p, "lcts", c.TS) + ", " + hexParam(p, "lcb", c.BlockID) + ", {lcseq:UInt32})"
	}
	return query + fmt.Sprintf(" ORDER BY ingested_at ASC, sandbox_id ASC, ts ASC, block_id ASC, seq ASC LIMIT %d", ScopePageLimit+1), nil
}

func (q ScopeQuery) liveQuery() (string, clickhouse.Parameters, error) {
	p := clickhouse.Parameters{}
	match, err := q.match(p)
	if err != nil {
		return "", nil, err
	}
	query, err := q.live(p, match)
	if err != nil {
		return "", nil, err
	}
	return query + scopeSettings, p, nil
}

// historyQueries splits a history page into batches of subqueries.
func (q ScopeQuery) historyQueries() ([]string, []clickhouse.Parameters, error) {
	groups, err := q.groups()
	if err != nil {
		return nil, nil, err
	}
	if len(q.Windows) > ScopeMaxWindows {
		return nil, nil, ErrUnscoped
	}
	var queries []string
	var params []clickhouse.Parameters
	for start := 0; start < len(groups); start += scopeHistoryBatch {
		p := clickhouse.Parameters{}
		match, err := q.match(p)
		if err != nil {
			return nil, nil, err
		}
		query, err := q.history(p, match, groups[start:min(start+scopeHistoryBatch, len(groups))])
		if errors.Is(err, ErrEmptyScope) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		queries, params = append(queries, query+scopeSettings), append(params, p)
	}
	if len(queries) == 0 {
		return nil, nil, ErrEmptyScope
	}
	return queries, params, nil
}

func (s *ClickHouseStore) scopeRows(ctx context.Context, sqlText string, params clickhouse.Parameters) ([]ScopeLine, error) {
	rows, err := s.conn.Query(scopeContext(ctx, params), sqlText)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ScopeLine
	for rows.Next() {
		var l ScopeLine
		if err := rows.Scan(&l.TS, &l.SandboxID, &l.BlockID, &l.Seq, &l.Stream, &l.Source, &l.Level, &l.Line, &l.IngestedAt); err != nil {
			return nil, err
		}
		l.TS, l.IngestedAt = l.TS.UTC(), l.IngestedAt.UTC()
		l.ID = scopeLineID(l)
		out = append(out, l)
	}
	return out, rows.Err()
}

// historyOrder is the page order: (ts, sandbox_id, block_id, seq) descending.
func historyOrder(a, b ScopeLine) int {
	if c := b.TS.Compare(a.TS); c != 0 {
		return c
	}
	if c := strings.Compare(b.SandboxID, a.SandboxID); c != 0 {
		return c
	}
	if c := strings.Compare(b.BlockID, a.BlockID); c != 0 {
		return c
	}
	return cmp.Compare(b.Seq, a.Seq)
}

// QueryScope runs one bounded page.
func (s *ClickHouseStore) QueryScope(ctx context.Context, q ScopeQuery) (ScopePage, error) {
	var rows []ScopeLine
	if !q.Since.IsZero() {
		sqlText, params, err := q.liveQuery()
		if errors.Is(err, ErrEmptyScope) {
			return ScopePage{Rows: []ScopeLine{}}, nil
		}
		if err != nil {
			return ScopePage{}, err
		}
		if rows, err = s.scopeRows(ctx, sqlText, params); err != nil {
			return ScopePage{}, err
		}
	} else {
		queries, params, err := q.historyQueries()
		if errors.Is(err, ErrEmptyScope) {
			return ScopePage{Rows: []ScopeLine{}}, nil
		}
		if err != nil {
			return ScopePage{}, err
		}
		for i := range queries {
			batch, err := s.scopeRows(ctx, queries[i], params[i])
			if err != nil {
				return ScopePage{}, err
			}
			rows = append(rows, batch...)
		}
		if len(queries) > 1 {
			slices.SortFunc(rows, historyOrder)
		}
	}
	page := ScopePage{Rows: rows}
	if page.Rows == nil {
		page.Rows = []ScopeLine{}
	}
	if len(page.Rows) > ScopePageLimit {
		page.Rows, page.More = page.Rows[:ScopePageLimit], true
	}
	return page, nil
}

// scopeCountSQL counts every level in one read. The windows travel as the
// external table scope_windows, one row per (tenant, machine) with its
// ranges and level bits, so the text never grows with the scope and every
// line joins exactly one row; a line counts at a level when any of its
// row's ranges at that level holds its ts.
const scopeCountSQL = `SELECT countIf(bitAnd(lv, 1) != 0), countIf(bitAnd(lv, 2) != 0), countIf(bitAnd(lv, 4) != 0), countIf(bitAnd(lv, 8) != 0)
 FROM (SELECT arrayReduce('groupBitOr', arrayMap((f, u, v) -> if(s.ts >= f AND s.ts <= u, v, toUInt8(0)), w.fs, w.us, w.lvs)) AS lv
  FROM ` + table + ` AS s INNER JOIN scope_windows AS w ON s.tenant_id = w.tenant_id AND s.sandbox_id = w.sandbox_id
  WHERE s.tenant_id IN (SELECT tenant_id FROM scope_windows) AND s.sandbox_id IN (SELECT sandbox_id FROM scope_windows)
  AND s.expires_at > now() AND s.ts >= fromUnixTimestamp64Nano({from:Int64}) AND s.ts <= fromUnixTimestamp64Nano({to:Int64})
  AND s.source <> 'shell' AND s.stream <> 'shell' AND `

// CountScope counts matching lines per level in one read over the union of
// the windows, so every level is counted over the same visible set.
func (s *ClickHouseStore) CountScope(ctx context.Context, q ScopeQuery) ([ScopeLevels]uint64, error) {
	var out [ScopeLevels]uint64
	groups, err := q.groups()
	if errors.Is(err, ErrEmptyScope) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if len(q.Windows) > ScopeMaxCountWindows {
		return out, ErrUnscoped
	}
	p := clickhouse.Parameters{}
	match, err := q.match(p)
	if err != nil {
		return out, err
	}
	p["from"] = strconv.FormatInt(q.From.UnixNano(), 10)
	p["to"] = strconv.FormatInt(q.To.UnixNano(), 10)
	windows, err := ext.NewTable("scope_windows",
		ext.Column("tenant_id", "String"), ext.Column("sandbox_id", "String"),
		ext.Column("fs", "Array(DateTime64(9, 'UTC'))"), ext.Column("us", "Array(DateTime64(9, 'UTC'))"),
		ext.Column("lvs", "Array(UInt8)"))
	if err != nil {
		return out, err
	}
	for _, g := range groups {
		var fs, us []time.Time
		var lvs []uint8
		for _, w := range g.windows {
			fs, us, lvs = append(fs, w.From.UTC()), append(us, w.To.UTC()), append(lvs, w.Levels)
		}
		if err := windows.Append(g.tenant, g.machine, fs, us, lvs); err != nil {
			return out, err
		}
	}
	ctx = clickhouse.Context(scopeContext(ctx, p), clickhouse.WithExternalTable(windows))
	err = s.conn.QueryRow(ctx, scopeCountSQL+match+")"+scopeSettings).Scan(&out[0], &out[1], &out[2], &out[3])
	return out, err
}

// scopeLineID is stable for one stored line and names its machine, so two
// machines' blocks never collide.
func scopeLineID(l ScopeLine) string {
	return l.SandboxID + "." + l.BlockID + "." + strconv.FormatUint(uint64(l.Seq), 10)
}
