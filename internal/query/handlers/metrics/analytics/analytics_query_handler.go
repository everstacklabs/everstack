package analytics

import (
	"context"
	"fmt"

	"github.com/jmoiron/sqlx"
	"github.com/everstacklabs/everstack/internal/lib/correlation"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/query"
	"github.com/everstacklabs/everstack/internal/query/handlers/gateway"
)

// AnalyticsQueryHandler handles analytics-related queries.
type AnalyticsQueryHandler struct {
	db *sqlx.DB
}

// NewAnalyticsQueryHandler creates a new analytics query handler.
func NewAnalyticsQueryHandler(db *sqlx.DB) *AnalyticsQueryHandler {
	return &AnalyticsQueryHandler{db: db}
}

// QueryType returns the query type this handler processes.
func (h *AnalyticsQueryHandler) QueryType() string {
	return "GetModelUsageStats"
}

// Handle processes a GetModelUsageStatsQuery and returns usage statistics.
func (h *AnalyticsQueryHandler) Handle(ctx context.Context, q query.Query) (interface{}, error) {
	statsQuery, ok := q.(*gateway.GetModelUsageStatsQuery)
	if !ok {
		return nil, fmt.Errorf("invalid query type, expected GetModelUsageStatsQuery")
	}

	correlationID := correlation.GetCorrelationID(ctx)

	logger.WithFields(
		"query_type", statsQuery.QueryType(),
		"provider", statsQuery.Provider,
		"model", statsQuery.Model,
		"group_by", statsQuery.GroupBy,
		"aggregator", statsQuery.Aggregator,
		"correlation_id", correlationID,
	).Debug("executing model usage stats query")

	// Build dynamic query based on parameters
	whereConditions := []string{"1=1"}
	args := []interface{}{}
	argIndex := 1

	if statsQuery.Provider != "" {
		whereConditions = append(whereConditions, fmt.Sprintf("provider = $%d", argIndex))
		args = append(args, statsQuery.Provider)
		argIndex++
	}

	if statsQuery.Model != "" {
		whereConditions = append(whereConditions, fmt.Sprintf("model = $%d", argIndex))
		args = append(args, statsQuery.Model)
		argIndex++
	}

	if !statsQuery.StartTime.IsZero() {
		whereConditions = append(whereConditions, fmt.Sprintf("period >= $%d", argIndex))
		args = append(args, statsQuery.StartTime)
		argIndex++
	}

	if !statsQuery.EndTime.IsZero() {
		whereConditions = append(whereConditions, fmt.Sprintf("period <= $%d", argIndex))
		args = append(args, statsQuery.EndTime)
		argIndex++
	}

	// Build the query
	baseQuery := `
	SELECT 
		provider,
		model,
		period,
		request_count,
		success_count,
		error_count,
		avg_latency_ms,
		min_latency_ms,
		max_latency_ms,
		total_tokens_used,
		total_cost,
		updated_at
	FROM everstack.model_usage_stats_view`

	whereClause := ""
	if len(whereConditions) > 1 {
		whereClause = " WHERE " + fmt.Sprintf("%s", whereConditions[1])
		for i := 2; i < len(whereConditions); i++ {
			whereClause += " AND " + whereConditions[i]
		}
	}

	orderBy := " ORDER BY period DESC"
	limit := ""
	if statsQuery.Limit > 0 {
		limit = fmt.Sprintf(" LIMIT %d", statsQuery.Limit)
	}
	if statsQuery.Offset > 0 {
		limit += fmt.Sprintf(" OFFSET %d", statsQuery.Offset)
	}

	fullQuery := baseQuery + whereClause + orderBy + limit

	// Execute query
	var results []query.ModelUsageStatsReadModel
	err := h.db.SelectContext(ctx, &results, fullQuery, args...)
	if err != nil {
		logger.WithFields(
			"query_type", statsQuery.QueryType(),
			"error", err.Error(),
			"correlation_id", correlationID,
		).Error("failed to execute model usage stats query")
		return nil, fmt.Errorf("failed to execute query: %w", err)
	}

	logger.WithFields(
		"query_type", statsQuery.QueryType(),
		"result_count", len(results),
		"correlation_id", correlationID,
	).Info("model usage stats query executed successfully")

	return results, nil
}

// ChatHistoryQueryHandler handles chat history queries.
type ChatHistoryQueryHandler struct {
	db *sqlx.DB
}

// NewChatHistoryQueryHandler creates a new chat history query handler.
func NewChatHistoryQueryHandler(db *sqlx.DB) *ChatHistoryQueryHandler {
	return &ChatHistoryQueryHandler{db: db}
}

// QueryType returns the query type this handler processes.
func (h *ChatHistoryQueryHandler) QueryType() string {
	return "GetChatHistory"
}

// Handle processes a GetChatHistoryQuery and returns chat sessions.
func (h *ChatHistoryQueryHandler) Handle(ctx context.Context, q query.Query) (interface{}, error) {
	historyQuery, ok := q.(*gateway.GetChatHistoryQuery)
	if !ok {
		return nil, fmt.Errorf("invalid query type, expected GetChatHistoryQuery")
	}

	correlationID := correlation.GetCorrelationID(ctx)

	logger.WithFields(
		"query_type", historyQuery.QueryType(),
		"aggregate_id", historyQuery.AggregateID,
		"user_id", historyQuery.UserID,
		"correlation_id", correlationID,
	).Debug("executing chat history query")

	// Build query conditions
	whereConditions := []string{"1=1"}
	args := []interface{}{}
	argIndex := 1

	if historyQuery.AggregateID != "" {
		whereConditions = append(whereConditions, fmt.Sprintf("id = $%d", argIndex))
		args = append(args, historyQuery.AggregateID)
		argIndex++
	}

	if historyQuery.UserID != "" {
		whereConditions = append(whereConditions, fmt.Sprintf("user_id = $%d", argIndex))
		args = append(args, historyQuery.UserID)
		argIndex++
	}

	if !historyQuery.StartTime.IsZero() {
		whereConditions = append(whereConditions, fmt.Sprintf("started_at >= $%d", argIndex))
		args = append(args, historyQuery.StartTime)
		argIndex++
	}

	if !historyQuery.EndTime.IsZero() {
		whereConditions = append(whereConditions, fmt.Sprintf("started_at <= $%d", argIndex))
		args = append(args, historyQuery.EndTime)
		argIndex++
	}

	// Build the query
	baseQuery := `
	SELECT 
		id,
		user_id,
		api_key,
		model,
		provider,
		message_count,
		tokens_used,
		started_at,
		completed_at,
		duration,
		success,
		error_code,
		error_message,
		metadata,
		correlation_id
	FROM everstack.chat_sessions_view`

	whereClause := ""
	if len(whereConditions) > 1 {
		whereClause = " WHERE " + fmt.Sprintf("%s", whereConditions[1])
		for i := 2; i < len(whereConditions); i++ {
			whereClause += " AND " + whereConditions[i]
		}
	}

	orderBy := " ORDER BY started_at DESC"
	limit := ""
	if historyQuery.Limit > 0 {
		limit = fmt.Sprintf(" LIMIT %d", historyQuery.Limit)
	}
	if historyQuery.Offset > 0 {
		limit += fmt.Sprintf(" OFFSET %d", historyQuery.Offset)
	}

	fullQuery := baseQuery + whereClause + orderBy + limit

	// Execute query
	var results []query.ChatSessionReadModel
	err := h.db.SelectContext(ctx, &results, fullQuery, args...)
	if err != nil {
		logger.WithFields(
			"query_type", historyQuery.QueryType(),
			"error", err.Error(),
			"correlation_id", correlationID,
		).Error("failed to execute chat history query")
		return nil, fmt.Errorf("failed to execute query: %w", err)
	}

	logger.WithFields(
		"query_type", historyQuery.QueryType(),
		"result_count", len(results),
		"correlation_id", correlationID,
	).Info("chat history query executed successfully")

	return results, nil
}
