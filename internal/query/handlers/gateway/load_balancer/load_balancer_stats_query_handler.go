package load_balancer

import (
	"context"
	"fmt"

	"github.com/jmoiron/sqlx"
	"github.com/everstacklabs/everstack/internal/lib/correlation"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/query"
	"github.com/everstacklabs/everstack/internal/query/handlers/gateway"
)

// LoadBalancerStatsQueryHandler handles load balancer statistics queries.
type LoadBalancerStatsQueryHandler struct {
	db *sqlx.DB
}

// NewLoadBalancerStatsQueryHandler creates a new load balancer stats query handler.
func NewLoadBalancerStatsQueryHandler(db *sqlx.DB) *LoadBalancerStatsQueryHandler {
	return &LoadBalancerStatsQueryHandler{db: db}
}

// QueryType returns the query type this handler processes.
func (h *LoadBalancerStatsQueryHandler) QueryType() string {
	return "GetLoadBalancerStats"
}

// Handle processes a GetLoadBalancerStatsQuery and returns LB performance data.
func (h *LoadBalancerStatsQueryHandler) Handle(ctx context.Context, q query.Query) (interface{}, error) {
	statsQuery, ok := q.(*gateway.GetLoadBalancerStatsQuery)
	if !ok {
		return nil, fmt.Errorf("invalid query type, expected GetLoadBalancerStatsQuery")
	}

	correlationID := correlation.GetCorrelationID(ctx)

	logger.WithFields(
		"query_type", statsQuery.QueryType(),
		"strategy", statsQuery.Strategy,
		"correlation_id", correlationID,
	).Debug("executing load balancer stats query")

	// Build dynamic query based on parameters
	whereConditions := []string{"1=1"}
	args := []interface{}{}
	argIndex := 1

	if statsQuery.Strategy != "" {
		whereConditions = append(whereConditions, fmt.Sprintf("strategy = $%d", argIndex))
		args = append(args, statsQuery.Strategy)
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
		period,
		strategy,
		key_source,
		request_count,
		fallback_count,
		fallback_rate,
		avg_latency_ms,
		primary_success,
		fallback_success,
		total_failures,
		updated_at
	FROM everstack.load_balancer_stats_view`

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
	var results []query.LoadBalancerStatsReadModel
	err := h.db.SelectContext(ctx, &results, fullQuery, args...)
	if err != nil {
		logger.WithFields(
			"query_type", statsQuery.QueryType(),
			"error", err.Error(),
			"correlation_id", correlationID,
		).Error("failed to execute load balancer stats query")
		return nil, fmt.Errorf("failed to execute query: %w", err)
	}

	logger.WithFields(
		"query_type", statsQuery.QueryType(),
		"result_count", len(results),
		"correlation_id", correlationID,
	).Info("load balancer stats query executed successfully")

	return results, nil
}
