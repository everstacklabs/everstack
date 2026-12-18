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
// ListUsersHandler
// ============================================================================

// ListUsersHandler queries live request samples with filtering and pagination
type ListUsersHandler struct {
	conn clickhouse.Conn
}

func NewListUsersHandler(conn clickhouse.Conn) *ListUsersHandler {
	return &ListUsersHandler{conn: conn}
}

func (h *ListUsersHandler) QueryType() string {
	return "ListTraceUsers"
}

func (h *ListUsersHandler) Handle(ctx context.Context, q query.Query) (interface{}, error) {
	listQuery, ok := q.(*ListUsersQuery)
	if !ok {
		return nil, fmt.Errorf("invalid query type for ListUsersHandler")
	}

	tenantID := database.TenantSchemaFromContext(ctx)
	if tenantID == "" {
		// Fail closed, see metrics_dashboard.go for rationale.
		return UserListResult{Users: nil, TotalCount: 0}, nil
	}

	now := time.Now()
	start := listQuery.StartTime
	if start.IsZero() && listQuery.EndTime.IsZero() {
		start = now.Add(-rawTraceRetention)
	}
	w := identityWindow(tenantID, start, listQuery.EndTime, now)
	sqlQuery, dataArgs, countSQL, countArgs := listUsersSQL(w, listQuery, now)
	var totalCount uint64
	if err := h.conn.QueryRow(ctx, countSQL, countArgs...).Scan(&totalCount); err != nil {
		return nil, fmt.Errorf("failed to count users: %w", err)
	}

	rows, err := h.conn.Query(ctx, sqlQuery, dataArgs...)
	if err != nil {
		logger.WithFields("error", err.Error()).Error("failed to list users")
		return nil, fmt.Errorf("failed to list users: %w", err)
	}
	defer rows.Close()

	users := []UserReadModel{}
	for rows.Next() {
		u := UserReadModel{TenantID: tenantID}
		if err := rows.Scan(u.scanTargets()...); err != nil {
			logger.WithFields("error", err.Error()).Error("failed to scan user row")
			return nil, fmt.Errorf("failed to scan user: %w", err)
		}
		users = append(users, u)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating users: %w", err)
	}

	return UserListResult{
		Users:      users,
		TotalCount: totalCount,
	}, nil
}

// ============================================================================
// GetUserHandler
// ============================================================================

// GetUserHandler retrieves a single user by ID
type GetUserHandler struct {
	conn clickhouse.Conn
}

func NewGetUserHandler(conn clickhouse.Conn) *GetUserHandler {
	return &GetUserHandler{conn: conn}
}

func (h *GetUserHandler) QueryType() string {
	return "GetTraceUser"
}

func (h *GetUserHandler) Handle(ctx context.Context, q query.Query) (interface{}, error) {
	getQuery, ok := q.(*GetUserQuery)
	if !ok {
		return nil, fmt.Errorf("invalid query type for GetUserHandler")
	}

	if getQuery.TargetUserID == "" {
		return nil, sql.ErrNoRows
	}

	tenantID := database.TenantSchemaFromContext(ctx)
	if tenantID == "" {
		return nil, fmt.Errorf("user not found")
	}

	now := time.Now()
	w := identityWindow(tenantID, now.Add(-rawTraceRetention), now, now)
	sqlQuery, args := groupedUsersSQL(w, &ListUsersQuery{}, getQuery.TargetUserID, nil)
	sqlQuery += "\nLIMIT 1"

	rows, err := h.conn.Query(ctx, sqlQuery, args...)
	if err != nil {
		logger.WithFields("user_id", getQuery.TargetUserID, "error", err.Error()).Error("failed to get user")
		return nil, fmt.Errorf("failed to get user: %w", err)
	}
	defer rows.Close()

	if !rows.Next() {
		return nil, sql.ErrNoRows
	}

	u := UserReadModel{TenantID: tenantID}
	if err := rows.Scan(u.scanTargets()...); err != nil {
		logger.WithFields("error", err.Error()).Error("failed to scan user row")
		return nil, fmt.Errorf("failed to scan user: %w", err)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error reading user: %w", err)
	}

	return u, nil
}

// scanTargets follows groupedUsersSQL for both list and detail.
func (u *UserReadModel) scanTargets() []any {
	return []any{
		&u.UserID,
		&u.FirstSeen,
		&u.LastSeen,
		&u.SessionCount,
		&u.TraceCount,
		&u.TotalTokens,
		&u.TotalCost,
		&u.PricedSpanCount,
		&u.UnpricedSpanCount,
		&u.ErrorRate,
		&u.AvgLatencyNs,
	}
}
