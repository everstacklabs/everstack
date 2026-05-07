package traces

import (
	"context"
	"fmt"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/query"
)

// OutcomeDashboardHandler queries aggregated outcome KPIs from otel_trace_scores.
type OutcomeDashboardHandler struct {
	conn clickhouse.Conn
}

func NewOutcomeDashboardHandler(conn clickhouse.Conn) *OutcomeDashboardHandler {
	return &OutcomeDashboardHandler{conn: conn}
}

func (h *OutcomeDashboardHandler) QueryType() string {
	return "GetOutcomeDashboard"
}

func (h *OutcomeDashboardHandler) Handle(ctx context.Context, q query.Query) (interface{}, error) {
	oq, ok := q.(*OutcomeDashboardQuery)
	if !ok {
		return nil, fmt.Errorf("invalid query type for OutcomeDashboardHandler")
	}

	tenantID := database.TenantSchemaFromContext(ctx)
	if tenantID == "" {
		// Fail closed — see metrics_dashboard.go for rationale.
		return OutcomeDashboardResult{}, nil
	}

	whereConditions := []string{"Timestamp >= ?", "Timestamp <= ?", "Source = 'EVAL'", "Environment = ?"}
	args := []interface{}{oq.StartTime, oq.EndTime, tenantID}

	if oq.AgentID != "" {
		whereConditions = append(whereConditions, "ObservationId = ?")
		args = append(args, oq.AgentID)
	}

	where := joinConditions(whereConditions)

	// ── KPI aggregates ──────────────────────────────────────────────
	kpiSQL := fmt.Sprintf(`
		SELECT
			countIf(Name = 'task_completion.finished' AND BooleanValue = 1)
				/ greatest(countIf(Name = 'task_completion.finished'), 1) as task_completion_rate,
			ifNotFinite(avgIf(NumericValue, Name = 'tool_quality.success_rate'), 0)   as tool_success_rate,
			countIf(Name = 'policy.compliant' AND BooleanValue = 1)
				/ greatest(countIf(Name = 'policy.compliant'), 1)          as policy_compliance_rate,
			1 - (countIf(Name = 'loop_health.looping' AND BooleanValue = 1)
				/ greatest(countIf(Name = 'loop_health.looping'), 1))      as loop_health_rate,
			ifNotFinite(avgIf(NumericValue, Name = 'task_completion.efficiency'), 0)  as iteration_efficiency,
			ifNotFinite(avgIf(NumericValue, Name = 'sandbox_hygiene.exit_code_rate'), 0) as sandbox_success_rate,
			uniqExact(TraceId)                                                     as total_evaluations,
			uniqExactIf(JSONExtractString(Metadata, 'session_id'),
				JSONExtractString(Metadata, 'session_id') != '')           as unique_sessions
		FROM otel_trace_scores
		WHERE %s
	`, where)

	rows, err := h.conn.Query(ctx, kpiSQL, args...)
	if err != nil {
		logger.WithError(err).Error("outcome dashboard: KPI query failed")
		return nil, fmt.Errorf("outcome dashboard KPI query: %w", err)
	}
	defer rows.Close()

	result := OutcomeDashboardResult{}
	if rows.Next() {
		if err := rows.Scan(
			&result.TaskCompletionRate,
			&result.ToolSuccessRate,
			&result.PolicyComplianceRate,
			&result.LoopHealthRate,
			&result.IterationEfficiency,
			&result.SandboxSuccessRate,
			&result.TotalEvaluations,
			&result.UniqueSessions,
		); err != nil {
			logger.WithError(err).Error("outcome dashboard: KPI scan failed")
			return nil, fmt.Errorf("outcome dashboard KPI scan: %w", err)
		}
	}
	rows.Close()

	// ── Per-score breakdown ─────────────────────────────────────────
	scoreSQL := fmt.Sprintf(`
		SELECT
			Name                                                              as score_name,
			DataType                                                          as data_type,
			count()                                                           as cnt,
			ifNotFinite(avg(NumericValue), 0)                                 as mean,
			ifNotFinite(min(NumericValue), 0)                                 as mn,
			ifNotFinite(max(NumericValue), 0)                                 as mx,
			ifNotFinite(quantile(0.50)(NumericValue), 0)                      as p50,
			ifNotFinite(quantile(0.95)(NumericValue), 0)                      as p95,
			countIf(BooleanValue = 1) / greatest(count(), 1)                  as pass_rate
		FROM otel_trace_scores
		WHERE %s
		GROUP BY Name, DataType
		ORDER BY score_name ASC
	`, where)

	scoreRows, err := h.conn.Query(ctx, scoreSQL, args...)
	if err != nil {
		logger.WithError(err).Error("outcome dashboard: scores query failed")
		return nil, fmt.Errorf("outcome dashboard scores query: %w", err)
	}
	defer scoreRows.Close()

	for scoreRows.Next() {
		var s OutcomeScoreSummary
		if err := scoreRows.Scan(
			&s.ScoreName, &s.DataType, &s.Count,
			&s.Mean, &s.Min, &s.Max, &s.P50, &s.P95, &s.PassRate,
		); err != nil {
			logger.WithError(err).Warn("outcome dashboard: score row scan failed")
			continue
		}
		result.Scores = append(result.Scores, s)
	}

	if result.Scores == nil {
		result.Scores = []OutcomeScoreSummary{}
	}

	return result, nil
}
