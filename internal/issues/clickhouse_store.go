package issues

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
)

// CHStore aggregates error spans in `otel_traces` into issue groups.
type CHStore struct {
	conn clickhouse.Conn
}

func NewCHStore(conn clickhouse.Conn) *CHStore {
	return &CHStore{conn: conn}
}

// IssueAgg is one issue group as computed from the trace store (no triage
// state; that is overlaid from Postgres by the service layer).
type IssueAgg struct {
	Fingerprint    string
	Title          string
	Signature      string
	Category       string
	Count          int64
	FirstSeen      time.Time
	LastSeen       time.Time
	Provider       string
	Model          string
	SampleTraceIDs []string
}

// Occurrence is a single failure instance within an issue.
type Occurrence struct {
	TraceID   string
	SpanID    string
	SpanName  string
	Timestamp time.Time
	Message   string
}

// TrendPoint is one bucket of an issue's occurrence sparkline.
type TrendPoint struct {
	Timestamp time.Time
	Count     int64
}

// errorStatusClause matches an error span regardless of which OTel-status
// spelling the writer used. The collector here writes the short "Error", while
// other parts of the codebase emit "ERROR" or the enum name
// "STATUS_CODE_ERROR"; ClickHouse "=" is case-sensitive, so we lower-case and
// compare against every known form.
const errorStatusClause = "lower(StatusCode) IN ('error', 'status_code_error')"

// baseWhere builds the shared WHERE clause: error spans, tenant-scoped, in window.
func baseWhere(tenantID string, from, to time.Time) (string, []interface{}) {
	tenantClause, tenantArgs := tenantBridgeFilter(tenantID)
	where := errorStatusClause + " AND " + tenantClause + " AND Timestamp >= ? AND Timestamp <= ?"
	args := []interface{}{}
	args = append(args, tenantArgs...)
	args = append(args, from, to)
	return where, args
}

// ListIssues returns issue groups ranked by occurrence count for a window.
func (s *CHStore) ListIssues(ctx context.Context, tenantID string, from, to time.Time, queryText string, limit, offset int) ([]IssueAgg, error) {
	where, args := baseWhere(tenantID, from, to)
	if queryText != "" {
		where += " AND positionCaseInsensitive(" + chErrorMessage + ", ?) > 0"
		args = append(args, queryText)
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	sql := fmt.Sprintf(`
		SELECT
			%s AS fingerprint,
			any(%s) AS title,
			any(%s) AS signature,
			any(%s) AS category,
			toInt64(count()) AS cnt,
			min(Timestamp) AS first_seen,
			max(Timestamp) AS last_seen,
			any(%s) AS provider,
			any(%s) AS model,
			arraySlice(groupUniqArray(TraceId), 1, 5) AS samples
		FROM otel_traces
		WHERE %s
		GROUP BY fingerprint
		ORDER BY cnt DESC
		LIMIT ? OFFSET ?`,
		chFingerprint, chErrorMessage, chSignature, chCategory, chProvider, chModel, where)
	args = append(args, limit, offset)

	rows, err := s.conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("issues list query: %w", err)
	}
	defer rows.Close()

	var out []IssueAgg
	for rows.Next() {
		var a IssueAgg
		if err := rows.Scan(&a.Fingerprint, &a.Title, &a.Signature, &a.Category, &a.Count,
			&a.FirstSeen, &a.LastSeen, &a.Provider, &a.Model, &a.SampleTraceIDs); err != nil {
			return nil, fmt.Errorf("issues list scan: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// GetIssue returns a single issue group by fingerprint for a window.
func (s *CHStore) GetIssue(ctx context.Context, tenantID, fingerprint string, from, to time.Time) (*IssueAgg, error) {
	where, args := baseWhere(tenantID, from, to)
	where += " AND " + chFingerprint + " = ?"
	args = append(args, fingerprint)
	sql := fmt.Sprintf(`
		SELECT
			%s AS fingerprint,
			any(%s) AS title,
			any(%s) AS signature,
			any(%s) AS category,
			toInt64(count()) AS cnt,
			min(Timestamp) AS first_seen,
			max(Timestamp) AS last_seen,
			any(%s) AS provider,
			any(%s) AS model,
			arraySlice(groupUniqArray(TraceId), 1, 5) AS samples
		FROM otel_traces
		WHERE %s
		GROUP BY fingerprint
		LIMIT 1`,
		chFingerprint, chErrorMessage, chSignature, chCategory, chProvider, chModel, where)

	rows, err := s.conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("issues get query: %w", err)
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, rows.Err()
	}
	var a IssueAgg
	if err := rows.Scan(&a.Fingerprint, &a.Title, &a.Signature, &a.Category, &a.Count,
		&a.FirstSeen, &a.LastSeen, &a.Provider, &a.Model, &a.SampleTraceIDs); err != nil {
		return nil, fmt.Errorf("issues get scan: %w", err)
	}
	return &a, nil
}

// Occurrences returns the most recent failure instances for an issue.
func (s *CHStore) Occurrences(ctx context.Context, tenantID, fingerprint string, from, to time.Time, limit int) ([]Occurrence, error) {
	where, args := baseWhere(tenantID, from, to)
	where += " AND " + chFingerprint + " = ?"
	args = append(args, fingerprint)
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	sql := fmt.Sprintf(`
		SELECT TraceId, SpanId, SpanName, Timestamp, %s AS message
		FROM otel_traces
		WHERE %s
		ORDER BY Timestamp DESC
		LIMIT ?`, chErrorMessage, where)
	args = append(args, limit)

	rows, err := s.conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("issues occurrences query: %w", err)
	}
	defer rows.Close()
	var out []Occurrence
	for rows.Next() {
		var o Occurrence
		if err := rows.Scan(&o.TraceID, &o.SpanID, &o.SpanName, &o.Timestamp, &o.Message); err != nil {
			return nil, fmt.Errorf("issues occurrences scan: %w", err)
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// Trend returns occurrence counts bucketed over the window for an issue.
func (s *CHStore) Trend(ctx context.Context, tenantID, fingerprint string, from, to time.Time, interval string) ([]TrendPoint, error) {
	bucket := "toStartOfHour(Timestamp)"
	switch strings.ToLower(interval) {
	case "day":
		bucket = "toStartOfDay(Timestamp)"
	case "minute":
		bucket = "toStartOfMinute(Timestamp)"
	case "", "hour":
		bucket = "toStartOfHour(Timestamp)"
	}
	where, args := baseWhere(tenantID, from, to)
	where += " AND " + chFingerprint + " = ?"
	args = append(args, fingerprint)
	sql := fmt.Sprintf(`
		SELECT %s AS bucket, toInt64(count()) AS cnt
		FROM otel_traces
		WHERE %s
		GROUP BY bucket
		ORDER BY bucket ASC`, bucket, where)

	rows, err := s.conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("issues trend query: %w", err)
	}
	defer rows.Close()
	var out []TrendPoint
	for rows.Next() {
		var p TrendPoint
		if err := rows.Scan(&p.Timestamp, &p.Count); err != nil {
			return nil, fmt.Errorf("issues trend scan: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
