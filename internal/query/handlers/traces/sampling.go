package traces

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

// TrafficFilter is the supported subset of trace search for live evaluations.
// Reject unknown fields. Silently broadening a filter could invoke a paid
// judge on traffic outside the population the user selected.
type TrafficFilter struct {
	Environment string   `json:"environment"`
	Model       string   `json:"model"`
	Provider    string   `json:"provider"`
	UserID      string   `json:"user_id"`
	SessionID   string   `json:"session_id"`
	ThreadID    string   `json:"thread_id"`
	Tags        []string `json:"tags"`
	Metadata    []string `json:"metadata"`
}

func ParseTrafficFilter(raw []byte) (TrafficFilter, error) {
	var f TrafficFilter
	if len(raw) == 0 {
		return f, nil
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if !json.Valid(raw) || len(raw) > 32768 || d.Decode(&f) != nil {
		return f, errors.New("use supported trace filters with text values, tags and metadata lists")
	}
	for _, tag := range f.Tags {
		if strings.TrimSpace(tag) == "" {
			return f, errors.New("provide a value for each tag")
		}
	}
	for _, m := range f.Metadata {
		if _, _, ok := splitMetadataPredicate(m); !ok {
			return f, errors.New("enter metadata as key=value")
		}
	}
	if len(f.Metadata)+len(f.Tags) > 50 {
		return f, errors.New("use at most 50 tags and metadata filters")
	}
	return f, nil
}

// AuxiliarySessionPrefix marks calls to judges and dataset/scorer generators.
// A live judge must never select its own requests on a subsequent pass.
const AuxiliarySessionPrefix = "evs-eval-aux-"

type TrafficSample struct {
	ID                         string
	At                         time.Time
	Input, Output, Environment string
}

// TrafficSamples filters after grouping so a model on a child span can match
// a request whose content and user identity live on the root. A microsecond
// cursor plus trace ID preserves ties when round-tripping through Postgres.
func TrafficSamples(ctx context.Context, conn driver.Conn, tenant string, filter TrafficFilter, start, after time.Time, afterID string) ([]TrafficSample, error) {
	if tenant == "" || start.IsZero() {
		return nil, errors.New("tenant and lookback start are required")
	}
	clause, args := tenantBridgeFilter(tenant)
	args = append(args, start.UnixMicro())
	having := []string{"sample_output != ''", "countIf(startsWith(" + sessionSQL() + ", ?)) = 0"}
	args = append(args, AuxiliarySessionPrefix)
	add := func(cond string, vs ...any) { having = append(having, cond); args = append(args, vs...) }
	if !after.IsZero() {
		add("tuple(toUnixTimestamp64Micro(sample_time),TraceId)>tuple(?,?)", after.UnixMicro(), afterID)
	}
	if v := filter.Environment; v != "" {
		add("countIf(ResourceAttributes['deployment.environment'] = ?)>0", v)
	}
	if v := filter.UserID; v != "" {
		add(rootPreferred(userSQL())+" = ?", v)
	}
	if v := filter.SessionID; v != "" {
		add(rootPreferred(sessionSQL())+" = ?", v)
	}
	if v := filter.ThreadID; v != "" {
		add("countIf(SpanAttributes['trace.thread_id'] = ?)>0", v)
	}
	if v := filter.Provider; v != "" {
		add("countIf("+providerSQL()+" = ?)>0", v)
	}
	if v := filter.Model; v != "" {
		add("countIf("+modelSQL()+" = ? OR SpanAttributes['model.requested'] = ? OR SpanAttributes['model.served'] = ? OR SpanAttributes['model.resolved'] = ?)>0", v, v, v, v)
	}
	for _, tag := range filter.Tags {
		add("countIf(has(JSONExtract(SpanAttributes['trace.tags'], 'Array(String)'), ?)) > 0", tag)
	}
	for _, pred := range filter.Metadata {
		k, v, ok := splitMetadataPredicate(pred)
		if !ok {
			return nil, errors.New("enter metadata as key=value")
		}
		add(traceMetadataMatch, k, k, v, k, k, v, k, v)
	}
	input, output := traceInputSQL(), traceOutputSQL()
	// The timestamp used for the cursor belongs to the response. A late
	// log-only span must not be able to reissue a paid evaluation.
	query := fmt.Sprintf(`SELECT TraceId,
        maxIf(Timestamp, %s != '') AS sample_time,
        %s AS sample_input, %s AS sample_output,
        %s AS sample_environment
        FROM otel_traces
        WHERE %s AND %s AND TraceId != '' AND Timestamp >= fromUnixTimestamp64Micro(?)
        GROUP BY TraceId
        HAVING %s
        ORDER BY toUnixTimestamp64Micro(sample_time), TraceId LIMIT 500`,
		output, rootPreferred(input), rootPreferred(output), rootPreferred("ResourceAttributes['deployment.environment']"),
		clause, HeartbeatExclusionSQL, strings.Join(having, " AND "))
	rows, err := conn.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var samples []TrafficSample
	for rows.Next() {
		var t TrafficSample
		if err := rows.Scan(&t.ID, &t.At, &t.Input, &t.Output, &t.Environment); err != nil {
			return nil, err
		}
		t.At = t.At.UTC().Truncate(time.Microsecond)
		samples = append(samples, t)
	}
	return samples, rows.Err()
}
