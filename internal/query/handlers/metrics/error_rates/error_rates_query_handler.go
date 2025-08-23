package error_rates

import (
	"context"
	"fmt"

	"github.com/jmoiron/sqlx"
	"github.com/everstacklabs/everstack/internal/lib/correlation"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/query"
	"github.com/everstacklabs/everstack/internal/query/handlers/gateway"
)

// ErrorRatesQueryHandler handles error rate analytics queries.
type ErrorRatesQueryHandler struct {
	db *sqlx.DB
}

// NewErrorRatesQueryHandler creates a new error rates query handler.
func NewErrorRatesQueryHandler(db *sqlx.DB) *ErrorRatesQueryHandler {
	return &ErrorRatesQueryHandler{db: db}
}

// QueryType returns the query type this handler processes.
func (h *ErrorRatesQueryHandler) QueryType() string {
	return "GetErrorRates"
}

// Handle processes a GetErrorRatesQuery and returns error rate analytics.
func (h *ErrorRatesQueryHandler) Handle(ctx context.Context, q query.Query) (interface{}, error) {
	errorQuery, ok := q.(*gateway.GetErrorRatesQuery)
	if !ok {
		return nil, fmt.Errorf("invalid query type, expected GetErrorRatesQuery")
	}

	correlationID := correlation.GetCorrelationID(ctx)

	logger.WithFields(
		"query_type", errorQuery.QueryType(),
		"provider", errorQuery.Provider,
		"model", errorQuery.Model,
		"error_type", errorQuery.ErrorType,
		"correlation_id", correlationID,
	).Debug("executing error rates query")

	// Build dynamic query based on parameters
	whereConditions := []string{"1=1"}
	args := []interface{}{}
	argIndex := 1

	if errorQuery.Provider != "" {
		whereConditions = append(whereConditions, fmt.Sprintf("provider = $%d", argIndex))
		args = append(args, errorQuery.Provider)
		argIndex++
	}

	if errorQuery.Model != "" {
		whereConditions = append(whereConditions, fmt.Sprintf("model = $%d", argIndex))
		args = append(args, errorQuery.Model)
		argIndex++
	}

	if errorQuery.ErrorType != "" {
		whereConditions = append(whereConditions, fmt.Sprintf("error_type = $%d", argIndex))
		args = append(args, errorQuery.ErrorType)
		argIndex++
	}

	if !errorQuery.StartTime.IsZero() {
		whereConditions = append(whereConditions, fmt.Sprintf("period >= $%d", argIndex))
		args = append(args, errorQuery.StartTime)
		argIndex++
	}

	if !errorQuery.EndTime.IsZero() {
		whereConditions = append(whereConditions, fmt.Sprintf("period <= $%d", argIndex))
		args = append(args, errorQuery.EndTime)
		argIndex++
	}

	// Build the query with calculated error rates
	baseQuery := `
	SELECT 
		provider,
		model,
		error_type,
		error_code,
		period,
		error_count,
		COALESCE(total_requests.total_count, 0) as total_count,
		CASE 
			WHEN COALESCE(total_requests.total_count, 0) > 0 
			THEN ROUND((error_count::NUMERIC / total_requests.total_count::NUMERIC) * 100, 2)
			ELSE 0.0 
		END as error_rate,
		updated_at
	FROM everstack.error_rates_view err
	LEFT JOIN (
		SELECT 
			DATE_TRUNC('hour', TO_TIMESTAMP(created_at)) as period,
			CAST(payload->>'provider' AS TEXT) as provider,
			CAST(payload->>'model' AS TEXT) as model,
			COUNT(*) as total_count
		FROM everstack.events 
		WHERE type IN ('chat.session.started', 'embedding.request.started')
		GROUP BY 
			DATE_TRUNC('hour', TO_TIMESTAMP(created_at)),
			CAST(payload->>'provider' AS TEXT),
			CAST(payload->>'model' AS TEXT)
	) total_requests ON err.period = total_requests.period 
		AND err.provider = total_requests.provider 
		AND err.model = total_requests.model`

	whereClause := ""
	if len(whereConditions) > 1 {
		whereClause = " WHERE " + fmt.Sprintf("%s", whereConditions[1])
		for i := 2; i < len(whereConditions); i++ {
			whereClause += " AND " + whereConditions[i]
		}
	}

	orderBy := " ORDER BY period DESC, error_rate DESC"
	limit := ""
	if errorQuery.Limit > 0 {
		limit = fmt.Sprintf(" LIMIT %d", errorQuery.Limit)
	}
	if errorQuery.Offset > 0 {
		limit += fmt.Sprintf(" OFFSET %d", errorQuery.Offset)
	}

	fullQuery := baseQuery + whereClause + orderBy + limit

	// Execute query
	var results []query.ErrorRateReadModel
	err := h.db.SelectContext(ctx, &results, fullQuery, args...)
	if err != nil {
		logger.WithFields(
			"query_type", errorQuery.QueryType(),
			"error", err.Error(),
			"correlation_id", correlationID,
		).Error("failed to execute error rates query")
		return nil, fmt.Errorf("failed to execute query: %w", err)
	}

	logger.WithFields(
		"query_type", errorQuery.QueryType(),
		"result_count", len(results),
		"correlation_id", correlationID,
	).Info("error rates query executed successfully")

	return results, nil
}
