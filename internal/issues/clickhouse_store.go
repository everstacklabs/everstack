package issues

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/everstacklabs/everstack/internal/telemetry/otelstatus"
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
	// Spark is a fixed-width occurrence histogram across the window (oldest to
	// newest) for the inline list sparkline.
	Spark []int32
}

// sparkBuckets is the number of columns in a list-row sparkline.
const sparkBuckets = 24

// sparkExpr builds a ClickHouse aggregate that produces a fixed-width
// occurrence histogram for the [from,to] window. Each row contributes a 1 to
// its time bucket; sumForEach sums those vectors element-wise across the group.
// The numeric bounds are server-computed (not user input), so inlining them is
// safe and keeps the bucket arithmetic out of the bound-arg list.
func sparkExpr(from, to time.Time) string {
	width := int64(to.Sub(from).Seconds()) / int64(sparkBuckets)
	if width < 1 {
		width = 1
	}
	fromUnix := from.Unix()
	return fmt.Sprintf(
		`sumForEach(arrayMap(i -> toUInt32(least(greatest(intDiv(toInt64(toUnixTimestamp(Timestamp)) - %d, %d), 0), %d) = i), range(%d)))`,
		fromUnix, width, sparkBuckets-1, sparkBuckets,
	)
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
// spelling the writer used. The predicate itself now lives in
// internal/telemetry/otelstatus so every reader of otel_traces shares one
// definition; this alias is kept because the SQL below reads better with a
// short local name.
var errorStatusClause = otelstatus.IsError(otelstatus.Column)

// issueSource is the unioned, tenant- and time-scoped set of error events that
// feed the issue aggregation. The window is half-open, [from, to), like every
// other observability read.
//
// One failure usually marks a chain of spans as failed: the provider call,
// then the gateway, agent or workflow span wrapping it. A failed span whose
// failed child says the same thing (the same message, or the parent has none)
// is that failure propagating, not a second one, so it is not an occurrence:
// one failure counts once, under the span where it happened. A wrapper with a
// message of its own ("workflow aborted after 3 retries") still counts as its
// own issue. In prod data on 2026-11-30 every failed parent/child pair carried
// the same message, so this only removed double counting. It has two branches:
//
//  1. Native OTEL error spans in otel_traces (gateway-proxied LLM failures,
//     or any customer OTLP export).
//  2. ERROR-level custom observations in otel_custom_observations — the spans
//     our SDKs record via traces.span()/withSpan() (auto-captured on a thrown
//     exception) and client.capture_exception(). This is what lets a customer
//     "create" an issue straight from their app code without proxying through
//     the gateway.
//
// Both branches project the SAME column set so the outer aggregation treats
// them uniformly. For branch 2 we synthesize a SpanAttributes map from the
// observation's JSON Metadata plus its Model column, so the LLM-aware
// classifier (chCategory), provider/model resolution and tag distributions all
// work without special-casing. Tenant and time filters are pushed INTO each
// branch (each references its own tenant column), so the outer query must not
// re-scope — that also keeps the per-branch tenant isolation intact.
func issueSource(tenantID string, from, to time.Time) (string, []interface{}) {
	return issueSourceOpts(tenantID, from, to, true)
}

// propagationSlack widens the failed-children lookup past the window edges,
// so a parent inside the window whose failed child started just after it is
// still recognised as the same failure.
const propagationSlack = time.Hour

// issueSourceOpts builds the error-event source. dedupe drops failed parents
// that only propagate a failed child (see issueSource); FirstSeen skips it,
// because a dropped parent has the same fingerprint as its child and starts
// at most microseconds earlier, and the lookup is the expensive part of a
// 30-day scan.
func issueSourceOpts(tenantID string, from, to time.Time, dedupe bool) (string, []interface{}) {
	tenantClause, tenantArgs := tenantBridgeFilter(tenantID)

	b1 := `SELECT
			Timestamp, TraceId, SpanId, ParentSpanId, SpanName,
			toString(StatusCode) AS StatusCode, StatusMessage,
			toInt64(Duration) AS Duration, SpanAttributes
		FROM otel_traces
		WHERE ` + errorStatusClause + ` AND ` + tenantClause + ` AND Timestamp >= ? AND Timestamp < ?`
	args := make([]interface{}, 0, 2*len(tenantArgs)+7)
	args = append(args, tenantArgs...)
	args = append(args, from, to)
	if dedupe {
		// A parent is the same failure as a failed child when it has no
		// message of its own or the same message. The lookup yields, per
		// failed child, (trace, parent, child message) and (trace, parent,
		// '\0'); a parent's key is its own message, or '\0' when it has
		// none, so one IN covers both cases.
		b1 += `
			AND (TraceId, SpanId, if(` + chRawMessage + ` = '', '\0', ` + chRawMessage + `)) NOT IN (
				SELECT TraceId, ParentSpanId, arrayJoin([` + chRawMessage + `, '\0'])
				FROM otel_traces
				WHERE ` + errorStatusClause + ` AND ` + tenantClause + ` AND Timestamp >= ? AND Timestamp < ?
					AND ParentSpanId != '')`
		args = append(args, tenantArgs...)
		args = append(args, from.Add(-propagationSlack), to.Add(propagationSlack))
	}

	b2 := `SELECT
			StartTime AS Timestamp, TraceId, ObservationId AS SpanId,
			ParentObservationId AS ParentSpanId, Name AS SpanName,
			'STATUS_CODE_ERROR' AS StatusCode, StatusMessage,
			toInt64(Duration) AS Duration,
			mapUpdate(
				CAST(JSONExtractKeysAndValues(Metadata, 'String') AS Map(String, String)),
				map('llm.model', Model)
			) AS SpanAttributes
		FROM otel_custom_observations
		WHERE Level = 'ERROR' AND TenantId = ? AND StartTime >= ? AND StartTime < ?`
	args = append(args, tenantID, from, to)

	return "(" + b1 + " UNION ALL " + b2 + ")", args
}

// MaxListGroups caps how many issue groups one list read aggregates. Status
// lives in Postgres, so the service filters and paginates over these groups;
// a tenant with more distinct failures in the window sees the top ones by
// count and the response says the total is a lower bound.
const MaxListGroups = 2000

// firstSeenLookback is how far back FirstSeen looks for an issue's earliest
// occurrence: the raw span retention.
const firstSeenLookback = 30 * 24 * time.Hour

// ListIssues returns issue groups ranked by occurrence count for a window.
func (s *CHStore) ListIssues(ctx context.Context, tenantID string, from, to time.Time, queryText string, limit, offset int) ([]IssueAgg, error) {
	src, args := issueSource(tenantID, from, to)
	where := "1"
	if queryText != "" {
		where = "positionCaseInsensitive(" + chErrorMessage + ", ?) > 0"
		args = append(args, queryText)
	}
	if limit <= 0 || limit > MaxListGroups {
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
			groupUniqArray(5)(TraceId) AS samples,
			%s AS spark
		FROM %s
		WHERE %s
		GROUP BY fingerprint
		ORDER BY cnt DESC, fingerprint
		LIMIT ? OFFSET ?`,
		chFingerprint, chErrorMessage, chSignature, chCategory, chProvider, chModel, sparkExpr(from, to), src, where)
	args = append(args, limit, offset)

	rows, err := s.conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("issues list query: %w", err)
	}
	defer rows.Close()

	var out []IssueAgg
	for rows.Next() {
		var a IssueAgg
		var spark []uint32
		if err := rows.Scan(&a.Fingerprint, &a.Title, &a.Signature, &a.Category, &a.Count,
			&a.FirstSeen, &a.LastSeen, &a.Provider, &a.Model, &a.SampleTraceIDs, &spark); err != nil {
			return nil, fmt.Errorf("issues list scan: %w", err)
		}
		a.Spark = make([]int32, len(spark))
		for i, v := range spark {
			a.Spark[i] = int32(v)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// GetIssue returns a single issue group by fingerprint for a window.
func (s *CHStore) GetIssue(ctx context.Context, tenantID, fingerprint string, from, to time.Time) (*IssueAgg, error) {
	src, args := issueSource(tenantID, from, to)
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
			groupUniqArray(5)(TraceId) AS samples
		FROM %s
		WHERE %s = ?
		GROUP BY fingerprint
		LIMIT 1`,
		chFingerprint, chErrorMessage, chSignature, chCategory, chProvider, chModel, src, chFingerprint)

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
	src, args := issueSource(tenantID, from, to)
	args = append(args, fingerprint)
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	sql := fmt.Sprintf(`
		SELECT TraceId, SpanId, SpanName, Timestamp, %s AS message
		FROM %s
		WHERE %s = ?
		ORDER BY Timestamp DESC
		LIMIT ?`, chErrorMessage, src, chFingerprint)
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
	src, args := issueSource(tenantID, from, to)
	args = append(args, fingerprint)
	sql := fmt.Sprintf(`
		SELECT %s AS bucket, toInt64(count()) AS cnt
		FROM %s
		WHERE %s = ?
		GROUP BY bucket
		ORDER BY bucket ASC`, bucket, src, chFingerprint)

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

// ─── Detail enrichment (event-centric, Sentry-style) ─────────────────

// EventDetail is one representative event with its full captured attributes.
type EventDetail struct {
	TraceID    string
	SpanID     string
	Timestamp  time.Time
	Message    string
	Attributes map[string]string
}

// SpanCrumb is one span in the failing occurrence's trace (breadcrumb).
type SpanCrumb struct {
	SpanID        string
	ParentSpanID  string
	Name          string
	StatusCode    string
	StatusMessage string
	Timestamp     time.Time
	DurationMs    float64
}

// TagValue is one observed value of an attribute and its event count.
type TagValue struct {
	Value string
	Count int64
}

// TagDistribution is one attribute's value breakdown across an issue's events.
type TagDistribution struct {
	Key    string
	Total  int64
	Values []TagValue
}

// distTags are the attributes surfaced as distributions on an issue: a
// display key and the expression that reads it across attribute spellings.
var distTags = []struct{ Key, Expr string }{
	{"llm.provider", chProvider},
	{"llm.model", chModel},
	{"http.status_code", chHTTPStatus},
	{"error.type", chErrorType},
	{"http.method", `coalesce(nullIf(SpanAttributes['http.method'], ''), nullIf(SpanAttributes['http.request.method'], ''), '')`},
}

// LatestEvent returns the most recent error occurrence for an issue with its
// full attribute map, for the highlights panel.
func (s *CHStore) LatestEvent(ctx context.Context, tenantID, fingerprint string, from, to time.Time) (*EventDetail, error) {
	src, args := issueSource(tenantID, from, to)
	args = append(args, fingerprint)
	sql := fmt.Sprintf(`
		SELECT TraceId, SpanId, Timestamp, %s AS message, SpanAttributes
		FROM %s
		WHERE %s = ?
		ORDER BY Timestamp DESC
		LIMIT 1`, chErrorMessage, src, chFingerprint)

	rows, err := s.conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("issues latest-event query: %w", err)
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, rows.Err()
	}
	var e EventDetail
	e.Attributes = map[string]string{}
	if err := rows.Scan(&e.TraceID, &e.SpanID, &e.Timestamp, &e.Message, &e.Attributes); err != nil {
		return nil, fmt.Errorf("issues latest-event scan: %w", err)
	}
	return &e, nil
}

// Breadcrumbs returns every span of a trace (ordered oldest-first) as the
// breadcrumb chain into the failure. Scoped to the tenant for isolation.
func (s *CHStore) Breadcrumbs(ctx context.Context, tenantID, traceID string) ([]SpanCrumb, error) {
	if traceID == "" {
		return nil, nil
	}
	tenantClause, tenantArgs := tenantBridgeFilter(tenantID)
	sql := `
		SELECT SpanId, ParentSpanId, SpanName, toString(StatusCode), StatusMessage, Timestamp, toInt64(Duration)
		FROM otel_traces
		WHERE TraceId = ? AND ` + tenantClause + `
		ORDER BY Timestamp ASC
		LIMIT 100`
	args := []interface{}{traceID}
	args = append(args, tenantArgs...)

	rows, err := s.conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("issues breadcrumbs query: %w", err)
	}
	defer rows.Close()
	var out []SpanCrumb
	for rows.Next() {
		var c SpanCrumb
		// Duration is Int64 in otel_traces; scanning it as uint64 fails.
		var durNs int64
		if err := rows.Scan(&c.SpanID, &c.ParentSpanID, &c.Name, &c.StatusCode, &c.StatusMessage, &c.Timestamp, &durNs); err != nil {
			return nil, fmt.Errorf("issues breadcrumbs scan: %w", err)
		}
		c.DurationMs = float64(durNs) / 1e6
		out = append(out, c)
	}
	return out, rows.Err()
}

// TagDistributions returns value breakdowns for a fixed set of attributes
// across an issue's events, in one pass over the issue's events: each event
// contributes one (key, value) pair per tag, and LIMIT BY keeps the top
// values of each key.
func (s *CHStore) TagDistributions(ctx context.Context, tenantID, fingerprint string, from, to time.Time) ([]TagDistribution, error) {
	pairs := make([]string, 0, len(distTags))
	for _, tag := range distTags {
		pairs = append(pairs, fmt.Sprintf("('%s', %s)", tag.Key, tag.Expr))
	}
	src, args := issueSource(tenantID, from, to)
	sql := `
		SELECT kv.1 AS k, kv.2 AS v, toInt64(count()) AS c
		FROM (
			SELECT arrayJoin([` + strings.Join(pairs, ", ") + `]) AS kv
			FROM ` + src + `
			WHERE ` + chFingerprint + ` = ?
		)
		WHERE v != ''
		GROUP BY k, v
		ORDER BY k, c DESC, v
		LIMIT 8 BY k`
	args = append(args, fingerprint)

	rows, err := s.conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("issues tag-dist query: %w", err)
	}
	defer rows.Close()
	byKey := map[string]*TagDistribution{}
	for rows.Next() {
		var k string
		var tv TagValue
		if err := rows.Scan(&k, &tv.Value, &tv.Count); err != nil {
			return nil, fmt.Errorf("issues tag-dist scan: %w", err)
		}
		d := byKey[k]
		if d == nil {
			d = &TagDistribution{Key: k}
			byKey[k] = d
		}
		d.Total += tv.Count
		d.Values = append(d.Values, tv)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Keep the fixed display order.
	var out []TagDistribution
	for _, tag := range distTags {
		if d := byKey[tag.Key]; d != nil {
			out = append(out, *d)
		}
	}
	return out, nil
}

// FirstSeen returns, per fingerprint, the earliest occurrence within the raw
// span retention that ends at `to`. The list window decides which issues are
// shown and how often they happened; first seen and age must not be clipped
// to it, or every issue would look as old as the window.
func (s *CHStore) FirstSeen(ctx context.Context, tenantID string, fingerprints []string, to time.Time) (map[string]time.Time, error) {
	out := make(map[string]time.Time, len(fingerprints))
	if len(fingerprints) == 0 {
		return out, nil
	}
	src, args := issueSourceOpts(tenantID, to.Add(-firstSeenLookback), to, false)
	sql := fmt.Sprintf(`
		SELECT fingerprint, min(Timestamp)
		FROM (SELECT %s AS fingerprint, Timestamp FROM %s)
		WHERE fingerprint IN (%s)
		GROUP BY fingerprint`, chFingerprint, src, placeholders(len(fingerprints)))
	for _, fp := range fingerprints {
		args = append(args, fp)
	}
	rows, err := s.conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("issues first-seen query: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var fp string
		var ts time.Time
		if err := rows.Scan(&fp, &ts); err != nil {
			return nil, fmt.Errorf("issues first-seen scan: %w", err)
		}
		out[fp] = ts
	}
	return out, rows.Err()
}

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?, ", n), ", ")
}

// userExpr and sessionExpr read the end-user and session ids a span carries,
// across the attribute spellings the Traces list understands (semconv.go).
const userExpr = `coalesce(nullIf(SpanAttributes['trace.user_id'], ''), nullIf(SpanAttributes['user.id'], ''), nullIf(SpanAttributes['user_id'], ''), '')`
const sessionExpr = `coalesce(nullIf(SpanAttributes['trace.session_id'], ''), nullIf(SpanAttributes['gen_ai.conversation.id'], ''), nullIf(SpanAttributes['session.id'], ''), nullIf(SpanAttributes['session_id'], ''), nullIf(SpanAttributes['agent.session.id'], ''), '')`

// AffectedUsers counts the distinct end users and sessions in the traces an
// issue occurred in. User and session ids usually sit on the root span, not
// on the span that failed, so this reads every span of the failing traces.
// Spans are read an hour either side of the window so a trace that started
// before it still contributes its root.
func (s *CHStore) AffectedUsers(ctx context.Context, tenantID, fingerprint string, from, to time.Time) (users, sessions int64, err error) {
	src, srcArgs := issueSource(tenantID, from, to)
	tenantClause, tenantArgs := tenantBridgeFilter(tenantID)
	sql := `
		SELECT
			toInt64(uniqExactIf(u, u != '')),
			toInt64(uniqExactIf(sid, sid != ''))
		FROM (
			SELECT ` + userExpr + ` AS u, ` + sessionExpr + ` AS sid
			FROM otel_traces
			WHERE ` + tenantClause + `
				AND Timestamp >= ? AND Timestamp < ?
				AND TraceId IN (SELECT TraceId FROM ` + src + ` WHERE ` + chFingerprint + ` = ?)
			UNION ALL
			SELECT ` + userExpr + ` AS u, ` + sessionExpr + ` AS sid
			FROM ` + src + `
			WHERE ` + chFingerprint + ` = ?
		)`
	// The second branch covers SDK-captured errors, whose trace may exist only
	// in otel_custom_observations (their metadata is the attribute map).
	args := append([]interface{}{}, tenantArgs...)
	args = append(args, from.Add(-time.Hour), to.Add(time.Hour))
	args = append(args, srcArgs...)
	args = append(args, fingerprint)
	args = append(args, srcArgs...)
	args = append(args, fingerprint)
	if err := s.conn.QueryRow(ctx, sql, args...).Scan(&users, &sessions); err != nil {
		return 0, 0, fmt.Errorf("issues affected-users query: %w", err)
	}
	return users, sessions, nil
}
