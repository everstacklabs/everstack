package traces

import (
	"context"
	"fmt"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/google/uuid"

	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/query"
	"github.com/everstacklabs/everstack/internal/query/handlers/logtenant"
)

// GetTraceLogsQuery retrieves the OTLP log records correlated to a trace.
type GetTraceLogsQuery struct {
	query.BaseQuery
	TraceID   string `json:"trace_id"`
	SessionID string `json:"session_id"`
}

// NewGetTraceLogsQuery builds a GetTraceLogsQuery. sessionID is optional and
// only used as a correlation fallback for log records that carry no trace id.
func NewGetTraceLogsQuery(traceID, sessionID string) *GetTraceLogsQuery {
	return &GetTraceLogsQuery{
		BaseQuery: query.BaseQuery{
			ID:        uuid.New().String(),
			Timestamp: time.Now(),
		},
		TraceID:   traceID,
		SessionID: sessionID,
	}
}

func (q GetTraceLogsQuery) QueryType() string { return "GetTraceLogs" }

func (q GetTraceLogsQuery) Validate() error {
	if q.TraceID == "" {
		return fmt.Errorf("trace_id cannot be empty")
	}
	return nil
}

// TraceLogsHandler answers GetTraceLogsQuery from the otel_logs table. It is a
// generic, per-record view (unlike the gateway-specific LogsQueryHandler), so it
// works for any OTLP log source, including coding agents like Claude Code whose
// log events carry no correlation_id and aren't tagged log_category=operational.
type TraceLogsHandler struct {
	conn clickhouse.Conn
}

func NewTraceLogsHandler(conn clickhouse.Conn) *TraceLogsHandler {
	return &TraceLogsHandler{conn: conn}
}

func (h *TraceLogsHandler) QueryType() string { return "GetTraceLogs" }

// traceLogsLimit caps records returned for a single trace. A long agent session
// can emit thousands of log events; this keeps the response bounded.
const traceLogsLimit = 2000

func (h *TraceLogsHandler) Handle(ctx context.Context, q query.Query) (interface{}, error) {
	lq, ok := q.(*GetTraceLogsQuery)
	if !ok {
		return nil, fmt.Errorf("invalid query type for TraceLogsHandler")
	}

	// Logs are tenant-private. A missing tenant must never match unscoped logs.
	tenantID := database.TenantSchemaFromContext(ctx)
	if tenantID == "" {
		return []query.TraceLogReadModel{}, nil
	}

	tenantClause, tenantArgs := logtenant.Predicate(tenantID)
	matches := "TraceId = ?"
	args := append(tenantArgs, lq.TraceID)

	// Legacy correlation and session matches must have no explicit trace id
	// and fall within this trace's window, since either id can be reused.
	from, to, correlationID, hasWindow := h.traceMetadata(ctx, lq.TraceID, tenantID)
	if correlationID != "" && hasWindow {
		matches += " OR (TraceId = '' AND LogAttributes['correlation_id'] = ? AND Timestamp BETWEEN fromUnixTimestamp64Nano(?) AND fromUnixTimestamp64Nano(?))"
		args = append(args, correlationID, from.UnixNano(), to.UnixNano())
	}
	if lq.SessionID != "" && hasWindow {
		matches += " OR (TraceId = '' AND (LogAttributes['session.id'] = ? OR LogAttributes['session_id'] = ? OR LogAttributes['gen_ai.conversation.id'] = ?) AND Timestamp BETWEEN fromUnixTimestamp64Nano(?) AND fromUnixTimestamp64Nano(?))"
		args = append(args, lq.SessionID, lq.SessionID, lq.SessionID, from.UnixNano(), to.UnixNano())
	}
	where := tenantClause + " AND (" + matches + ")"

	sqlQuery := fmt.Sprintf(`
		SELECT Timestamp, SeverityText, SeverityNumber, Body, SpanId, ScopeName, ServiceName, LogAttributes
		FROM otel_logs
		WHERE %s
		ORDER BY Timestamp ASC
		LIMIT %d
	`, where, traceLogsLimit)

	rows, err := h.conn.Query(ctx, sqlQuery, args...)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		logger.WithFields("trace_id", lq.TraceID, "error", err.Error()).Error("failed to query trace logs")
		return nil, fmt.Errorf("failed to query trace logs: %w", err)
	}
	defer rows.Close()

	out := make([]query.TraceLogReadModel, 0)
	for rows.Next() {
		var (
			m      query.TraceLogReadModel
			sevNum uint8 // SeverityNumber is UInt8 in otel_logs
		)
		if err := rows.Scan(
			&m.Timestamp,
			&m.SeverityText,
			&sevNum,
			&m.Body,
			&m.SpanID,
			&m.ScopeName,
			&m.ServiceName,
			&m.Attributes,
		); err != nil {
			logger.WithFields("error", err.Error()).Warn("failed to scan trace log row")
			continue
		}
		m.SeverityNumber = int32(sevNum)
		out = append(out, m)
	}

	return out, nil
}

// traceMetadata returns the root span's correlation id and the trace's time
// range padded by five minutes for the legacy fallbacks. Missing spans or failed
// lookups leave only the direct TraceId match enabled.
func (h *TraceLogsHandler) traceMetadata(ctx context.Context, traceID, tenantID string) (from, to time.Time, correlationID string, ok bool) {
	clause, targs := tenantBridgeFilter(tenantID)
	correlation := correlationSQL()
	sqlQuery := fmt.Sprintf("SELECT min(Timestamp), max(addNanoseconds(Timestamp, toInt64(Duration))), argMaxIf(%s, Timestamp, ParentSpanId = '' AND %s != '') FROM otel_traces WHERE TraceId = ? AND %s HAVING count() > 0", correlation, correlation, clause)
	args := append([]interface{}{traceID}, targs...)

	row := h.conn.QueryRow(ctx, sqlQuery, args...)
	if err := row.Scan(&from, &to, &correlationID); err != nil {
		return time.Time{}, time.Time{}, "", false
	}
	if from.IsZero() || to.IsZero() {
		return time.Time{}, time.Time{}, correlationID, false
	}
	return from.Add(-5 * time.Minute), to.Add(5 * time.Minute), correlationID, true
}
