package models

import (
	"context"
	"fmt"

	"github.com/jmoiron/sqlx"
	"github.com/everstacklabs/everstack/internal/lib/correlation"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/query"
	"github.com/everstacklabs/everstack/internal/query/handlers/gateway"
)

// ModelConfigQueryHandler handles model configuration queries.
type ModelConfigQueryHandler struct {
	db *sqlx.DB
}

// NewModelConfigQueryHandler creates a new model config query handler.
func NewModelConfigQueryHandler(db *sqlx.DB) *ModelConfigQueryHandler {
	return &ModelConfigQueryHandler{db: db}
}

// QueryType returns the query type this handler processes.
func (h *ModelConfigQueryHandler) QueryType() string {
	return "GetActiveModels"
}

// Handle processes a GetActiveModelsQuery and returns model configurations.
func (h *ModelConfigQueryHandler) Handle(ctx context.Context, q query.Query) (interface{}, error) {
	modelsQuery, ok := q.(*gateway.GetActiveModelsQuery)
	if !ok {
		return nil, fmt.Errorf("invalid query type, expected GetActiveModelsQuery")
	}

	correlationID := correlation.GetCorrelationID(ctx)

	logger.WithFields(
		"query_type", modelsQuery.QueryType(),
		"provider", modelsQuery.Provider,
		"enabled", modelsQuery.Enabled,
		"correlation_id", correlationID,
	).Debug("executing active models query")

	// Build dynamic query based on parameters
	whereConditions := []string{"1=1"}
	args := []interface{}{}
	argIndex := 1

	if modelsQuery.Provider != "" {
		whereConditions = append(whereConditions, fmt.Sprintf("provider = $%d", argIndex))
		args = append(args, modelsQuery.Provider)
		argIndex++
	}

	if modelsQuery.Enabled != nil {
		whereConditions = append(whereConditions, fmt.Sprintf("enabled = $%d", argIndex))
		args = append(args, *modelsQuery.Enabled)
		argIndex++
	}

	// Build the query
	baseQuery := `
	SELECT 
		provider,
		model_id,
		alias,
		config,
		enabled,
		is_default,
		created_at,
		updated_at,
		version
	FROM everstack.model_configs_view`

	whereClause := ""
	if len(whereConditions) > 1 {
		whereClause = " WHERE " + fmt.Sprintf("%s", whereConditions[1])
		for i := 2; i < len(whereConditions); i++ {
			whereClause += " AND " + whereConditions[i]
		}
	}

	orderBy := " ORDER BY provider, alias"
	limit := ""
	if modelsQuery.Limit > 0 {
		limit = fmt.Sprintf(" LIMIT %d", modelsQuery.Limit)
	}
	if modelsQuery.Offset > 0 {
		limit += fmt.Sprintf(" OFFSET %d", modelsQuery.Offset)
	}

	fullQuery := baseQuery + whereClause + orderBy + limit

	// Execute query
	var results []query.ModelConfigReadModel
	err := h.db.SelectContext(ctx, &results, fullQuery, args...)
	if err != nil {
		logger.WithFields(
			"query_type", modelsQuery.QueryType(),
			"error", err.Error(),
			"correlation_id", correlationID,
		).Error("failed to execute active models query")
		return nil, fmt.Errorf("failed to execute query: %w", err)
	}

	logger.WithFields(
		"query_type", modelsQuery.QueryType(),
		"result_count", len(results),
		"correlation_id", correlationID,
	).Info("active models query executed successfully")

	return results, nil
}
