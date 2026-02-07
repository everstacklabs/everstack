package agents

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/jmoiron/sqlx"
	"github.com/everstacklabs/everstack/internal/lib/correlation"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/query"
)

// ============================================================================
// Sandbox Read Models
// ============================================================================

// SandboxInstanceReadModel maps to everstack.sandbox_instances table.
type SandboxInstanceReadModel struct {
	ID                string         `db:"id" json:"id"`
	SessionID         string         `db:"session_id" json:"session_id"`
	TenantID          string         `db:"tenant_id" json:"tenant_id"`
	Backend           string         `db:"backend" json:"backend"`
	ContainerID       string         `db:"container_id" json:"container_id"`
	Image             string         `db:"image" json:"image"`
	Status            string         `db:"status" json:"status"`
	Config            []byte         `db:"config" json:"config"`
	InstanceID        sql.NullString `db:"instance_id" json:"instance_id"`
	CreatedAt         string         `db:"created_at" json:"created_at"`
	ExpiresAt         sql.NullString `db:"expires_at" json:"expires_at"`
	LastUsedAt        sql.NullString `db:"last_used_at" json:"last_used_at"`
	IdleRetentionSecs sql.NullInt64  `db:"idle_retention_secs" json:"idle_retention_secs"`
	DestroyedAt       sql.NullString `db:"destroyed_at" json:"destroyed_at"`
	Error             sql.NullString `db:"error" json:"error"`
}

// SandboxExecutionReadModel maps to everstack.sandbox_executions table.
type SandboxExecutionReadModel struct {
	ID         string         `db:"id" json:"id"`
	SandboxID  string         `db:"sandbox_id" json:"sandbox_id"`
	SessionID  string         `db:"session_id" json:"session_id"`
	ToolName   sql.NullString `db:"tool_name" json:"tool_name"`
	ToolCallID sql.NullString `db:"tool_call_id" json:"tool_call_id"`
	Language   sql.NullString `db:"language" json:"language"`
	Command    string         `db:"command" json:"command"`
	ExitCode   int            `db:"exit_code" json:"exit_code"`
	Stdout     sql.NullString `db:"stdout" json:"stdout"`
	Stderr     sql.NullString `db:"stderr" json:"stderr"`
	DurationMs int64          `db:"duration_ms" json:"duration_ms"`
	TimedOut   bool           `db:"timed_out" json:"timed_out"`
	CreatedAt  string         `db:"created_at" json:"created_at"`
}

// ============================================================================
// Query Types
// ============================================================================

// ListSandboxInstancesQuery retrieves sandbox instances for a tenant.
type ListSandboxInstancesQuery struct {
	query.BaseQuery
	TenantID string  `json:"tenant_id"`
	Status   *string `json:"status,omitempty"`
	QLimit   int     `json:"limit,omitempty"`
	QOffset  int     `json:"offset,omitempty"`
}

func NewListSandboxInstancesQuery(tenantID string, status *string, limit, offset int) *ListSandboxInstancesQuery {
	return &ListSandboxInstancesQuery{TenantID: tenantID, Status: status, QLimit: limit, QOffset: offset}
}

func (q ListSandboxInstancesQuery) QueryType() string { return "ListSandboxInstances" }
func (q ListSandboxInstancesQuery) Validate() error   { return nil }

// ListSandboxExecutionsQuery retrieves executions for a sandbox.
type ListSandboxExecutionsQuery struct {
	query.BaseQuery
	TenantID  string `json:"tenant_id"`
	SandboxID string `json:"sandbox_id"`
	QLimit    int    `json:"limit,omitempty"`
	QOffset   int    `json:"offset,omitempty"`
}

func NewListSandboxExecutionsQuery(tenantID, sandboxID string, limit, offset int) *ListSandboxExecutionsQuery {
	return &ListSandboxExecutionsQuery{TenantID: tenantID, SandboxID: sandboxID, QLimit: limit, QOffset: offset}
}

func (q ListSandboxExecutionsQuery) QueryType() string { return "ListSandboxExecutions" }
func (q ListSandboxExecutionsQuery) Validate() error   { return nil }

// ============================================================================
// Query Handlers
// ============================================================================

// ListSandboxInstancesQueryHandler handles ListSandboxInstances queries.
type ListSandboxInstancesQueryHandler struct{ db *sqlx.DB }

func NewListSandboxInstancesQueryHandler(db *sqlx.DB) *ListSandboxInstancesQueryHandler {
	return &ListSandboxInstancesQueryHandler{db: db}
}

func (h *ListSandboxInstancesQueryHandler) QueryType() string { return "ListSandboxInstances" }

func (h *ListSandboxInstancesQueryHandler) Handle(ctx context.Context, q query.Query) (interface{}, error) {
	qry, ok := q.(*ListSandboxInstancesQuery)
	if !ok {
		return nil, fmt.Errorf("invalid query type, expected ListSandboxInstancesQuery")
	}

	correlationID := correlation.GetCorrelationID(ctx)
	logger.WithFields(
		"query_type", qry.QueryType(),
		"tenant_id", qry.TenantID,
		"correlation_id", correlationID,
	).Debug("executing list sandbox instances query")

	queryStr := `SELECT * FROM everstack.sandbox_instances WHERE tenant_id = $1`
	args := []interface{}{qry.TenantID}
	argIndex := 2

	if qry.Status != nil {
		queryStr += fmt.Sprintf(" AND status = $%d", argIndex)
		args = append(args, *qry.Status)
		argIndex++
	}

	queryStr += " ORDER BY created_at DESC"

	if qry.QLimit > 0 {
		queryStr += fmt.Sprintf(" LIMIT $%d", argIndex)
		args = append(args, qry.QLimit)
		argIndex++
	}

	if qry.QOffset > 0 {
		queryStr += fmt.Sprintf(" OFFSET $%d", argIndex)
		args = append(args, qry.QOffset)
	}

	var out []SandboxInstanceReadModel
	if err := h.db.SelectContext(ctx, &out, queryStr, args...); err != nil {
		return nil, fmt.Errorf("failed to list sandbox instances: %w", err)
	}

	// Get total count
	countQuery := `SELECT COUNT(*) FROM everstack.sandbox_instances WHERE tenant_id = $1`
	countArgs := []interface{}{qry.TenantID}
	countArgIndex := 2
	if qry.Status != nil {
		countQuery += fmt.Sprintf(" AND status = $%d", countArgIndex)
		countArgs = append(countArgs, *qry.Status)
	}
	var total int
	_ = h.db.GetContext(ctx, &total, countQuery, countArgs...)

	return &SandboxInstancesResult{Instances: out, Total: total}, nil
}

// SandboxInstancesResult wraps instance results with total count.
type SandboxInstancesResult struct {
	Instances []SandboxInstanceReadModel `json:"instances"`
	Total     int                        `json:"total"`
}

// ListSandboxExecutionsQueryHandler handles ListSandboxExecutions queries.
type ListSandboxExecutionsQueryHandler struct{ db *sqlx.DB }

func NewListSandboxExecutionsQueryHandler(db *sqlx.DB) *ListSandboxExecutionsQueryHandler {
	return &ListSandboxExecutionsQueryHandler{db: db}
}

func (h *ListSandboxExecutionsQueryHandler) QueryType() string { return "ListSandboxExecutions" }

func (h *ListSandboxExecutionsQueryHandler) Handle(ctx context.Context, q query.Query) (interface{}, error) {
	qry, ok := q.(*ListSandboxExecutionsQuery)
	if !ok {
		return nil, fmt.Errorf("invalid query type, expected ListSandboxExecutionsQuery")
	}

	correlationID := correlation.GetCorrelationID(ctx)
	logger.WithFields(
		"query_type", qry.QueryType(),
		"sandbox_id", qry.SandboxID,
		"tenant_id", qry.TenantID,
		"correlation_id", correlationID,
	).Debug("executing list sandbox executions query")

	queryStr := `SELECT se.* FROM everstack.sandbox_executions se
		JOIN everstack.sandbox_instances si ON se.sandbox_id = si.id
		WHERE si.tenant_id = $1 AND se.sandbox_id = $2`
	args := []interface{}{qry.TenantID, qry.SandboxID}
	argIndex := 3

	queryStr += " ORDER BY se.created_at DESC"

	if qry.QLimit > 0 {
		queryStr += fmt.Sprintf(" LIMIT $%d", argIndex)
		args = append(args, qry.QLimit)
		argIndex++
	}

	if qry.QOffset > 0 {
		queryStr += fmt.Sprintf(" OFFSET $%d", argIndex)
		args = append(args, qry.QOffset)
	}

	var out []SandboxExecutionReadModel
	if err := h.db.SelectContext(ctx, &out, queryStr, args...); err != nil {
		return nil, fmt.Errorf("failed to list sandbox executions: %w", err)
	}

	// Get total count
	var total int
	_ = h.db.GetContext(ctx, &total, `
		SELECT COUNT(*) FROM everstack.sandbox_executions se
		JOIN everstack.sandbox_instances si ON se.sandbox_id = si.id
		WHERE si.tenant_id = $1 AND se.sandbox_id = $2
	`, qry.TenantID, qry.SandboxID)

	return &SandboxExecutionsResult{Executions: out, Total: total}, nil
}

// SandboxExecutionsResult wraps execution results with total count.
type SandboxExecutionsResult struct {
	Executions []SandboxExecutionReadModel `json:"executions"`
	Total      int                         `json:"total"`
}
