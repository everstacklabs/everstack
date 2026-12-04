package issues

import (
	"context"
	"errors"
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
	HTTPStatus, ErrorType, Retryable                 string
	UniqueStatuses, UniqueErrorTypes, UniqueMessages uint64
	Fingerprint                                      string
	Title                                            string
	Signature                                        string
	Category                                         string
	Count                                            int64
	FirstSeen                                        time.Time
	LastSeen                                         time.Time
	Provider                                         string
	Model                                            string
	SampleTraceIDs                                   []string
	// Spark is a fixed-width occurrence histogram across the window (oldest to
	// newest) for the inline list sparkline.
	Spark []int32
	// PreviousCount is the occurrences in [scanStart, from): the previous
	// window of equal length, clipped to the retention start.
	PreviousCount int64
	// Providers and Environments are every non-empty value seen on the
	// group's events in the window, sorted.
	Providers    []string
	Environments []string
	// Where is a span name the group failed in during the window (for an
	// SDK-captured error, the observation name): where it happens when no
	// provider says so.
	Where string
	// Labels are set by the service from Postgres, not read here.
	Labels []string
}

// errNoTenant is returned by reads called without a tenant. The SQL guards
// match nothing for an empty tenant as well; this makes the failure loud.
var errNoTenant = errors.New("issues: tenant id required")

// sparkBuckets is the number of columns in a list-row sparkline.
const sparkBuckets = 24

// sparkExpr builds a ClickHouse aggregate that produces a fixed-width
// occurrence histogram for the [from,to] window. Each row contributes a 1 to
// its time bucket; sumForEach sums those vectors element-wise across the group.
// The numeric bounds are server-computed (not user input), so inlining them is
// safe and keeps the bucket arithmetic out of the bound-arg list.
//
// mask, when not empty, is a boolean expression a row must satisfy to count
// (the list scan also reads the previous window, which must not pile into the
// first bucket).
func sparkExpr(from, to time.Time, mask string) string {
	width := int64(to.Sub(from).Seconds()) / int64(sparkBuckets)
	if width < 1 {
		width = 1
	}
	fromUnix := from.Unix()
	cond := ""
	if mask != "" {
		cond = "(" + mask + ") AND "
	}
	return fmt.Sprintf(
		`sumForEach(arrayMap(i -> toUInt32(%sleast(greatest(intDiv(toInt64(toUnixTimestamp(Timestamp)) - %d, %d), 0), %d) = i), range(%d)))`,
		cond, fromUnix, width, sparkBuckets-1, sparkBuckets,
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
//  2. ERROR-level custom observations in otel_custom_observations: the spans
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
	return issueSourceOpts(tenantID, from, to, sourceOpts{dedupe: true})
}

// propagationSlack widens the failed-children lookup past the window edges,
// so a parent inside the window whose failed child started just after it is
// still recognised as the same failure.
const propagationSlack = time.Hour

// sourceOpts tunes the error-event source.
type sourceOpts struct {
	// dedupe drops failed parents that only propagate a failed child (see
	// issueSource). The first-seen lookback skips it: a dropped parent with
	// the same message has the same fingerprint as its child and starts at
	// most microseconds earlier, and the lookup is the expensive part of a
	// long scan.
	dedupe bool
	// sdkOnly keeps only the SDK-captured branch (otel_custom_observations).
	sdkOnly bool
}

// chEnvironment reads the deployment environment of an otel_traces row.
const chEnvironment = `coalesce(nullIf(ResourceAttributes['deployment.environment'], ''), nullIf(ResourceAttributes['deployment.environment.name'], ''), '')`

// sdkErrorRows projects ERROR-level SDK observations onto the otel_traces
// error columns (plus TenantId, for scoping). The SpanAttributes map is the
// observation's JSON metadata plus its model, so the classifier, provider
// and model resolution and tag reads work unchanged.
const sdkErrorRows = `(SELECT
			TenantId,
			StartTime AS Timestamp, TraceId, ObservationId AS SpanId,
			ParentObservationId AS ParentSpanId, Name AS SpanName,
			'STATUS_CODE_ERROR' AS StatusCode, StatusMessage,
			toInt64(Duration) AS Duration,
			mapUpdate(
				CAST(JSONExtractKeysAndValues(Metadata, 'String') AS Map(String, String)),
				map('llm.model', Model)
			) AS SpanAttributes,
			JSONExtractString(Metadata, 'deployment.environment') AS Env
		FROM otel_custom_observations
		WHERE Level = 'ERROR')`

// issueSourceOpts builds the error-event source. Both branches project the
// same columns, including Env (the deployment environment). An empty tenant
// matches nothing in either branch.
func issueSourceOpts(tenantID string, from, to time.Time, o sourceOpts) (string, []interface{}) {
	tenantClause, tenantArgs := tenantBridgeFilter(tenantID)

	b1 := `SELECT
			Timestamp, TraceId, SpanId, ParentSpanId, SpanName,
			toString(StatusCode) AS StatusCode, StatusMessage,
			toInt64(Duration) AS Duration, SpanAttributes,
			` + chEnvironment + ` AS Env
		FROM otel_traces
		WHERE ` + errorStatusClause + ` AND SpanAttributes['everstack.feature'] != 'issues.explain'
			AND ` + tenantClause + ` AND Timestamp >= ? AND Timestamp < ?`
	args := make([]interface{}, 0, 2*len(tenantArgs)+7)
	if !o.sdkOnly {
		args = append(args, tenantArgs...)
		args = append(args, from, to)
		if o.dedupe {
			// A parent is the same failure as a failed child when it has no
			// message of its own or the same message. The lookup yields, per
			// failed child, (trace, parent, child message) and (trace, parent,
			// '\0'); a parent's key is its own message, or '\0' when it has
			// none, so one IN covers both cases.
			b1 += `
			AND (TraceId, SpanId, if(` + chRawMessage + ` = '', '\0', ` + chRawMessage + `)) NOT IN (
				SELECT TraceId, ParentSpanId, arrayJoin([` + chRawMessage + `, '\0'])
				FROM otel_traces
				WHERE ` + errorStatusClause + ` AND SpanAttributes['everstack.feature'] != 'issues.explain'
					AND ` + tenantClause + ` AND Timestamp >= ? AND Timestamp < ?
					AND ParentSpanId != '')`
			args = append(args, tenantArgs...)
			args = append(args, from.Add(-propagationSlack), to.Add(propagationSlack))
		}
	}

	// Branch 2: SDK-captured errors. Its rows are built by sdkErrorRows so
	// the propagation dedupe below can read the same columns.
	b2 := `SELECT * FROM ` + sdkErrorRows + ` WHERE TenantId = ? AND TenantId != '' AND Timestamp >= ? AND Timestamp < ?`
	args = append(args, tenantID, from, to)
	if o.dedupe {
		// Nested SDK spans fail at every level (Node withSpan records ERROR
		// on each span the error passes through), so the branch 1 rule
		// applies here too, over ParentObservationId: a failed parent whose
		// failed child has the same message, or which has none of its own,
		// is that failure propagating. Tenant-scoped, with the same slack.
		b2 += `
			AND (TraceId, SpanId, if(` + chRawMessage + ` = '', '\0', ` + chRawMessage + `)) NOT IN (
				SELECT TraceId, ParentSpanId, arrayJoin([` + chRawMessage + `, '\0'])
				FROM ` + sdkErrorRows + `
				WHERE TenantId = ? AND TenantId != '' AND Timestamp >= ? AND Timestamp < ?
					AND ParentSpanId != '')`
		args = append(args, tenantID, from.Add(-propagationSlack), to.Add(propagationSlack))
	}
	b2 = `SELECT * EXCEPT (TenantId) FROM (` + b2 + `)`

	if o.sdkOnly {
		return "(" + b2 + ")", args
	}
	return "(" + b1 + " UNION ALL " + b2 + ")", args
}

// MaxListGroups caps how many issue groups one list read aggregates. Status
// lives in Postgres, so the service filters and paginates over these groups;
// a tenant with more distinct failures in the window sees the top ones by
// count and the response says the total is a lower bound.
const MaxListGroups = 2000

// Retention is the raw span retention. First seen, is_new and the previous
// window are only read inside it.
const Retention = 30 * 24 * time.Hour

// Sort orders for the list read. SortUsers ranks by events in ClickHouse
// (users are not known there), so the MaxListGroups cap keeps the top groups
// by events; the service then orders every matched group by users before
// paging.
const (
	SortEvents = "events"
	SortUsers  = "users"
	SortNewest = "newest"
	SortRecent = "recent"
)

// AggQuery is one aggregation read over a window.
type AggQuery struct {
	// The window, half-open: [From, To).
	From, To time.Time
	// RetentionStart is the oldest instant the trace store still holds
	// (now minus Retention). Passed in, not read from the clock, so reads are
	// reproducible.
	RetentionStart time.Time
	// Query is a case-insensitive substring of the error message.
	Query string
	// Fingerprint restricts the read to one group (GetIssue).
	Fingerprint string
	// Sort is one of the Sort* constants; empty means SortEvents.
	Sort string
	// SDKOnly reads only the SDK-captured branch, so every count (window,
	// previous window, first seen) covers SDK-captured events only. The SDK
	// sheet's "received N errors from your code" needs exactly that; a group
	// that also fails through the gateway still counts, with its SDK events.
	SDKOnly bool
	Limit   int
}

// windows derives the scan ranges of an aggregation read. The current and
// previous windows are read in one scan over [scanStart, To); scanStart is
// From minus the window length, clipped to the retention start. First seen
// also looks at [RetentionStart, scanStart), without the propagation dedupe.
func (q AggQuery) windows() (scanStart time.Time, lookback bool) {
	scanStart = q.From.Add(-q.To.Sub(q.From))
	if scanStart.Before(q.RetentionStart) {
		scanStart = q.RetentionStart
	}
	if scanStart.After(q.From) {
		scanStart = q.From
	}
	return scanStart, q.RetentionStart.Before(scanStart)
}

// retentionEdgeSlack absorbs clock skew between the client that picked the
// window and this server. A "last 30 days" window from a client a few
// seconds ahead would otherwise start just after the retention start, and
// every issue would read as first seen inside it.
const retentionEdgeSlack = time.Hour

// PreviousWindowComplete reports whether the previous window of equal length
// lies inside the retention (within retentionEdgeSlack), so its count can be
// compared. The response reports this (previous_window_complete) because a
// cut-off previous window would otherwise read as a drop to zero, and every
// issue as new or spiking.
func PreviousWindowComplete(from, to, retentionStart time.Time) bool {
	return !from.Add(-to.Sub(from)).Before(retentionStart.Add(-retentionEdgeSlack))
}

// NewIsKnowable reports whether "first seen inside the window" can be told
// apart from "first seen before it": only when at least retentionEdgeSlack of
// retention precedes the window. On a window that starts at the retention
// start nothing earlier can be read, so is_new is false rather than true for
// every issue.
func NewIsKnowable(from, retentionStart time.Time) bool {
	return from.After(retentionStart.Add(retentionEdgeSlack))
}

// chNanos renders a server-computed instant as a ClickHouse DateTime64(9)
// literal. Inlined (not bound) so the per-row window test can sit in the
// projection without reordering the bound arguments.
func chNanos(t time.Time) string {
	return fmt.Sprintf("fromUnixTimestamp64Nano(toInt64(%d))", t.UnixNano())
}

// ListIssues aggregates issue groups for a window, ordered by q.Sort, at most
// q.Limit of them. Each group carries its previous-window count and its first
// seen over the retention, computed in the same read, so ordering by first
// seen happens before the cap.
func (s *CHStore) ListIssues(ctx context.Context, tenantID string, q AggQuery) ([]IssueAgg, error) {
	if tenantID == "" {
		return nil, errNoTenant
	}
	if q.Limit <= 0 || q.Limit > MaxListGroups {
		q.Limit = 100
	}
	scanStart, lookback := q.windows()
	src, args := issueSourceOpts(tenantID, scanStart, q.To, sourceOpts{dedupe: true, sdkOnly: q.SDKOnly})
	cur := "Timestamp >= " + chNanos(q.From)

	where := "1"
	if q.Query != "" {
		where += " AND positionCaseInsensitive(msg, ?) > 0"
		args = append(args, q.Query)
	}
	if q.Fingerprint != "" {
		where += " AND fp = ?"
		args = append(args, q.Fingerprint)
	}

	firstSeen := "w.scan_first"
	join := ""
	if lookback {
		old, oldArgs := issueSourceOpts(tenantID, q.RetentionStart, scanStart, sourceOpts{sdkOnly: q.SDKOnly})
		oldWhere := ""
		if q.Fingerprint != "" {
			oldWhere = "WHERE fp = ?"
			oldArgs = append(oldArgs, q.Fingerprint)
		}
		join = fmt.Sprintf(`
		LEFT JOIN (
			SELECT fp, min(Timestamp) AS first_old, toUInt8(1) AS hit
			FROM (SELECT %s AS fp, Timestamp FROM %s)
			%s
			GROUP BY fp
		) AS o ON o.fp = w.fingerprint`, chFingerprint, old, oldWhere)
		args = append(args, oldArgs...)
		firstSeen = "if(o.hit = 1, least(o.first_old, w.scan_first), w.scan_first)"
	}

	order := "w.cnt DESC, w.fingerprint"
	switch q.Sort {
	case SortNewest:
		order = "first_seen DESC, w.cnt DESC, w.fingerprint"
	case SortRecent:
		order = "w.last_seen DESC, w.cnt DESC, w.fingerprint"
	}

	sql := fmt.Sprintf(`
		SELECT
			w.fingerprint, w.latest.1, w.signature, w.category, w.cnt, w.prev,
			%s AS first_seen,
			w.last_seen, w.latest.4, w.latest.5, w.samples, w.spark, w.providers, w.envs, w.latest.6,
			w.latest.2, w.latest.3, w.latest.7, w.uniq_status, w.uniq_error, w.uniq_messages
		FROM (
			SELECT
				fp AS fingerprint,
				argMaxIf(tuple(msg, http_status, err_type, prov, mdl, SpanName, retryable), Timestamp, cur) AS latest,
				anyIf(sig, cur) AS signature,
				anyIf(cat, cur) AS category,
				toInt64(countIf(cur)) AS cnt,
				toInt64(countIf(NOT cur)) AS prev,
				min(Timestamp) AS scan_first,
				maxIf(Timestamp, cur) AS last_seen,
				groupUniqArrayIf(5)(TraceId, cur) AS samples,
				%s AS spark,
				arraySort(groupUniqArrayIf(prov, cur AND prov != '')) AS providers,
				arraySort(groupUniqArrayIf(Env, cur AND Env != '')) AS envs,
				uniqIf(diagnosis_status, cur) AS uniq_status,
				uniqIf(diagnosis_error, cur) AS uniq_error,
				uniqIf(replaceRegexpAll(raw_message, '[0-9]+', '<n>'), cur) AS uniq_messages
			FROM (
				SELECT Timestamp, TraceId, Env, SpanName,
					%s AS fp, %s AS msg, %s AS sig, %s AS cat, %s AS prov, %s AS mdl,
					%s AS cur,
					%s AS http_status, %s AS err_type, SpanAttributes['error.retryable'] AS retryable,
					%s AS diagnosis_status, %s AS diagnosis_error,
					%s AS raw_message
				FROM %s
			)
			WHERE %s
			GROUP BY fp
			HAVING cnt > 0
		) AS w%s
		ORDER BY %s
		LIMIT ?`,
		firstSeen, sparkExpr(q.From, q.To, "cur"),
		chFingerprint, chErrorMessage, chSignature, chCategory, chProvider, chModel, cur,
		chHTTPStatus, chErrorType, chDiagnosisStatus, chDiagnosisErrorType, chRawMessage,
		src, where, join, order)
	args = append(args, q.Limit)

	rows, err := s.conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("issues list query: %w", err)
	}
	defer rows.Close()

	previousOK := PreviousWindowComplete(q.From, q.To, q.RetentionStart)
	var out []IssueAgg
	for rows.Next() {
		var a IssueAgg
		var spark []uint32
		if err := rows.Scan(&a.Fingerprint, &a.Title, &a.Signature, &a.Category, &a.Count, &a.PreviousCount,
			&a.FirstSeen, &a.LastSeen, &a.Provider, &a.Model, &a.SampleTraceIDs, &spark,
			&a.Providers, &a.Environments, &a.Where, &a.HTTPStatus, &a.ErrorType, &a.Retryable,
			&a.UniqueStatuses, &a.UniqueErrorTypes, &a.UniqueMessages); err != nil {
			return nil, fmt.Errorf("issues list scan: %w", err)
		}
		a.Spark = make([]int32, len(spark))
		for i, v := range spark {
			a.Spark[i] = int32(v)
		}
		if !previousOK {
			// A previous window cut by the retention would read as a drop
			// to nothing; report nothing instead.
			a.PreviousCount = 0
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// GetIssue returns a single issue group by fingerprint for a window, with the
// same previous count and first seen as the list.
func (s *CHStore) GetIssue(ctx context.Context, tenantID, fingerprint string, from, to, retentionStart time.Time) (*IssueAgg, error) {
	if fingerprint == "" {
		return nil, nil
	}
	aggs, err := s.ListIssues(ctx, tenantID, AggQuery{
		From: from, To: to, RetentionStart: retentionStart, Fingerprint: fingerprint, Limit: 1,
	})
	if err != nil || len(aggs) == 0 {
		return nil, err
	}
	return &aggs[0], nil
}

// FirstOccurrenceAfter returns an issue's first occurrence strictly after
// t, read over [max(t, retentionStart), to), or the zero time when there is
// none. The timeline's "regressed" event: the first occurrence after the
// issue was resolved. Like the first-seen lookback it skips the propagation
// dedupe: a propagating parent has its child's fingerprint and starts at
// most microseconds earlier, so the minimum barely moves, and the dedupe is
// the expensive part of a long scan.
func (s *CHStore) FirstOccurrenceAfter(ctx context.Context, tenantID, fingerprint string, t, retentionStart, to time.Time) (time.Time, error) {
	if fingerprint == "" || tenantID == "" {
		return time.Time{}, nil
	}
	from := t
	if from.Before(retentionStart) {
		from = retentionStart
	}
	if !to.After(from) {
		return time.Time{}, nil
	}
	src, args := issueSourceOpts(tenantID, from, to, sourceOpts{})
	args = append(args, fingerprint)
	sql := fmt.Sprintf(`
		SELECT count(), min(Timestamp)
		FROM %s
		WHERE %s = ? AND Timestamp > %s`, src, chFingerprint, chNanos(t))
	var (
		n  uint64
		at time.Time
	)
	if err := s.conn.QueryRow(ctx, sql, args...).Scan(&n, &at); err != nil {
		return time.Time{}, fmt.Errorf("issues first-after query: %w", err)
	}
	if n == 0 {
		return time.Time{}, nil
	}
	return at.UTC(), nil
}

// ExceptionEventStacktrace reads exception.stacktrace from the span's OTel
// "exception" event, for a latest event whose attributes carry none. A point
// read: one span, by trace id (bloom-indexed), span id and its exact start
// time (the partition key). An SDK-captured event has no otel_traces row and
// reads empty.
func (s *CHStore) ExceptionEventStacktrace(ctx context.Context, tenantID, traceID, spanID string, ts time.Time) (string, error) {
	if traceID == "" || spanID == "" || tenantID == "" {
		return "", nil
	}
	tenantClause, tenantArgs := tenantBridgeFilter(tenantID)
	sql := `
		SELECT Events.Attributes[indexOf(Events.Name, 'exception')]['exception.stacktrace']
		FROM otel_traces
		WHERE TraceId = ? AND SpanId = ? AND Timestamp = ` + chNanos(ts) + ` AND ` + tenantClause + `
		LIMIT 1`
	args := append([]interface{}{traceID, spanID}, tenantArgs...)
	rows, err := s.conn.Query(ctx, sql, args...)
	if err != nil {
		return "", fmt.Errorf("issues exception-event query: %w", err)
	}
	defer rows.Close()
	if !rows.Next() {
		return "", rows.Err()
	}
	var st string
	if err := rows.Scan(&st); err != nil {
		return "", fmt.Errorf("issues exception-event scan: %w", err)
	}
	return st, nil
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
	KeyName, AgentName, AgentID string
	SpanID                      string
	ParentSpanID                string
	Name                        string
	StatusCode                  string
	StatusMessage               string
	Timestamp                   time.Time
	DurationMs                  float64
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
		SELECT SpanId, ParentSpanId, SpanName, toString(StatusCode), StatusMessage, Timestamp, toInt64(Duration),
			SpanAttributes['provider.api_key_name'], SpanAttributes['agent.name'], SpanAttributes['agent.id']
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
		if err := rows.Scan(&c.SpanID, &c.ParentSpanID, &c.Name, &c.StatusCode, &c.StatusMessage, &c.Timestamp, &durNs, &c.KeyName, &c.AgentName, &c.AgentID); err != nil {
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

// UsersQuery scopes a users read: the window and the same source options
// and message search as the list read it counts users for.
type UsersQuery struct {
	From, To time.Time
	Query    string
	SDKOnly  bool
}

// GroupUsers counts exact distinct end users per group, and across all the
// groups together, for the given fingerprints, in one read. A user counts
// for a group when any span (or SDK observation) of one of the group's
// failing traces in the window carries a user id: the same rule as
// AffectedUsers. The failing traces come from the same source as the list
// (SDK-only and the message search included). Both sides of the trace join
// are tenant-scoped, because SDK trace ids are chosen by the caller and two
// tenants can share one.
//
// The failing traces are referenced once, as the join's right side: a
// "TraceId IN (failing)" prefilter on the user side re-evaluates that
// subquery per reference and measured 2.5x slower on the preview fixture.
func (s *CHStore) GroupUsers(ctx context.Context, tenantID string, q UsersQuery, fingerprints []string) (map[string]int64, int64, error) {
	out := make(map[string]int64, len(fingerprints))
	if tenantID == "" {
		return nil, 0, errNoTenant
	}
	if len(fingerprints) == 0 {
		return out, 0, nil
	}
	tenantClause, tenantArgs := tenantBridgeFilter(tenantID)
	src, srcArgs := issueSourceOpts(tenantID, q.From, q.To, sourceOpts{dedupe: true, sdkOnly: q.SDKOnly})
	failing := `SELECT DISTINCT fp, TraceId
			FROM (SELECT ` + chFingerprint + ` AS fp, ` + chErrorMessage + ` AS msg, TraceId FROM ` + src + `)
			WHERE fp IN (` + placeholders(len(fingerprints)) + `)`
	failArgs := append([]interface{}{}, srcArgs...)
	for _, fp := range fingerprints {
		failArgs = append(failArgs, fp)
	}
	if q.Query != "" {
		failing += ` AND positionCaseInsensitive(msg, ?) > 0`
		failArgs = append(failArgs, q.Query)
	}
	sql := `
		WITH f AS (` + failing + `)
		SELECT f.fp AS fp, toInt64(uniqExact(t.u)) AS users
		FROM (
			SELECT TraceId, ` + userExpr + ` AS u
			FROM otel_traces
			WHERE ` + tenantClause + ` AND Timestamp >= ? AND Timestamp < ? AND u != ''
			UNION ALL
			SELECT TraceId, ` + userExpr + ` AS u
			FROM (
				SELECT TraceId, CAST(JSONExtractKeysAndValues(Metadata, 'String') AS Map(String, String)) AS SpanAttributes
				FROM otel_custom_observations
				WHERE TenantId = ? AND TenantId != '' AND StartTime >= ? AND StartTime < ?
			)
			WHERE u != ''
		) AS t
		INNER JOIN f ON t.TraceId = f.TraceId
		GROUP BY GROUPING SETS ((f.fp), ())`
	// Spans are read an hour either side of the window so a trace that
	// started before it still contributes its root.
	lo, hi := q.From.Add(-time.Hour), q.To.Add(time.Hour)
	args := append([]interface{}{}, failArgs...)
	args = append(args, tenantArgs...)
	args = append(args, lo, hi, tenantID, lo, hi)
	rows, err := s.conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("issues group-users query: %w", err)
	}
	defer rows.Close()
	var total int64
	for rows.Next() {
		var fp string
		var n int64
		if err := rows.Scan(&fp, &n); err != nil {
			return nil, 0, fmt.Errorf("issues group-users scan: %w", err)
		}
		// The grand-total grouping set comes back with the default (empty)
		// fingerprint; a real group never has one.
		if fp == "" {
			total = n
			continue
		}
		out[fp] = n
	}
	return out, total, rows.Err()
}
