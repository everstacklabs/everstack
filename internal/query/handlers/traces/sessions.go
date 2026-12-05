package traces

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/query"
)

// ============================================================================
// ListSessionsHandler
// ============================================================================

// ListSessionsHandler queries live request samples with filtering and pagination
type ListSessionsHandler struct {
	conn clickhouse.Conn
}

func NewListSessionsHandler(conn clickhouse.Conn) *ListSessionsHandler {
	return &ListSessionsHandler{conn: conn}
}

func (h *ListSessionsHandler) QueryType() string {
	return "ListTraceSessions"
}

func (h *ListSessionsHandler) Handle(ctx context.Context, q query.Query) (interface{}, error) {
	listQuery, ok := q.(*ListSessionsQuery)
	if !ok {
		return nil, fmt.Errorf("invalid query type for ListSessionsHandler")
	}

	tenantID := database.TenantSchemaFromContext(ctx)
	if tenantID == "" {
		// Fail closed, see metrics_dashboard.go for rationale.
		return SessionListResult{Sessions: nil, TotalCount: 0}, nil
	}

	now := time.Now()
	w := identityWindow(tenantID, listQuery.StartTime, listQuery.EndTime, now)
	sqlQuery, dataArgs, countSQL, countArgs := listSessionsSQL(w, listQuery, now)
	var totalCount uint64
	if err := h.conn.QueryRow(ctx, countSQL, countArgs...).Scan(&totalCount); err != nil {
		return nil, fmt.Errorf("failed to count sessions: %w", err)
	}

	rows, err := h.conn.Query(ctx, sqlQuery, dataArgs...)
	if err != nil {
		logger.WithFields("error", err.Error()).Error("failed to list sessions")
		return nil, fmt.Errorf("failed to list sessions: %w", err)
	}
	defer rows.Close()

	sessions := []SessionReadModel{}
	for rows.Next() {
		s := SessionReadModel{TenantID: tenantID}
		if err := rows.Scan(
			&s.SessionID,
			&s.UserID,
			&s.FirstTraceAt,
			&s.LastTraceAt,
			&s.TraceCount,
			&s.TotalDurationNs,
			&s.TotalInputTokens,
			&s.TotalOutputTokens,
			&s.TotalCost,
			&s.ErrorCount,
			&s.Models,
			&s.Tags,
			&s.Environment,
			&s.Kinds,
		); err != nil {
			logger.WithFields("error", err.Error()).Error("failed to scan session row")
			return nil, fmt.Errorf("failed to scan session: %w", err)
		}
		sessions = append(sessions, s)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating sessions: %w", err)
	}

	return SessionListResult{
		Sessions:   sessions,
		TotalCount: totalCount,
	}, nil
}

// ============================================================================
// GetSessionHandler
// ============================================================================

// GetSessionHandler retrieves a single session by ID
type GetSessionHandler struct {
	conn clickhouse.Conn
}

func NewGetSessionHandler(conn clickhouse.Conn) *GetSessionHandler {
	return &GetSessionHandler{conn: conn}
}

func (h *GetSessionHandler) QueryType() string {
	return "GetTraceSession"
}

func (h *GetSessionHandler) Handle(ctx context.Context, q query.Query) (interface{}, error) {
	getQuery, ok := q.(*GetSessionQuery)
	if !ok {
		return nil, fmt.Errorf("invalid query type for GetSessionHandler")
	}

	if getQuery.SessionID == "" {
		return nil, sql.ErrNoRows
	}

	tenantID := database.TenantSchemaFromContext(ctx)
	if tenantID == "" {
		// Fail closed, return not-found rather than running an
		// unscoped lookup that could match a foreign tenant's row.
		return nil, fmt.Errorf("session not found")
	}

	now := time.Now()
	w := identityWindow(tenantID, now.Add(-rawTraceRetention), now, now)
	sqlQuery, args := groupedSessionsSQL(w, &ListSessionsQuery{}, getQuery.SessionID, nil)
	sqlQuery += "\nLIMIT 1"

	rows, err := h.conn.Query(ctx, sqlQuery, args...)
	if err != nil {
		logger.WithFields("session_id", getQuery.SessionID, "error", err.Error()).Error("failed to get session")
		return nil, fmt.Errorf("failed to get session: %w", err)
	}
	defer rows.Close()

	if !rows.Next() {
		return nil, sql.ErrNoRows
	}

	s := SessionReadModel{TenantID: tenantID}
	if err := rows.Scan(
		&s.SessionID,
		&s.UserID,
		&s.FirstTraceAt,
		&s.LastTraceAt,
		&s.TraceCount,
		&s.TotalDurationNs,
		&s.TotalInputTokens,
		&s.TotalOutputTokens,
		&s.TotalCost,
		&s.ErrorCount,
		&s.Models,
		&s.Tags,
		&s.Environment,
		&s.Kinds,
	); err != nil {
		logger.WithFields("error", err.Error()).Error("failed to scan session row")
		return nil, fmt.Errorf("failed to scan session: %w", err)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error reading session: %w", err)
	}

	return s, nil
}
