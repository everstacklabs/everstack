package v1

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"connectrpc.com/connect"
	agentrt "github.com/everstacklabs/everstack/internal/agents/runtime"
	agenttools "github.com/everstacklabs/everstack/internal/agents/runtime/tools"
	agenttrigger "github.com/everstacklabs/everstack/internal/agents/trigger"
	"github.com/everstacklabs/everstack/internal/cqrs"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/query"
	workflowsquery "github.com/everstacklabs/everstack/internal/query/handlers/workflows"
	"github.com/everstacklabs/everstack/internal/workflows/engine"
	"github.com/everstacklabs/everstack/internal/workflows/engine/executors"
	workflowspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/workflows/v1"
	"github.com/google/uuid"
)

type RunWorkflowParams = agenttools.RunWorkflowParams

var errWorkflowNotFound = agenttools.ErrWorkflowNotFound

type WorkflowNodeSummary = agenttools.WorkflowNodeSummary
type WorkflowRunResult = agenttools.WorkflowRunResult

type workflowRunContext struct {
	executionID         string
	correlationID       string
	triggerMetadata     map[string]string
	preparedWorkflow    *workflowsquery.WorkflowReadModel
	alreadyInserted     bool
	synchronousFinalize bool
}

type workflowRunContextKey struct{}

func workflowRunIdentity(ctx context.Context) (string, string) {
	if spec, _ := ctx.Value(workflowRunContextKey{}).(*workflowRunContext); spec != nil {
		return spec.executionID, spec.correlationID
	}
	return uuid.New().String(), "wfx_" + uuid.New().String()
}

func workflowRunAlreadyInserted(ctx context.Context) bool {
	spec, _ := ctx.Value(workflowRunContextKey{}).(*workflowRunContext)
	return spec != nil && spec.alreadyInserted
}

func workflowRunSynchronousFinalization(ctx context.Context) bool {
	spec, _ := ctx.Value(workflowRunContextKey{}).(*workflowRunContext)
	return spec != nil && spec.synchronousFinalize
}

func workflowRunTriggerMetadata(ctx context.Context) map[string]string {
	spec, _ := ctx.Value(workflowRunContextKey{}).(*workflowRunContext)
	if spec == nil {
		return nil
	}
	return spec.triggerMetadata
}

func (s *Server) workflowForRun(ctx context.Context, workflowID, tenantID string) (*workflowsquery.WorkflowReadModel, error) {
	if spec, _ := ctx.Value(workflowRunContextKey{}).(*workflowRunContext); spec != nil && spec.preparedWorkflow != nil {
		return spec.preparedWorkflow, nil
	}
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}
	res, err := sys.QueryBus.Execute(ctx, workflowsquery.NewGetWorkflowByIDQuery(workflowID, tenantID))
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	var data interface{} = res
	if response, ok := res.(*query.Response); ok {
		data = response.Data
	}
	if data == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("workflow not found"))
	}
	rm, ok := data.(*workflowsquery.WorkflowReadModel)
	if !ok {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("unexpected query result type %T", data))
	}
	return rm, nil
}

func (s *Server) loadWorkflowForStart(ctx context.Context, params RunWorkflowParams) (*workflowsquery.WorkflowReadModel, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not available")
	}
	var draft workflowsquery.WorkflowReadModel
	if err := s.db.GetContext(ctx, &draft, `SELECT * FROM workflows WHERE id = $1 AND tenant_id = $2`, params.WorkflowID, params.TenantID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errWorkflowNotFound
		}
		return nil, fmt.Errorf("load workflow: %w", err)
	}
	if !params.UsePublished {
		return &draft, nil
	}
	if !draft.Enabled {
		return nil, fmt.Errorf("workflow is not published or is disabled")
	}
	var published struct {
		Version     int32          `db:"version"`
		Name        string         `db:"name"`
		Description sql.NullString `db:"description"`
		Nodes       []byte         `db:"nodes"`
		Edges       []byte         `db:"edges"`
		Viewport    []byte         `db:"viewport"`
	}
	err := s.db.GetContext(ctx, &published, `SELECT version, name, description, nodes, edges, viewport
		FROM workflow_versions WHERE workflow_id = $1 AND tenant_id = $2
		ORDER BY version DESC LIMIT 1`, params.WorkflowID, params.TenantID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("workflow has no published version")
		}
		return nil, fmt.Errorf("load published workflow: %w", err)
	}
	return &workflowsquery.WorkflowReadModel{
		ID: params.WorkflowID, TenantID: params.TenantID, Name: published.Name,
		Description: published.Description, Nodes: published.Nodes, Edges: published.Edges,
		Viewport: published.Viewport, Enabled: true, Version: published.Version,
	}, nil
}

const maxDetachedWorkflowRunDuration = 10 * time.Minute

func detachedWorkflowRunContext(callerCtx, detachedBase context.Context) (context.Context, context.CancelFunc) {
	capDeadline := time.Now().Add(maxDetachedWorkflowRunDuration)
	if deadline, ok := callerCtx.Deadline(); ok && deadline.Before(capDeadline) {
		return context.WithDeadline(detachedBase, deadline)
	}
	return context.WithDeadline(detachedBase, capDeadline)
}

// StartWorkflowRun validates and records a run before executing it on a
// caller-detached context capped by the earlier of ten minutes and the
// caller's deadline. Cancellation before that deadline remains detached.
func (s *Server) StartWorkflowRun(ctx context.Context, params RunWorkflowParams) (executionID string, err error) {
	if params.WorkflowID == "" || params.TenantID == "" {
		return "", fmt.Errorf("workflow_id and tenant_id are required")
	}
	workflow, err := s.loadWorkflowForStart(ctx, params)
	if err != nil {
		return "", err
	}
	if _, err := engine.BuildGraph(workflow.Nodes, workflow.Edges); err != nil {
		return "", fmt.Errorf("build workflow graph: %w", err)
	}
	if params.TriggerType == "" {
		params.TriggerType = "manual"
	}
	executionID = uuid.New().String()
	correlationID := "wfx_" + uuid.New().String()
	inputMessages := []*workflowspb.ChatMessage{{Role: string(gw.RoleUser), Content: params.Input}}
	inputJSON, err := json.Marshal(inputMessages)
	if err != nil {
		return "", fmt.Errorf("encode workflow input: %w", err)
	}
	privacy := engine.NewRunPrivacy(nil, params.TriggerMetadata)
	triggerMetadataJSON, err := json.Marshal(privacy.Metadata(params.TriggerMetadata))
	if err != nil {
		return "", fmt.Errorf("encode trigger metadata: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO workflow_executions
		(id, workflow_id, tenant_id, correlation_id, trigger_type, trigger_metadata, status, input_messages, request_metadata, started_at)
		VALUES ($1, $2, $3, $4, $5, $6, 'running', $7, '{}'::jsonb, NOW())`,
		executionID, params.WorkflowID, params.TenantID, correlationID, params.TriggerType, triggerMetadataJSON, privacy.JSON(inputJSON)); err != nil {
		return "", fmt.Errorf("insert workflow execution: %w", err)
	}

	runSpec := &workflowRunContext{
		executionID: executionID, correlationID: correlationID,
		triggerMetadata: params.TriggerMetadata, preparedWorkflow: workflow,
		alreadyInserted: true, synchronousFinalize: true,
	}
	baseCtx := context.WithoutCancel(ctx)
	baseCtx = agentrt.ContextWithTenantIdentity(baseCtx, params.TenantID)
	baseCtx = context.WithValue(baseCtx, workflowRunContextKey{}, runSpec)
	runCtx, runCancel := detachedWorkflowRunContext(ctx, baseCtx)
	req := connect.NewRequest(&workflowspb.ExecuteWorkflowRequest{
		WorkflowId: params.WorkflowID,
		TenantId:   params.TenantID,
		Messages:   inputMessages,
	})

	go func() {
		defer runCancel()
		defer func() {
			if recovered := recover(); recovered != nil {
				s.markWorkflowRunFailed(executionID, params.TenantID, fmt.Sprintf("workflow execution panicked: %v", recovered))
			}
		}()
		if runErr := s.executeWorkflowInternal(runCtx, req, nil, params.TriggerType); runErr != nil {
			logger.WithFields("execution_id", executionID, "workflow_id", params.WorkflowID, "error", runErr.Error()).
				Warn("background workflow run failed")
		}
	}()
	return executionID, nil
}

func (s *Server) markWorkflowRunFailed(executionID, tenantID, message string) {
	if s.db == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := s.db.ExecContext(ctx, `UPDATE workflow_executions
		SET status = 'failed', error_message = $1, completed_at = NOW(),
			duration_ms = (EXTRACT(EPOCH FROM (NOW() - started_at)) * 1000)::integer
		WHERE id = $2 AND tenant_id = $3 AND status = 'running'`, message, executionID, tenantID)
	if err != nil {
		logger.WithFields("execution_id", executionID, "error", err.Error()).Error("failed to record workflow panic")
	}
}

func (s *Server) GetWorkflowRun(ctx context.Context, tenantID, executionID string) (*WorkflowRunResult, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not available")
	}
	var row struct {
		ID          string         `db:"id"`
		Status      string         `db:"status"`
		Output      sql.NullString `db:"output_content"`
		Error       sql.NullString `db:"error_message"`
		DurationMs  sql.NullInt64  `db:"duration_ms"`
		StartedAt   time.Time      `db:"started_at"`
		CompletedAt sql.NullTime   `db:"completed_at"`
		NodeTimings []byte         `db:"node_timings"`
		Events      []byte         `db:"events"`
	}
	err := s.db.GetContext(ctx, &row, `SELECT id, status, output_content, error_message, duration_ms,
		started_at, completed_at, COALESCE(node_timings, '{}'::jsonb) AS node_timings,
		COALESCE(events, '[]'::jsonb) AS events
		FROM workflow_executions WHERE id = $1 AND tenant_id = $2`, executionID, tenantID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("workflow run not found")
		}
		return nil, fmt.Errorf("get workflow run: %w", err)
	}
	result := &WorkflowRunResult{
		ExecutionID: row.ID, Status: row.Status, Output: row.Output.String,
		Error: row.Error.String, DurationMs: row.DurationMs.Int64,
		StartedAt: row.StartedAt, NodeTimings: make(map[string]int64),
	}
	if row.CompletedAt.Valid {
		completed := row.CompletedAt.Time
		result.CompletedAt = &completed
	}
	_ = json.Unmarshal(row.NodeTimings, &result.NodeTimings)
	result.Nodes = summarizeWorkflowEvents(row.Events)
	return result, nil
}

func summarizeWorkflowEvents(raw []byte) []WorkflowNodeSummary {
	var events []struct {
		Type       string            `json:"type"`
		NodeID     string            `json:"node_id"`
		NodeType   string            `json:"node_type"`
		NodeLabel  string            `json:"node_label"`
		Data       map[string]string `json:"data"`
		Error      string            `json:"error"`
		DurationMs int64             `json:"duration_ms"`
	}
	if json.Unmarshal(raw, &events) != nil {
		return nil
	}
	order := make([]string, 0)
	byNode := make(map[string]WorkflowNodeSummary)
	for _, event := range events {
		if event.NodeID == "" || (event.Type != "node.completed" && event.Type != "node.error") {
			continue
		}
		if _, exists := byNode[event.NodeID]; !exists {
			order = append(order, event.NodeID)
		}
		status := "completed"
		if event.Type == "node.error" {
			status = "failed"
		}
		byNode[event.NodeID] = WorkflowNodeSummary{
			NodeID: event.NodeID, NodeType: event.NodeType, NodeLabel: event.NodeLabel,
			Status: status, Error: event.Error, DurationMs: event.DurationMs, Data: event.Data,
		}
	}
	result := make([]WorkflowNodeSummary, 0, len(order))
	for _, nodeID := range order {
		result = append(result, byNode[nodeID])
	}
	return result
}

func (s *Server) WaitWorkflowRun(ctx context.Context, tenantID, executionID string, maxWait time.Duration) (*WorkflowRunResult, error) {
	deadline := time.NewTimer(maxWait)
	defer deadline.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		result, err := s.GetWorkflowRun(ctx, tenantID, executionID)
		if err != nil {
			return nil, err
		}
		if result.Status != "running" || maxWait <= 0 {
			return result, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-deadline.C:
			return result, nil
		case <-ticker.C:
		}
	}
}

func (s *Server) ListWorkflowsForTenant(ctx context.Context, tenantID string) ([]*agenttools.Workflow, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not available")
	}
	var rows []workflowsquery.WorkflowReadModel
	if err := s.db.SelectContext(ctx, &rows, `SELECT * FROM workflows WHERE tenant_id = $1 ORDER BY updated_at DESC`, tenantID); err != nil {
		return nil, fmt.Errorf("list workflows: %w", err)
	}
	result := make([]*agenttools.Workflow, len(rows))
	for i := range rows {
		result[i] = workflowReadModelForTools(&rows[i])
	}
	return result, nil
}

func (s *Server) GetWorkflowForTenant(ctx context.Context, tenantID, workflowID string) (*agenttools.Workflow, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not available")
	}
	var row workflowsquery.WorkflowReadModel
	if err := s.db.GetContext(ctx, &row, `SELECT * FROM workflows WHERE id = $1 AND tenant_id = $2`, workflowID, tenantID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errWorkflowNotFound
		}
		return nil, fmt.Errorf("get workflow: %w", err)
	}
	return workflowReadModelForTools(&row), nil
}

func workflowReadModelForTools(row *workflowsquery.WorkflowReadModel) *agenttools.Workflow {
	if row == nil {
		return nil
	}
	description := ""
	if row.Description.Valid {
		description = row.Description.String
	}
	return &agenttools.Workflow{
		ID: row.ID, TenantID: row.TenantID, Name: row.Name, Description: description,
		Nodes: append([]byte(nil), row.Nodes...), Edges: append([]byte(nil), row.Edges...),
		Enabled: row.Enabled, Version: row.Version, UpdatedAt: row.UpdatedAt,
	}
}

func (s *Server) PublishWorkflowForTenant(ctx context.Context, tenantID, workflowID string) (version int32, err error) {
	return s.publishWorkflowForTenant(ctx, tenantID, workflowID)
}

func (s *Server) publishWorkflowForTenant(ctx context.Context, tenantID, workflowID string) (int32, error) {
	if s.db == nil {
		return 0, fmt.Errorf("database not available")
	}
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin publish transaction: %w", err)
	}
	defer tx.Rollback()
	var workflow workflowsquery.WorkflowReadModel
	if err := tx.GetContext(ctx, &workflow, `SELECT * FROM workflows WHERE id = $1 AND tenant_id = $2 FOR UPDATE`, workflowID, tenantID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, errWorkflowNotFound
		}
		return 0, fmt.Errorf("read workflow for publish: %w", err)
	}
	graph, err := engine.BuildGraph(workflow.Nodes, workflow.Edges)
	if err == nil {
		err = executors.ValidateForPublish(graph)
	}
	if err != nil {
		return 0, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("workflow is not ready to publish: %w", err))
	}
	version := workflow.Version + 1
	if _, err := tx.ExecContext(ctx, `UPDATE workflows SET version = $1, enabled = true, updated_at = NOW()
		WHERE id = $2 AND tenant_id = $3`, version, workflowID, tenantID); err != nil {
		return 0, fmt.Errorf("update workflow for publish: %w", err)
	}
	var description *string
	if workflow.Description.Valid {
		description = &workflow.Description.String
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO workflow_versions
		(workflow_id, tenant_id, version, name, description, nodes, edges, viewport, variables, published_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, NOW())`, workflowID, tenantID,
		version, workflow.Name, description, workflow.Nodes, workflow.Edges, workflow.Viewport, []byte("{}")); err != nil {
		return 0, fmt.Errorf("insert workflow version: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit workflow publish: %w", err)
	}
	return version, nil
}

type TriggerRunner struct {
	server *Server
}

func NewTriggerRunner(server *Server) *TriggerRunner {
	return &TriggerRunner{server: server}
}

func (r *TriggerRunner) RunWorkflow(ctx context.Context, workflowID, tenantID, input string) (string, error) {
	metadata := map[string]string{}
	if triggerID := agenttrigger.WorkflowTriggerIDFromContext(ctx); triggerID != "" {
		metadata["trigger_id"] = triggerID
	}
	executionID, err := r.server.StartWorkflowRun(ctx, RunWorkflowParams{
		WorkflowID: workflowID, TenantID: tenantID, Input: input,
		TriggerType: "trigger", TriggerMetadata: metadata, UsePublished: true,
	})
	if err != nil {
		return "", err
	}
	maxWait := 10 * time.Minute
	if deadline, ok := ctx.Deadline(); ok {
		maxWait = time.Until(deadline)
	}
	result, err := r.server.WaitWorkflowRun(ctx, tenantID, executionID, maxWait)
	if err != nil {
		return executionID, err
	}
	if result.Status == "running" {
		return executionID, fmt.Errorf("workflow run did not complete before deadline")
	}
	if result.Status != "completed" {
		return executionID, fmt.Errorf("workflow run failed: %s", result.Error)
	}
	return executionID, nil
}
