package loghistory

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ClickHouse/clickhouse-go/v2"
)

const (
	ScopePageLimit   = 500
	ScopeSearchBytes = 256
	// ScopeMaxWindows bounds one predicate. Callers refuse larger scopes.
	ScopeMaxWindows = 800
	// ScopeLevels is the number of count levels a window can carry.
	ScopeLevels = 4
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
// reads by ingestion time in (Since, Through].
type ScopeQuery struct {
	Windows        []ScopeWindow
	From, To       time.Time
	Since, Through time.Time
	Cursor         *ScopeCursor
	Search         string
	ErrorsOnly     bool
}

// ScopeCursor is a keyset position. It carries the machine because several
// machines share one page.
type ScopeCursor struct {
	TS        time.Time
	SandboxID string
	BlockID   string
	Seq       uint32
}

// ScopeLine is the public projection: no command, session, exit code or
// raw block id. Shell output is never read at scope.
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

func (q ScopeQuery) build() (string, clickhouse.Parameters, error) {
	p := clickhouse.Parameters{}
	scope, _, err := q.predicate(p)
	if err != nil {
		return "", nil, err
	}
	match, err := q.match(p)
	if err != nil {
		return "", nil, err
	}
	live := !q.Since.IsZero()
	query := "SELECT ts, sandbox_id, block_id, seq, toString(stream), toString(source), toString(level), line, ingested_at FROM " +
		table + " WHERE " + scope + " AND " + match
	if live {
		if !validTime(q.Through) || q.Since.After(q.Through) {
			return "", nil, ErrBadCursor
		}
		p["since"] = strconv.FormatInt(q.Since.UnixMicro(), 10)
		p["through"] = strconv.FormatInt(q.Through.UnixMicro(), 10)
		query += " AND ingested_at > fromUnixTimestamp64Micro({since:Int64}) AND ingested_at <= fromUnixTimestamp64Micro({through:Int64})"
		query += fmt.Sprintf(" ORDER BY ingested_at ASC, sandbox_id ASC, ts ASC, block_id ASC, seq ASC LIMIT %d", ScopePageLimit+1)
		return query + scopeSettings, p, nil
	}
	if c := q.Cursor; c != nil {
		if !validTime(c.TS) || c.SandboxID == "" || c.BlockID == "" || len(c.BlockID) > 128 || len(c.SandboxID) > 255 {
			return "", nil, ErrBadCursor
		}
		p["cts"] = strconv.FormatInt(c.TS.UnixNano(), 10)
		p["cseq"] = strconv.FormatUint(uint64(c.Seq), 10)
		p["cm"] = hex.EncodeToString([]byte(c.SandboxID))
		p["cb"] = hex.EncodeToString([]byte(c.BlockID))
		query += " AND ts <= fromUnixTimestamp64Nano({cts:Int64})" +
			" AND (ts, sandbox_id, block_id, seq) < (fromUnixTimestamp64Nano({cts:Int64}), unhex({cm:String}), unhex({cb:String}), {cseq:UInt32})"
	}
	query += fmt.Sprintf(" ORDER BY ts DESC, sandbox_id DESC, block_id DESC, seq DESC LIMIT %d", ScopePageLimit+1)
	return query + scopeSettings, p, nil
}

// QueryScope runs one bounded page.
func (s *ClickHouseStore) QueryScope(ctx context.Context, q ScopeQuery) (ScopePage, error) {
	sqlText, params, err := q.build()
	if errors.Is(err, ErrEmptyScope) {
		return ScopePage{Rows: []ScopeLine{}}, nil
	}
	if err != nil {
		return ScopePage{}, err
	}
	rows, err := s.conn.Query(clickhouse.Context(ctx, clickhouse.WithParameters(params)), sqlText)
	if err != nil {
		return ScopePage{}, err
	}
	defer rows.Close()
	page := ScopePage{Rows: []ScopeLine{}}
	for rows.Next() {
		if len(page.Rows) == ScopePageLimit {
			page.More = true
			break
		}
		var l ScopeLine
		if err := rows.Scan(&l.TS, &l.SandboxID, &l.BlockID, &l.Seq, &l.Stream, &l.Source, &l.Level, &l.Line, &l.IngestedAt); err != nil {
			return ScopePage{}, err
		}
		l.TS, l.IngestedAt = l.TS.UTC(), l.IngestedAt.UTC()
		l.ID = scopeLineID(l)
		page.Rows = append(page.Rows, l)
	}
	return page, rows.Err()
}

// CountScope counts matching lines per level in one read over the union of
// the windows, so every level is counted over the same visible set.
func (s *ClickHouseStore) CountScope(ctx context.Context, q ScopeQuery) ([ScopeLevels]uint64, error) {
	var out [ScopeLevels]uint64
	p := clickhouse.Parameters{}
	scope, levels, err := q.predicate(p)
	if errors.Is(err, ErrEmptyScope) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	match, err := q.match(p)
	if err != nil {
		return out, err
	}
	sqlText := "SELECT countIf(" + levels[0] + "), countIf(" + levels[1] + "), countIf(" + levels[2] + "), countIf(" + levels[3] + ")" +
		" FROM " + table + " WHERE " + scope + " AND " + match + scopeSettings
	err = s.conn.QueryRow(clickhouse.Context(ctx, clickhouse.WithParameters(p)), sqlText).Scan(&out[0], &out[1], &out[2], &out[3])
	return out, err
}

// scopeLineID is stable for one stored line and names its machine, so two
// machines' blocks never collide.
func scopeLineID(l ScopeLine) string {
	return l.SandboxID + "." + l.BlockID + "." + strconv.FormatUint(uint64(l.Seq), 10)
}
