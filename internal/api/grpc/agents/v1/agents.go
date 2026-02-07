package v1

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"connectrpc.com/connect"
	agentrt "github.com/everstacklabs/everstack/internal/agents/runtime"
	agenttools "github.com/everstacklabs/everstack/internal/agents/runtime/tools"
	agentscmd "github.com/everstacklabs/everstack/internal/commands/handlers/agents"
	"github.com/everstacklabs/everstack/internal/cqrs"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/lib/utils"
	"github.com/everstacklabs/everstack/internal/query"
	agentsquery "github.com/everstacklabs/everstack/internal/query/handlers/agents"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/telemetry/metrics"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"google.golang.org/protobuf/types/known/structpb"
)

// resolveTenantID extracts the tenant ID from context, request, headers, or
// the organizations table (self-hosted fallback). In self-hosted deployments
// there is a single organization, so the user never needs to pass tenant_id.
func (s *Server) resolveTenantID(ctx context.Context, requestTenantID string) (string, error) {
	tenantID := contextkeys.GetTenantID(ctx)
	if tenantID == "" {
		tenantID = requestTenantID
	}
	if tenantID == "" {
		tenantID = contextkeys.ExtractTenantID(ctx)
	}
	// Self-hosted fallback: resolve from the organizations table
	if tenantID == "" && s.db != nil {
		var orgID string
		if err := s.db.GetContext(ctx, &orgID,
			`SELECT id::text FROM everstack.organizations ORDER BY created_at ASC LIMIT 1`); err == nil && orgID != "" {
			tenantID = orgID
		}
	}
	if tenantID == "" {
		return "", connect.NewError(connect.CodeInvalidArgument, errors.New("tenant_id is required"))
	}
	return tenantID, nil
}

// ============================================================================
// Agent CRUD
// ============================================================================

func (s *Server) CreateAgent(ctx context.Context, req *connect.Request[agentspb.CreateAgentRequest]) (*connect.Response[agentspb.CreateAgentResponse], error) {
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}

	tenantID, err := s.resolveTenantID(ctx, req.Msg.GetTenantId())
	if err != nil {
		return nil, err
	}
	userID := contextkeys.GetUserID(ctx)

	var config map[string]interface{}
	if req.Msg.GetConfig() != nil {
		config = req.Msg.GetConfig().AsMap()
	}

	// Validate HITL config if present
	if err := agentrt.ValidateHITLConfig(config); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}

	// Check for duplicate agent name within tenant
	if s.db != nil {
		var exists bool
		if checkErr := s.db.GetContext(ctx, &exists, `
			SELECT EXISTS(SELECT 1 FROM everstack.agent_definitions WHERE tenant_id = $1 AND name = $2 AND deleted_at IS NULL)
		`, tenantID, req.Msg.GetName()); checkErr == nil && exists {
			return nil, connect.NewError(connect.CodeAlreadyExists, fmt.Errorf("agent with name %q already exists", req.Msg.GetName()))
		}
	}

	cmd := agentscmd.NewCreateAgentCommand(
		tenantID,
		req.Msg.GetName(),
		req.Msg.GetDescription(),
		req.Msg.GetModel(),
		req.Msg.GetSystemPrompt(),
		req.Msg.GetTools(),
		config,
		req.Msg.GetMaxTurns(),
		req.Msg.GetMaxToolCallsPerTurn(),
		userID,
		"",
	)

	if err := sys.CommandBus.Dispatch(ctx, cmd); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	return connect.NewResponse(&agentspb.CreateAgentResponse{
		Agent: &agentspb.AgentDefinition{
			Id:       cmd.ID,
			TenantId: tenantID,
			Name:     req.Msg.GetName(),
			Model:    req.Msg.GetModel(),
			Enabled:  true,
		},
	}), nil
}

func (s *Server) GetAgent(ctx context.Context, req *connect.Request[agentspb.GetAgentRequest]) (*connect.Response[agentspb.GetAgentResponse], error) {
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}

	tenantID, err := s.resolveTenantID(ctx, req.Msg.GetTenantId())
	if err != nil {
		return nil, err
	}

	q := agentsquery.NewGetAgentByIDQuery(req.Msg.GetId(), tenantID)
	res, err := sys.QueryBus.Execute(ctx, q)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if res == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("agent not found"))
	}

	var data interface{} = res
	if resp, ok := res.(*query.Response); ok {
		data = resp.Data
	}
	if data == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("agent not found"))
	}

	rm, ok := data.(*agentsquery.AgentDefinitionReadModel)
	if !ok {
		return nil, connect.NewError(connect.CodeInternal, errors.New("unexpected data type"))
	}

	return connect.NewResponse(&agentspb.GetAgentResponse{
		Agent: agentReadModelToProto(rm),
	}), nil
}

func (s *Server) ListAgents(ctx context.Context, req *connect.Request[agentspb.ListAgentsRequest]) (*connect.Response[agentspb.ListAgentsResponse], error) {
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}

	tenantID, err := s.resolveTenantID(ctx, req.Msg.GetTenantId())
	if err != nil {
		return nil, err
	}

	var enabled *bool
	if req.Msg.Enabled != nil {
		enabled = req.Msg.Enabled
	}

	q := agentsquery.NewListAgentsQuery(tenantID, enabled, int(req.Msg.GetLimit()), int(req.Msg.GetOffset()))
	res, err := sys.QueryBus.Execute(ctx, q)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	var agents []*agentspb.AgentDefinition
	if res != nil {
		var data interface{} = res
		if resp, ok := res.(*query.Response); ok {
			data = resp.Data
		}
		if list, ok := data.([]agentsquery.AgentDefinitionReadModel); ok {
			for i := range list {
				agents = append(agents, agentReadModelToProto(&list[i]))
			}
		}
	}

	return connect.NewResponse(&agentspb.ListAgentsResponse{Agents: agents}), nil
}

func (s *Server) UpdateAgent(ctx context.Context, req *connect.Request[agentspb.UpdateAgentRequest]) (*connect.Response[agentspb.UpdateAgentResponse], error) {
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}

	tenantID, err := s.resolveTenantID(ctx, req.Msg.GetTenantId())
	if err != nil {
		return nil, err
	}
	userID := contextkeys.GetUserID(ctx)

	cmd := agentscmd.NewUpdateAgentCommand(req.Msg.GetId(), tenantID, userID, "")

	if req.Msg.Name != nil {
		cmd.Name = req.Msg.Name
	}
	if req.Msg.Description != nil {
		cmd.Description = req.Msg.Description
	}
	if req.Msg.Model != nil {
		cmd.Model = req.Msg.Model
	}
	if req.Msg.SystemPrompt != nil {
		cmd.SystemPrompt = req.Msg.SystemPrompt
	}
	if len(req.Msg.GetTools()) > 0 {
		cmd.Tools = req.Msg.GetTools()
	}
	if req.Msg.GetConfig() != nil {
		cmd.Config = req.Msg.GetConfig().AsMap()
		// Validate HITL config if present
		if err := agentrt.ValidateHITLConfig(cmd.Config); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
	}
	if req.Msg.MaxTurns != nil {
		cmd.MaxTurns = req.Msg.MaxTurns
	}
	if req.Msg.MaxToolCallsPerTurn != nil {
		cmd.MaxToolCallsPerTurn = req.Msg.MaxToolCallsPerTurn
	}
	if req.Msg.Enabled != nil {
		cmd.Enabled = req.Msg.Enabled
	}

	if err := sys.CommandBus.Dispatch(ctx, cmd); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	return connect.NewResponse(&agentspb.UpdateAgentResponse{
		Agent: &agentspb.AgentDefinition{
			Id:       req.Msg.GetId(),
			TenantId: tenantID,
		},
	}), nil
}

func (s *Server) DeleteAgent(ctx context.Context, req *connect.Request[agentspb.DeleteAgentRequest]) (*connect.Response[agentspb.DeleteAgentResponse], error) {
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}

	tenantID, err := s.resolveTenantID(ctx, req.Msg.GetTenantId())
	if err != nil {
		return nil, err
	}
	userID := contextkeys.GetUserID(ctx)

	cmd := agentscmd.NewDeleteAgentCommand(req.Msg.GetId(), tenantID, userID, "")
	if err := sys.CommandBus.Dispatch(ctx, cmd); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	return connect.NewResponse(&agentspb.DeleteAgentResponse{
		Success: true,
		Message: "agent deletion dispatched",
	}), nil
}

// ============================================================================
// Session Management
// ============================================================================

func (s *Server) CreateSession(ctx context.Context, req *connect.Request[agentspb.CreateSessionRequest]) (*connect.Response[agentspb.CreateSessionResponse], error) {
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}

	tenantID, err := s.resolveTenantID(ctx, req.Msg.GetTenantId())
	if err != nil {
		return nil, err
	}
	userID := contextkeys.GetUserID(ctx)

	// Verify agent exists (retry briefly for CQRS eventual consistency)
	agentQ := agentsquery.NewGetAgentByIDQuery(req.Msg.GetAgentId(), tenantID)
	var agentData interface{}
	for attempt := 0; attempt < 5; attempt++ {
		agentRes, qErr := sys.QueryBus.Execute(ctx, agentQ)
		if qErr != nil {
			return nil, connect.NewError(connect.CodeInternal, qErr)
		}
		if resp, ok := agentRes.(*query.Response); ok {
			agentData = resp.Data
		}
		if agentData != nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if agentData == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("agent not found"))
	}

	var metadata map[string]interface{}
	if req.Msg.GetMetadata() != nil {
		metadata = req.Msg.GetMetadata().AsMap()
	}

	cmd := agentscmd.NewCreateSessionCommand(tenantID, req.Msg.GetAgentId(), metadata, userID, "")
	if err := sys.CommandBus.Dispatch(ctx, cmd); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	return connect.NewResponse(&agentspb.CreateSessionResponse{
		Session: &agentspb.AgentSession{
			Id:       cmd.ID,
			TenantId: tenantID,
			AgentId:  req.Msg.GetAgentId(),
			Status:   agentspb.SessionStatus_SESSION_STATUS_CREATED,
		},
	}), nil
}

func (s *Server) GetSession(ctx context.Context, req *connect.Request[agentspb.GetSessionRequest]) (*connect.Response[agentspb.GetSessionResponse], error) {
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}

	tenantID, err := s.resolveTenantID(ctx, req.Msg.GetTenantId())
	if err != nil {
		return nil, err
	}

	q := agentsquery.NewGetSessionByIDQuery(req.Msg.GetId(), tenantID)
	res, err := sys.QueryBus.Execute(ctx, q)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if res == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}

	var data interface{} = res
	if resp, ok := res.(*query.Response); ok {
		data = resp.Data
	}
	if data == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}

	swt, ok := data.(*agentsquery.SessionWithTurns)
	if !ok {
		return nil, connect.NewError(connect.CodeInternal, errors.New("unexpected data type"))
	}

	session := sessionReadModelToProto(&swt.Session)
	for i := range swt.Turns {
		session.Turns = append(session.Turns, turnReadModelToProto(&swt.Turns[i]))
	}

	return connect.NewResponse(&agentspb.GetSessionResponse{Session: session}), nil
}

func (s *Server) ListSessions(ctx context.Context, req *connect.Request[agentspb.ListSessionsRequest]) (*connect.Response[agentspb.ListSessionsResponse], error) {
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}

	tenantID, err := s.resolveTenantID(ctx, req.Msg.GetTenantId())
	if err != nil {
		return nil, err
	}

	var agentID *string
	if req.Msg.AgentId != nil {
		agentID = req.Msg.AgentId
	}

	var status *string
	if req.Msg.GetStatus() != agentspb.SessionStatus_SESSION_STATUS_UNSPECIFIED {
		s := sessionStatusToString(req.Msg.GetStatus())
		status = &s
	}

	q := agentsquery.NewListSessionsQuery(tenantID, agentID, status, int(req.Msg.GetLimit()), int(req.Msg.GetOffset()))
	res, err := sys.QueryBus.Execute(ctx, q)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	var sessions []*agentspb.AgentSession
	if res != nil {
		var data interface{} = res
		if resp, ok := res.(*query.Response); ok {
			data = resp.Data
		}
		if list, ok := data.([]agentsquery.AgentSessionReadModel); ok {
			for i := range list {
				sessions = append(sessions, sessionReadModelToProto(&list[i]))
			}
		}
	}

	return connect.NewResponse(&agentspb.ListSessionsResponse{Sessions: sessions}), nil
}

// ============================================================================
// Runtime
// ============================================================================

func (s *Server) RunTurn(ctx context.Context, req *connect.Request[agentspb.RunTurnRequest]) (*connect.Response[agentspb.RunTurnResponse], error) {
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}

	if s.engine == nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("agent runtime engine not initialized"))
	}

	tenantID, err := s.resolveTenantID(ctx, req.Msg.GetTenantId())
	if err != nil {
		return nil, err
	}

	// Look up session (retry briefly for CQRS eventual consistency)
	sessionQ := agentsquery.NewGetSessionByIDQuery(req.Msg.GetSessionId(), tenantID)
	var sessionData interface{}
	for attempt := 0; attempt < 5; attempt++ {
		sessionRes, qErr := sys.QueryBus.Execute(ctx, sessionQ)
		if qErr != nil {
			return nil, connect.NewError(connect.CodeInternal, qErr)
		}
		if resp, ok := sessionRes.(*query.Response); ok {
			sessionData = resp.Data
		}
		if sessionData != nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if sessionData == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}
	swt, ok := sessionData.(*agentsquery.SessionWithTurns)
	if !ok {
		return nil, connect.NewError(connect.CodeInternal, errors.New("unexpected session data type"))
	}

	// Check session status — allow restarting completed sessions, but not cancelled/failed
	if swt.Session.Status == "cancelled" || swt.Session.Status == "failed" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("session is "+swt.Session.Status+" and cannot be restarted"))
	}

	// Look up agent definition
	agentQ := agentsquery.NewGetAgentByIDQuery(swt.Session.AgentID, tenantID)
	var agentData interface{}
	for attempt := 0; attempt < 5; attempt++ {
		agentRes, qErr := sys.QueryBus.Execute(ctx, agentQ)
		if qErr != nil {
			return nil, connect.NewError(connect.CodeInternal, qErr)
		}
		if resp, ok := agentRes.(*query.Response); ok {
			agentData = resp.Data
		}
		if agentData != nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if agentData == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("agent definition not found"))
	}
	agent, ok := agentData.(*agentsquery.AgentDefinitionReadModel)
	if !ok {
		return nil, connect.NewError(connect.CodeInternal, errors.New("unexpected agent data type"))
	}

	// Check max turns (0 = unlimited)
	nextTurnNumber := int32(len(swt.Turns)) + 1
	if agent.MaxTurns > 0 && nextTurnNumber > agent.MaxTurns {
		// Auto-complete the session when max turns are reached
		completeCmd := agentscmd.NewCompleteSessionCommand(tenantID, swt.Session.ID, contextkeys.GetUserID(ctx), "")
		_ = sys.CommandBus.Dispatch(ctx, completeCmd)
		return nil, connect.NewError(connect.CodeResourceExhausted, errors.New("maximum turns exceeded"))
	}

	// Parse agent config
	var agentConfig map[string]interface{}
	if len(agent.Config) > 0 {
		_ = json.Unmarshal(agent.Config, &agentConfig)
	}

	// Build previous turns for conversation history.
	// Limit to the most recent 50 turns to prevent unbounded memory growth
	// and LLM context window overflow. The agentic loop also applies its own
	// MaxHistoryMessages truncation at the message level.
	turns := swt.Turns
	const maxPrevTurns = 50
	if len(turns) > maxPrevTurns {
		turns = turns[len(turns)-maxPrevTurns:]
	}
	var prevTurns []agentrt.TurnHistory
	for _, t := range turns {
		th := agentrt.TurnHistory{}
		if t.UserInput.Valid {
			th.UserInput = t.UserInput.String
		}
		if t.AssistantOutput.Valid {
			th.AssistantOutput = t.AssistantOutput.String
		}
		prevTurns = append(prevTurns, th)
	}

	// Execute turn via runtime engine with full tool loop support.
	// Uses ExecuteTurnWithToolLoop to ensure tool calls are actually executed
	// (not just returned as metadata), matching the streaming path's behavior.
	turnInput := &agentrt.TurnInput{
		AgentID:       agent.ID,
		SessionID:     swt.Session.ID,
		Model:         agent.Model,
		SystemPrompt:  agent.SystemPrompt.String,
		Tools:         agent.Tools,
		Config:        agentConfig,
		PreviousTurns: prevTurns,
		UserInput:     req.Msg.GetUserInput(),
	}

	result, err := s.engine.ExecuteTurnWithToolLoop(ctx, turnInput)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	// Determine session status after turn
	sessionStatus := "running"
	if result.Error != "" {
		sessionStatus = "failed"
	} else if result.FinishReason == "max_iterations" || result.FinishReason == "max_tool_calls" ||
		result.FinishReason == "timeout" || result.FinishReason == "cancelled" ||
		result.FinishReason == "explicit_complete" || result.FinishReason == "token_budget_exhausted" {
		sessionStatus = "completed"
	} else if result.FinishReason == "stop" || result.FinishReason == "end_turn" {
		// Normal turn completion — session stays open for multi-turn conversations
		sessionStatus = "waiting_for_input"
	}

	// Persist turn result via command
	toolCallsJSON := string(result.ToolCalls)
	if toolCallsJSON == "" {
		toolCallsJSON = "[]"
	}

	// ExpectedTurnCount is the current session turn_count before this turn.
	// Used for optimistic concurrency: the projection will only update metrics
	// if the session's turn_count still matches, preventing double-increments
	// from concurrent RunTurn calls.
	expectedTurnCount := swt.Session.TurnCount

	completeTurnCmd := agentscmd.NewCompleteTurnCommand(
		swt.Session.ID,
		nextTurnNumber,
		expectedTurnCount,
		req.Msg.GetUserInput(),
		result.AssistantOutput,
		toolCallsJSON,
		result.PromptTokens,
		result.CompletionTokens,
		result.TotalTokens,
		result.LatencyMs,
		result.Error,
		sessionStatus,
	)

	if err := sys.CommandBus.Dispatch(ctx, completeTurnCmd); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	if result.TotalTokens > 0 {
		provider := s.getProviderForModel(agent.Model)
		costDetails := metrics.CalculateCost(provider, agent.Model, int(result.PromptTokens), int(result.CompletionTokens), 0)
		if err := s.recordUsageMetrics(int64(result.PromptTokens), int64(result.CompletionTokens), costDetails.EstimatedUSD, 0, false); err != nil {
		}
	}

	// Build turn proto
	turnStatus := agentspb.TurnStatus_TURN_STATUS_COMPLETED
	if result.Error != "" {
		turnStatus = agentspb.TurnStatus_TURN_STATUS_FAILED
	}

	return connect.NewResponse(&agentspb.RunTurnResponse{
		Turn: &agentspb.AgentSessionTurn{
			Id:               completeTurnCmd.ID,
			SessionId:        swt.Session.ID,
			TurnNumber:       nextTurnNumber,
			Status:           turnStatus,
			UserInput:        req.Msg.GetUserInput(),
			AssistantOutput:  result.AssistantOutput,
			ToolCalls:        toolCallsJSON,
			PromptTokens:     result.PromptTokens,
			CompletionTokens: result.CompletionTokens,
			TotalTokens:      result.TotalTokens,
			LatencyMs:        result.LatencyMs,
			Error:            result.Error,
		},
		SessionStatus: stringToSessionStatus(sessionStatus),
	}), nil
}

func (s *Server) CancelSession(ctx context.Context, req *connect.Request[agentspb.CancelSessionRequest]) (*connect.Response[agentspb.CancelSessionResponse], error) {
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}

	tenantID := contextkeys.GetTenantID(ctx)
	if tenantID == "" {
		tenantID = req.Msg.GetTenantId()
	}
	if tenantID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("tenant_id is required"))
	}

	// Verify session exists and belongs to this tenant before cancelling
	sessionQ := agentsquery.NewGetSessionByIDQuery(req.Msg.GetSessionId(), tenantID)
	sessionRes, err := sys.QueryBus.Execute(ctx, sessionQ)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if sessionRes == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}

	userID := contextkeys.GetUserID(ctx)

	cmd := agentscmd.NewCancelSessionCommand(tenantID, req.Msg.GetSessionId(), userID, "")
	if err := sys.CommandBus.Dispatch(ctx, cmd); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	// Also cancel the in-memory runner if it's active
	if s.sessionMgr != nil {
		_ = s.sessionMgr.CancelSession(req.Msg.GetSessionId())
	}

	// Clean up sandbox if session was in waiting_for_input state (no active runner)
	if s.sandboxMgr != nil {
		_ = s.sandboxMgr.Destroy(ctx, req.Msg.GetSessionId())
	}

	return connect.NewResponse(&agentspb.CancelSessionResponse{
		Success: true,
		Message: "session cancellation dispatched",
	}), nil
}

func (s *Server) CompleteSession(ctx context.Context, req *connect.Request[agentspb.CompleteSessionRequest]) (*connect.Response[agentspb.CompleteSessionResponse], error) {
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}

	tenantID, err := s.resolveTenantID(ctx, req.Msg.GetTenantId())
	if err != nil {
		return nil, err
	}

	// Verify session exists and belongs to this tenant
	sessionQ := agentsquery.NewGetSessionByIDQuery(req.Msg.GetSessionId(), tenantID)
	sessionRes, err := sys.QueryBus.Execute(ctx, sessionQ)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if sessionRes == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}

	// Check the session isn't already in a terminal state
	var sessionData interface{} = sessionRes
	if resp, ok := sessionRes.(*query.Response); ok {
		sessionData = resp.Data
	}
	if swt, ok := sessionData.(*agentsquery.SessionWithTurns); ok {
		if swt.Session.Status == "completed" || swt.Session.Status == "cancelled" || swt.Session.Status == "failed" {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("session is already "+swt.Session.Status))
		}
	}

	userID := contextkeys.GetUserID(ctx)

	cmd := agentscmd.NewCompleteSessionCommand(tenantID, req.Msg.GetSessionId(), userID, "")
	if err := sys.CommandBus.Dispatch(ctx, cmd); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	// Also cancel the in-memory runner if it's active
	if s.sessionMgr != nil {
		_ = s.sessionMgr.CancelSession(req.Msg.GetSessionId())
	}

	// Clean up sandbox if session was in waiting_for_input state (no active runner)
	if s.sandboxMgr != nil {
		_ = s.sandboxMgr.Destroy(ctx, req.Msg.GetSessionId())
	}

	return connect.NewResponse(&agentspb.CompleteSessionResponse{
		Success: true,
		Message: "session completed",
	}), nil
}

// ============================================================================
// Streaming Runtime
// ============================================================================

// RunTurnStream handles the Connect server-streaming RPC.
func (s *Server) RunTurnStream(ctx context.Context, req *connect.Request[agentspb.RunTurnStreamRequest], stream *connect.ServerStream[agentspb.AgentEvent]) error {
	return s.runTurnStreamInternal(ctx, req, &connectAgentEventStreamAdapter{stream: stream})
}

// runTurnStreamInternal is the shared implementation for both Connect and classic gRPC.
func (s *Server) runTurnStreamInternal(ctx context.Context, req *connect.Request[agentspb.RunTurnStreamRequest], stream agentEventSender) error {
	logger.WithFields(
		"session_id", req.Msg.GetSessionId(),
		"user_input_len", len(req.Msg.GetUserInput()),
	).Info("agents: runTurnStreamInternal called")

	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}

	if s.sessionMgr == nil {
		return connect.NewError(connect.CodeInternal, errors.New("agent session manager not initialized"))
	}

	tenantID, err := s.resolveTenantID(ctx, req.Msg.GetTenantId())
	if err != nil {
		return err
	}

	// Look up session (retry briefly for CQRS eventual consistency)
	sessionQ := agentsquery.NewGetSessionByIDQuery(req.Msg.GetSessionId(), tenantID)
	var sessionData interface{}
	for attempt := 0; attempt < 5; attempt++ {
		// Use a per-attempt timeout to prevent blocking on slow DB
		queryCtx, queryCancel := context.WithTimeout(ctx, 3*time.Second)
		sessionRes, qErr := sys.QueryBus.Execute(queryCtx, sessionQ)
		queryCancel()
		if qErr != nil {
			logger.WithFields("attempt", attempt, "error", qErr.Error()).
				Warn("agents: session query failed, retrying")
			time.Sleep(100 * time.Millisecond)
			continue
		}
		if resp, ok := sessionRes.(*query.Response); ok {
			sessionData = resp.Data
		}
		if sessionData != nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if sessionData == nil {
		logger.WithFields("session_id", req.Msg.GetSessionId()).Error("agents: session not found after retries")
		return connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}
	swt, ok := sessionData.(*agentsquery.SessionWithTurns)
	if !ok {
		logger.Error("agents: unexpected session data type")
		return connect.NewError(connect.CodeInternal, errors.New("unexpected session data type"))
	}

	logger.WithFields("session_id", swt.Session.ID, "status", swt.Session.Status).Debug("agents: session loaded")

	// Check session status — allow restarting completed sessions, but not cancelled/failed
	if swt.Session.Status == "cancelled" || swt.Session.Status == "failed" {
		logger.WithFields("session_id", swt.Session.ID, "status", swt.Session.Status).Error("agents: session in terminal state")
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("session is "+swt.Session.Status+" and cannot be restarted"))
	}

	// If session was completed or waiting, update status to running to indicate a new turn is starting
	if swt.Session.Status == "completed" || swt.Session.Status == "waiting_for_input" {
		if s.db != nil {
			if _, err := s.db.ExecContext(ctx,
				`UPDATE everstack.agent_sessions SET status = 'running', updated_at = NOW() WHERE id = $1`,
				swt.Session.ID); err != nil {
				logger.WithFields("session_id", swt.Session.ID, "error", err.Error()).
					Error("agents: failed to update session status to running")
			}
		}
	}

	// Look up agent definition
	agentQ := agentsquery.NewGetAgentByIDQuery(swt.Session.AgentID, tenantID)
	var agentData interface{}
	for attempt := 0; attempt < 5; attempt++ {
		// Use a per-attempt timeout to prevent blocking on slow DB
		queryCtx, queryCancel := context.WithTimeout(ctx, 3*time.Second)
		agentRes, qErr := sys.QueryBus.Execute(queryCtx, agentQ)
		queryCancel()
		if qErr != nil {
			logger.WithFields("attempt", attempt, "error", qErr.Error()).
				Warn("agents: agent query failed, retrying")
			time.Sleep(100 * time.Millisecond)
			continue
		}
		if resp, ok := agentRes.(*query.Response); ok {
			agentData = resp.Data
		}
		if agentData != nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if agentData == nil {
		logger.WithFields("agent_id", swt.Session.AgentID).Error("agents: agent definition not found after retries")
		return connect.NewError(connect.CodeNotFound, errors.New("agent definition not found"))
	}
	agent, ok := agentData.(*agentsquery.AgentDefinitionReadModel)
	if !ok {
		logger.Error("agents: unexpected agent data type")
		return connect.NewError(connect.CodeInternal, errors.New("unexpected agent data type"))
	}

	logger.WithFields("agent_id", agent.ID, "agent_name", agent.Name).Debug("agents: agent loaded")

	// Check session-level max turns (0 = unlimited)
	nextStreamTurnNumber := int32(len(swt.Turns)) + 1
	if agent.MaxTurns > 0 && nextStreamTurnNumber > agent.MaxTurns {
		// Auto-complete the session when max turns are reached
		completeCmd := agentscmd.NewCompleteSessionCommand(tenantID, swt.Session.ID, "", "")
		_ = sys.CommandBus.Dispatch(ctx, completeCmd)
		return connect.NewError(connect.CodeResourceExhausted, errors.New("maximum turns exceeded"))
	}

	// Build sampling params from agent config
	var agentConfig map[string]interface{}
	if len(agent.Config) > 0 {
		_ = json.Unmarshal(agent.Config, &agentConfig)
	}
	sampling := gw.SamplingParams{}
	if agentConfig != nil {
		if temp, ok := agentConfig["temperature"].(float64); ok {
			sampling.Temperature = temp
		}
		if maxTokens, ok := agentConfig["max_tokens"].(float64); ok {
			sampling.MaxTokens = int(maxTokens)
		}
		if topP, ok := agentConfig["top_p"].(float64); ok {
			sampling.TopP = topP
		}
	}

	// Build loop input
	loopInput := &agentrt.LoopInput{
		TenantID:     tenantID,
		AgentID:      agent.ID,
		SessionID:    swt.Session.ID,
		Model:        agent.Model,
		SystemPrompt: agent.SystemPrompt.String,
		Tools:        agent.Tools,
		Sampling:     sampling,
		UserInput:    req.Msg.GetUserInput(),
	}

	// Parse HITL config from agent definition
	hitlConfig := agentrt.ParseHITLConfig(agentConfig)
	if hitlConfig != nil {
		loopInput.HITLConfig = hitlConfig
	}

	// Parse fallback config and API type from agent definition
	fallbackConfig := agentrt.ParseFallbackConfig(agentConfig)
	if fallbackConfig != nil {
		loopInput.FallbackConfig = fallbackConfig
	}
	loopInput.APIType = agentrt.ParseAPIType(agentConfig)

	// Parse spawn config and sandbox config, wire tool interceptor if any synthetic tools are enabled
	spawnConfig := agenttools.ParseSpawnConfig(agentConfig)
	sandboxConfig := sandbox.ParseSandboxConfig(agentConfig)
	hasMemory := s.memoryStore != nil && s.memoryEmbedder != nil

	logger.WithFields(
		"session_id", swt.Session.ID,
		"sandbox_enabled", sandboxConfig.Enabled,
		"sandbox_mgr_available", s.sandboxMgr != nil,
		"spawn_enabled", spawnConfig.Enabled,
		"has_memory", hasMemory,
	).Debug("agents: synthetic tool config")

	// Create interceptor if spawn, sandbox, or memory is available
	if spawnConfig.Enabled || (sandboxConfig.Enabled && s.sandboxMgr != nil) || hasMemory {
		interceptor := agenttools.NewToolInterceptor(s.sessionMgr.GetToolLoop())

		// Register spawn handler
		if spawnConfig.Enabled {
			spawnTracker := agenttools.NewSpawnTracker(swt.Session.ID, spawnConfig)
			spawnHandler := &agenttools.SpawnAgentHandler{
				ServerCtx:   s.ctx,
				Registry:    s.engine.GetRegistry(),
				Router:      s.engine.GetRouter(),
				ToolLoop:    s.sessionMgr.GetToolLoop(),
				Tracker:     spawnTracker,
				ParentInput: loopInput,
				DB:          s.db,
			}
			interceptor.RegisterHandler(spawnHandler)
		}

		// Register sandbox handlers
		if sandboxConfig.Enabled && s.sandboxMgr != nil {
			clampedConfig := s.sandboxMgr.ClampToGlobalLimits(sandboxConfig)
			sandboxCtx := &agenttools.SandboxSessionContext{
				Manager:   s.sandboxMgr,
				SessionID: swt.Session.ID,
				TenantID:  tenantID,
				Config:    clampedConfig,
			}
			handlers := agenttools.NewSandboxHandlers(sandboxCtx)
			logger.WithFields(
				"session_id", swt.Session.ID,
				"handler_count", len(handlers),
			).Info("agents: registering sandbox handlers")
			for _, h := range handlers {
				interceptor.RegisterHandler(h)
			}
		}

		// Register memory handlers (always-on when backend is configured)
		if hasMemory {
			interceptor.RegisterHandler(&agenttools.MemoryStoreHandler{
				Store:    s.memoryStore,
				Embedder: s.memoryEmbedder,
				TenantID: tenantID,
			})
			interceptor.RegisterHandler(&agenttools.MemoryQueryHandler{
				Store:    s.memoryStore,
				Embedder: s.memoryEmbedder,
				TenantID: tenantID,
			})
		}

		loopInput.Interceptor = interceptor
	}

	// Determine streaming preference
	enableStreaming := req.Msg.GetEnableStreaming()

	// MaxIterations is the per-turn LLM→tool cycle limit, NOT the session-level
	// turn limit (which is agent.MaxTurns). A single user message may require
	// multiple LLM calls when tools are involved. Default to 25 iterations per
	// turn, which is the loop's built-in default.
	turnTimeout := 5 * time.Minute

	// Extend turn timeout to accommodate approval wait time if HITL is configured
	if hitlConfig != nil {
		approvalDuration := time.Duration(hitlConfig.TimeoutSeconds) * time.Second
		if turnTimeout < approvalDuration+time.Minute {
			turnTimeout = approvalDuration + time.Minute
		}
	}

	// Parse session token budget from config
	var sessionTokenBudget int64
	if agentConfig != nil {
		if budget, ok := agentConfig["token_budget"].(float64); ok && budget > 0 {
			sessionTokenBudget = int64(budget)
		}
	}

	loopConfig := agentrt.LoopConfig{
		MaxIterations:       0, // Use loop default (25 iterations per turn)
		MaxToolCallsPerTurn: agent.MaxToolCallsPerTurn,
		EnableStreaming:     enableStreaming,
		TurnTimeout:         turnTimeout,
		SessionTokenBudget:  sessionTokenBudget,
	}

	// Build initial state from previous turns.
	// Limit to the most recent 50 turns to prevent unbounded memory growth.
	// The loop also applies MaxHistoryMessages truncation at the message level.
	streamTurns := swt.Turns
	const maxStreamPrevTurns = 50
	if len(streamTurns) > maxStreamPrevTurns {
		streamTurns = streamTurns[len(streamTurns)-maxStreamPrevTurns:]
	}
	var messages []gw.Message
	if agent.SystemPrompt.Valid && agent.SystemPrompt.String != "" {
		messages = append(messages, gw.Message{
			Role:    gw.RoleSystem,
			Content: []gw.ContentPart{{Type: "text", Text: strPtr(agent.SystemPrompt.String)}},
		})
	}
	for _, t := range streamTurns {
		if t.UserInput.Valid && t.UserInput.String != "" {
			messages = append(messages, gw.Message{
				Role:    gw.RoleUser,
				Content: []gw.ContentPart{{Type: "text", Text: strPtr(t.UserInput.String)}},
			})
		}
		if t.AssistantOutput.Valid && t.AssistantOutput.String != "" {
			messages = append(messages, gw.Message{
				Role:    gw.RoleAssistant,
				Content: []gw.ContentPart{{Type: "text", Text: strPtr(t.AssistantOutput.String)}},
			})
		}
	}

	config := agentrt.SessionRunnerConfig{
		LoopConfig: loopConfig,
		InitialState: &agentrt.LoopState{
			TurnNumber: int32(len(swt.Turns)), // so loop's TurnNumber++ gives the correct next turn
			Messages:   messages,
		},
	}

	// Prepare session first (creates runner but does NOT start goroutine)
	logger.WithFields("session_id", swt.Session.ID, "user_input", req.Msg.GetUserInput()).
		Info("agents: preparing session for new turn")
	emitter, err := s.sessionMgr.PrepareSession(swt.Session.ID, agent.ID, tenantID, loopInput, config)
	if err != nil {
		logger.WithFields("session_id", swt.Session.ID, "error", err.Error()).
			Error("agents: PrepareSession failed")
		return connect.NewError(connect.CodeInternal, err)
	}
	logger.WithFields("session_id", swt.Session.ID).Info("agents: session prepared successfully")

	// Wire parent emitter into handlers now that we have it
	if interceptor, ok := loopInput.Interceptor.(*agenttools.ToolInterceptor); ok {
		if spawnConfig.Enabled {
			if handler, ok := interceptor.Handlers["spawn_agent"]; ok {
				if spawnHandler, ok := handler.(*agenttools.SpawnAgentHandler); ok {
					spawnHandler.ParentEmitter = emitter
				}
			}
		}
		if sandboxConfig.Enabled && s.sandboxMgr != nil {
			agenttools.WireSandboxEmitter(interceptor, emitter)
		}
	}

	// Attach event sink BEFORE launching so no events are missed
	eventCh := make(chan agentrt.Event, 64)
	emitter.AddSink(agentrt.EventSinkFunc(func(e agentrt.Event) error {
		select {
		case eventCh <- e:
			return nil
		default:
			return errors.New("event channel full")
		}
	}))

	// Now launch the session goroutine with sinks already wired
	logger.WithFields("session_id", swt.Session.ID).Info("agents: launching session")
	if err := s.sessionMgr.LaunchSession(ctx, swt.Session.ID, loopInput); err != nil {
		logger.WithFields("session_id", swt.Session.ID, "error", err.Error()).
			Error("agents: LaunchSession failed")
		return connect.NewError(connect.CodeInternal, err)
	}
	logger.WithFields("session_id", swt.Session.ID).Info("agents: session launched successfully")

	runner := s.sessionMgr.GetRunner(swt.Session.ID)
	if runner == nil {
		logger.WithFields("session_id", swt.Session.ID).Error("agents: runner not found after launch")
		return connect.NewError(connect.CodeInternal, errors.New("session runner not found after start"))
	}
	logger.WithFields("session_id", swt.Session.ID).Info("agents: streaming events to client")

	// Stream events to client until session ends
	eventCount := 0
	for {
		select {
		case <-ctx.Done():
			logger.WithFields("session_id", swt.Session.ID, "events_sent", eventCount, "reason", "context_cancelled").
				Info("agents: streaming loop ended")
			return nil
		case event, ok := <-eventCh:
			if !ok {
				logger.WithFields("session_id", swt.Session.ID, "events_sent", eventCount, "reason", "channel_closed").
					Info("agents: streaming loop ended")
				return nil
			}
			eventCount++
			logger.WithFields("session_id", swt.Session.ID, "event_type", string(event.Type), "event_count", eventCount).
				Debug("agents: sending event to stream")
			protoEvent := runtimeEventToProto(&event)
			if err := stream.Send(protoEvent); err != nil {
				logger.WithFields("session_id", swt.Session.ID, "event_type", string(event.Type), "error", err.Error()).
					Error("agents: failed to send event to stream")
				return err
			}
			// Stop streaming when session ends
			if event.Type == agentrt.EventSessionEnd || event.Type == agentrt.EventSessionError {
				if event.Usage != nil && event.Usage.TotalTokens > 0 {
					provider := s.getProviderForModel(agent.Model)
					costDetails := metrics.CalculateCost(provider, agent.Model, event.Usage.PromptTokens, event.Usage.CompletionTokens, 0)
					if err := s.recordUsageMetrics(int64(event.Usage.PromptTokens), int64(event.Usage.CompletionTokens), costDetails.EstimatedUSD, 0, false); err != nil {
					}
				}
				logger.WithFields("session_id", swt.Session.ID, "events_sent", eventCount, "reason", string(event.Type)).
					Info("agents: streaming loop ended")
				return nil
			}
		case <-runner.Done():
			logger.WithFields("session_id", swt.Session.ID, "events_sent", eventCount).
				Debug("agents: runner done, draining remaining events")
			// Drain remaining events
			drainCount := 0
			for {
				select {
				case event := <-eventCh:
					drainCount++
					protoEvent := runtimeEventToProto(&event)
					if err := stream.Send(protoEvent); err != nil {
						logger.WithFields("session_id", swt.Session.ID, "event_type", string(event.Type), "error", err.Error()).
							Warn("agents: failed to send drained event")
					}
					// Record usage on session end/error during drain
					if (event.Type == agentrt.EventSessionEnd || event.Type == agentrt.EventSessionError) &&
						event.Usage != nil && event.Usage.TotalTokens > 0 {
						provider := s.getProviderForModel(agent.Model)
						costDetails := metrics.CalculateCost(provider, agent.Model, event.Usage.PromptTokens, event.Usage.CompletionTokens, 0)
						if err := s.recordUsageMetrics(int64(event.Usage.PromptTokens), int64(event.Usage.CompletionTokens), costDetails.EstimatedUSD, 0, false); err != nil {
						}
					}
				default:
					logger.WithFields("session_id", swt.Session.ID, "events_sent", eventCount, "drained", drainCount, "reason", "runner_done").
						Info("agents: streaming loop ended")
					return nil
				}
			}
		}
	}
}

// SteerSession injects a message into a running agent session.
func (s *Server) SteerSession(ctx context.Context, req *connect.Request[agentspb.SteerSessionRequest]) (*connect.Response[agentspb.SteerSessionResponse], error) {
	if s.sessionMgr == nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("agent session manager not initialized"))
	}

	tenantID := contextkeys.GetTenantID(ctx)
	if tenantID == "" {
		tenantID = req.Msg.GetTenantId()
	}
	if tenantID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("tenant_id is required"))
	}

	// Verify session belongs to this tenant before allowing steering.
	// Without this check, any caller who knows a session ID could inject
	// messages into another tenant's running session.
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}
	sessionQ := agentsquery.NewGetSessionByIDQuery(req.Msg.GetSessionId(), tenantID)
	sessionRes, err := sys.QueryBus.Execute(ctx, sessionQ)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if sessionRes == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}

	// Validate steer role
	role := req.Msg.GetRole()
	if role != "user" && role != "system" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("role must be 'user' or 'system'"))
	}

	msg := agentrt.SteerMessage{
		Role:    role,
		Content: req.Msg.GetContent(),
	}

	if err := s.sessionMgr.SteerSession(req.Msg.GetSessionId(), msg); err != nil {
		return connect.NewResponse(&agentspb.SteerSessionResponse{
			Accepted: false,
			Message:  err.Error(),
		}), nil
	}

	return connect.NewResponse(&agentspb.SteerSessionResponse{
		Accepted: true,
		Message:  "steer message accepted",
	}), nil
}

// ============================================================================
// HITL Approval Reviews
// ============================================================================

func (s *Server) SubmitReview(ctx context.Context, req *connect.Request[agentspb.SubmitReviewRequest]) (*connect.Response[agentspb.SubmitReviewResponse], error) {
	if s.sessionMgr == nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("agent session manager not initialized"))
	}

	tenantID, err := s.resolveTenantID(ctx, req.Msg.GetTenantId())
	if err != nil {
		return nil, err
	}
	_ = tenantID // used for future tenant validation on the review

	action := "approve"
	if req.Msg.GetAction() == agentspb.ApprovalAction_APPROVAL_ACTION_DENY {
		action = "deny"
	}

	// Build per-tool decisions if provided
	var perToolDecisions []agentrt.PerToolDecision
	for _, d := range req.Msg.GetDecisions() {
		ptAction := "approve"
		if d.GetAction() == agentspb.ApprovalAction_APPROVAL_ACTION_DENY {
			ptAction = "deny"
		}
		perToolDecisions = append(perToolDecisions, agentrt.PerToolDecision{
			ToolCallID: d.GetToolCallId(),
			Action:     ptAction,
			Reason:     d.GetReason(),
		})
	}

	decision := agentrt.ApprovalDecision{
		ReviewID:   req.Msg.GetReviewId(),
		Action:     action,
		Decisions:  perToolDecisions,
		Reason:     req.Msg.GetReason(),
		ResolvedBy: req.Msg.GetResolvedBy(),
	}

	if err := s.sessionMgr.SubmitReview(ctx, req.Msg.GetReviewId(), decision); err != nil {
		return connect.NewResponse(&agentspb.SubmitReviewResponse{
			Accepted: false,
			Message:  err.Error(),
		}), nil
	}

	return connect.NewResponse(&agentspb.SubmitReviewResponse{
		Accepted: true,
		Message:  "review " + action + "d",
	}), nil
}

func (s *Server) GetReview(ctx context.Context, req *connect.Request[agentspb.GetReviewRequest]) (*connect.Response[agentspb.GetReviewResponse], error) {
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}

	tenantID, err := s.resolveTenantID(ctx, req.Msg.GetTenantId())
	if err != nil {
		return nil, err
	}

	q := agentsquery.NewGetApprovalReviewByIDQuery(req.Msg.GetReviewId(), tenantID)
	res, err := sys.QueryBus.Execute(ctx, q)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if res == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("review not found"))
	}

	var data interface{} = res
	if resp, ok := res.(*query.Response); ok {
		data = resp.Data
	}
	if data == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("review not found"))
	}

	rm, ok := data.(*agentsquery.ApprovalReviewReadModel)
	if !ok {
		return nil, connect.NewError(connect.CodeInternal, errors.New("unexpected data type"))
	}

	return connect.NewResponse(&agentspb.GetReviewResponse{
		Review: approvalReviewToProto(rm),
	}), nil
}

func (s *Server) ListReviews(ctx context.Context, req *connect.Request[agentspb.ListReviewsRequest]) (*connect.Response[agentspb.ListReviewsResponse], error) {
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}

	tenantID, err := s.resolveTenantID(ctx, req.Msg.GetTenantId())
	if err != nil {
		return nil, err
	}

	var sessionID *string
	if req.Msg.SessionId != nil {
		sessionID = req.Msg.SessionId
	}

	var status *string
	if req.Msg.GetStatus() != agentspb.ApprovalReviewStatus_APPROVAL_REVIEW_STATUS_UNSPECIFIED {
		s := approvalStatusToString(req.Msg.GetStatus())
		status = &s
	}

	limit := int(req.Msg.GetLimit())
	offset := int(req.Msg.GetOffset())

	q := agentsquery.NewListApprovalReviewsQuery(tenantID, sessionID, status, limit, offset)
	res, err := sys.QueryBus.Execute(ctx, q)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	resp := &agentspb.ListReviewsResponse{}
	if res != nil {
		var data interface{} = res
		if qResp, ok := res.(*query.Response); ok {
			data = qResp.Data
		}
		if result, ok := data.(*agentsquery.ApprovalReviewsResult); ok {
			resp.Total = int32(result.Total)
			for i := range result.Reviews {
				resp.Reviews = append(resp.Reviews, approvalReviewToProto(&result.Reviews[i]))
			}
		}
	}

	return connect.NewResponse(resp), nil
}

// runtimeEventToProto converts a runtime Event to an AgentEvent proto.
func runtimeEventToProto(e *agentrt.Event) *agentspb.AgentEvent {
	proto := &agentspb.AgentEvent{
		Type:           string(e.Type),
		SessionId:      e.SessionID,
		TurnNumber:     e.TurnNumber,
		TextDelta:      e.TextDelta,
		ToolCallId:     e.ToolCallID,
		ToolName:       e.ToolName,
		ToolArgs:       e.ToolArgs,
		ToolResult:     e.ToolResult,
		ToolSuccess:    e.ToolSuccess,
		ToolDurationMs: e.ToolDuration,
		FinishReason:   e.Reason,
		Error:          e.Error,
		ReviewId:       e.ReviewID,
	}
	if e.Usage != nil {
		proto.PromptTokens = int32(e.Usage.PromptTokens)
		proto.CompletionTokens = int32(e.Usage.CompletionTokens)
		proto.TotalTokens = int32(e.Usage.TotalTokens)
	}

	// Populate spawn-specific fields in the proto Data
	if e.Type == agentrt.EventSpawnStart || e.Type == agentrt.EventSpawnEnd || e.Type == agentrt.EventSpawnError {
		// Spawn metadata is passed via e.Data — no special proto fields needed,
		// the frontend reads from the SSE event type and data fields.
	}

	// Populate approval-specific fields
	if e.Type == agentrt.EventApprovalRequested {
		if toolCalls, ok := e.Data["tool_calls"].([]gw.ToolCall); ok {
			for _, tc := range toolCalls {
				proto.PendingToolCalls = append(proto.PendingToolCalls, &agentspb.PendingToolCall{
					ToolCallId: tc.ID,
					ToolName:   tc.Function.Name,
					ToolArgs:   tc.Function.Arguments,
				})
			}
		}
	}
	if e.Type == agentrt.EventApprovalResolved {
		if action, ok := e.Data["action"].(string); ok {
			proto.ApprovalAction = action
		}
	}

	// Sandbox hot-path fields
	if e.SandboxID != "" {
		proto.SandboxId = e.SandboxID
	}
	if e.SandboxExitCode != 0 {
		proto.SandboxExitCode = int32(e.SandboxExitCode)
	}
	if e.SandboxDurationMs != 0 {
		proto.SandboxDurationMs = e.SandboxDurationMs
	}

	// Fallback hot-path fields
	if e.FallbackFromModel != "" {
		proto.FallbackFromModel = e.FallbackFromModel
	}
	if e.FallbackToModel != "" {
		proto.FallbackToModel = e.FallbackToModel
	}
	if e.FallbackAttempt != 0 {
		proto.FallbackAttempt = e.FallbackAttempt
	}

	return proto
}

func strPtr(s string) *string {
	return &s
}

// ============================================================================
// Helpers
// ============================================================================

func agentReadModelToProto(rm *agentsquery.AgentDefinitionReadModel) *agentspb.AgentDefinition {
	agent := &agentspb.AgentDefinition{
		Id:                  rm.ID,
		TenantId:            rm.TenantID,
		Name:                rm.Name,
		Model:               rm.Model,
		Tools:               rm.Tools,
		MaxTurns:            rm.MaxTurns,
		MaxToolCallsPerTurn: rm.MaxToolCallsPerTurn,
		Enabled:             rm.Enabled,
		CreatedAt:           utils.ParseTimestamp(rm.CreatedAt),
		UpdatedAt:           utils.ParseTimestamp(rm.UpdatedAt),
	}

	if rm.Description.Valid {
		agent.Description = rm.Description.String
	}
	if rm.SystemPrompt.Valid {
		agent.SystemPrompt = rm.SystemPrompt.String
	}

	if len(rm.Config) > 0 {
		var configMap map[string]interface{}
		if err := json.Unmarshal(rm.Config, &configMap); err == nil {
			if s, err := structpb.NewStruct(configMap); err == nil {
				agent.Config = s
			}
		}
	}

	return agent
}

func sessionReadModelToProto(rm *agentsquery.AgentSessionReadModel) *agentspb.AgentSession {
	session := &agentspb.AgentSession{
		Id:          rm.ID,
		TenantId:    rm.TenantID,
		AgentId:     rm.AgentID,
		Status:      stringToSessionStatus(rm.Status),
		TurnCount:   rm.TurnCount,
		TotalTokens: rm.TotalTokens,
		CreatedAt:   utils.ParseTimestamp(rm.CreatedAt),
		UpdatedAt:   utils.ParseTimestamp(rm.UpdatedAt),
	}

	if rm.CompletedAt.Valid {
		session.CompletedAt = utils.ParseTimestamp(rm.CompletedAt.String)
	}

	if len(rm.Metadata) > 0 {
		var metadataMap map[string]interface{}
		if err := json.Unmarshal(rm.Metadata, &metadataMap); err == nil {
			if s, err := structpb.NewStruct(metadataMap); err == nil {
				session.Metadata = s
			}
		}
	}

	return session
}

func turnReadModelToProto(rm *agentsquery.AgentSessionTurnReadModel) *agentspb.AgentSessionTurn {
	turn := &agentspb.AgentSessionTurn{
		Id:               rm.ID,
		SessionId:        rm.SessionID,
		TurnNumber:       rm.TurnNumber,
		Status:           stringToTurnStatus(rm.Status),
		PromptTokens:     rm.PromptTokens,
		CompletionTokens: rm.CompletionTokens,
		TotalTokens:      rm.TotalTokens,
		LatencyMs:        rm.LatencyMs,
		CreatedAt:        utils.ParseTimestamp(rm.CreatedAt),
	}

	if rm.UserInput.Valid {
		turn.UserInput = rm.UserInput.String
	}
	if rm.AssistantOutput.Valid {
		turn.AssistantOutput = rm.AssistantOutput.String
	}
	if rm.Error.Valid {
		turn.Error = rm.Error.String
	}
	if rm.CompletedAt.Valid {
		turn.CompletedAt = utils.ParseTimestamp(rm.CompletedAt.String)
	}
	if len(rm.ToolCalls) > 0 {
		turn.ToolCalls = string(rm.ToolCalls)
	}

	return turn
}

func sessionStatusToString(status agentspb.SessionStatus) string {
	switch status {
	case agentspb.SessionStatus_SESSION_STATUS_CREATED:
		return "created"
	case agentspb.SessionStatus_SESSION_STATUS_RUNNING:
		return "running"
	case agentspb.SessionStatus_SESSION_STATUS_WAITING_FOR_INPUT:
		return "waiting_for_input"
	case agentspb.SessionStatus_SESSION_STATUS_WAITING_FOR_APPROVAL:
		return "waiting_for_approval"
	case agentspb.SessionStatus_SESSION_STATUS_COMPLETED:
		return "completed"
	case agentspb.SessionStatus_SESSION_STATUS_FAILED:
		return "failed"
	case agentspb.SessionStatus_SESSION_STATUS_CANCELLED:
		return "cancelled"
	default:
		return ""
	}
}

func stringToSessionStatus(s string) agentspb.SessionStatus {
	switch s {
	case "created":
		return agentspb.SessionStatus_SESSION_STATUS_CREATED
	case "running":
		return agentspb.SessionStatus_SESSION_STATUS_RUNNING
	case "waiting_for_input":
		return agentspb.SessionStatus_SESSION_STATUS_WAITING_FOR_INPUT
	case "waiting_for_approval":
		return agentspb.SessionStatus_SESSION_STATUS_WAITING_FOR_APPROVAL
	case "completed":
		return agentspb.SessionStatus_SESSION_STATUS_COMPLETED
	case "failed":
		return agentspb.SessionStatus_SESSION_STATUS_FAILED
	case "cancelled":
		return agentspb.SessionStatus_SESSION_STATUS_CANCELLED
	default:
		return agentspb.SessionStatus_SESSION_STATUS_UNSPECIFIED
	}
}

func stringToTurnStatus(s string) agentspb.TurnStatus {
	switch s {
	case "pending":
		return agentspb.TurnStatus_TURN_STATUS_PENDING
	case "running":
		return agentspb.TurnStatus_TURN_STATUS_RUNNING
	case "completed":
		return agentspb.TurnStatus_TURN_STATUS_COMPLETED
	case "failed":
		return agentspb.TurnStatus_TURN_STATUS_FAILED
	default:
		return agentspb.TurnStatus_TURN_STATUS_UNSPECIFIED
	}
}

func approvalStatusToString(status agentspb.ApprovalReviewStatus) string {
	switch status {
	case agentspb.ApprovalReviewStatus_APPROVAL_REVIEW_STATUS_PENDING:
		return "pending"
	case agentspb.ApprovalReviewStatus_APPROVAL_REVIEW_STATUS_APPROVED:
		return "approved"
	case agentspb.ApprovalReviewStatus_APPROVAL_REVIEW_STATUS_DENIED:
		return "denied"
	case agentspb.ApprovalReviewStatus_APPROVAL_REVIEW_STATUS_EXPIRED:
		return "expired"
	case agentspb.ApprovalReviewStatus_APPROVAL_REVIEW_STATUS_CANCELLED:
		return "cancelled"
	default:
		return ""
	}
}

func stringToApprovalStatus(s string) agentspb.ApprovalReviewStatus {
	switch s {
	case "pending":
		return agentspb.ApprovalReviewStatus_APPROVAL_REVIEW_STATUS_PENDING
	case "approved":
		return agentspb.ApprovalReviewStatus_APPROVAL_REVIEW_STATUS_APPROVED
	case "denied":
		return agentspb.ApprovalReviewStatus_APPROVAL_REVIEW_STATUS_DENIED
	case "expired":
		return agentspb.ApprovalReviewStatus_APPROVAL_REVIEW_STATUS_EXPIRED
	case "cancelled":
		return agentspb.ApprovalReviewStatus_APPROVAL_REVIEW_STATUS_CANCELLED
	default:
		return agentspb.ApprovalReviewStatus_APPROVAL_REVIEW_STATUS_UNSPECIFIED
	}
}

// ============================================================================
// Sandbox Management
// ============================================================================

func (s *Server) GetSandboxOverview(ctx context.Context, req *connect.Request[agentspb.GetSandboxOverviewRequest]) (*connect.Response[agentspb.GetSandboxOverviewResponse], error) {
	// Tenant ID is optional for overview — it's a global health check.
	// We still try to resolve it but don't fail if missing.
	s.resolveTenantID(ctx, req.Msg.GetTenantId()) //nolint:errcheck

	if s.sandboxMgr == nil {
		return connect.NewResponse(&agentspb.GetSandboxOverviewResponse{
			Overview: &agentspb.SandboxOverview{
				Healthy: false,
			},
		}), nil
	}

	instances := s.sandboxMgr.ListInstances()
	config := s.sandboxMgr.GlobalConfig()

	running := 0
	for _, inst := range instances {
		if inst.Status == sandbox.StatusRunning {
			running++
		}
	}

	healthy := s.sandboxMgr.Healthy(ctx) == nil

	return connect.NewResponse(&agentspb.GetSandboxOverviewResponse{
		Overview: &agentspb.SandboxOverview{
			TotalInstances:   int32(len(instances)),
			RunningInstances: int32(running),
			MaxSandboxes:     int32(config.MaxSandboxes),
			Backend:          s.sandboxMgr.BackendName(),
			MaxCpu:           config.MaxCPU,
			MaxMemoryMb:      config.MaxMemoryMB,
			Healthy:          healthy,
		},
	}), nil
}

func (s *Server) ListSandboxInstances(ctx context.Context, req *connect.Request[agentspb.ListSandboxInstancesRequest]) (*connect.Response[agentspb.ListSandboxInstancesResponse], error) {
	tenantID, err := s.resolveTenantID(ctx, req.Msg.GetTenantId())
	if err != nil {
		return nil, err
	}

	// Return live in-memory instances from the sandbox manager
	var protoInstances []*agentspb.SandboxInstance
	if s.sandboxMgr != nil {
		instances := s.sandboxMgr.ListInstances()
		logger.WithFields(
			"tenant_id", tenantID,
			"total_instances", len(instances),
		).Debug("sandbox: listing instances")
		for _, inst := range instances {
			logger.WithFields(
				"sandbox_id", inst.ID,
				"session_id", inst.Config.SessionID,
				"inst_tenant_id", inst.Config.TenantID,
				"filter_tenant_id", tenantID,
				"status", inst.Status,
			).Debug("sandbox: checking instance")
			if inst.Config.TenantID != "" && inst.Config.TenantID != tenantID {
				continue
			}
			protoInstances = append(protoInstances, sandboxInstanceToProto(inst))
		}
	} else {
		logger.Debug("sandbox: sandboxMgr is nil")
	}

	// Also try to fetch from DB for historical instances
	sys, sysErr := cqrs.GetSystemFromContext(ctx)
	if sysErr != nil && s.ctx != nil {
		sys, sysErr = cqrs.GetSystemFromContext(s.ctx)
	}
	if sysErr == nil {
		var status *string
		if req.Msg.GetStatus() != agentspb.SandboxStatus_SANDBOX_STATUS_UNSPECIFIED {
			s := sandboxStatusToString(req.Msg.GetStatus())
			status = &s
		}
		q := agentsquery.NewListSandboxInstancesQuery(tenantID, status, int(req.Msg.GetLimit()), int(req.Msg.GetOffset()))
		if res, err := sys.QueryBus.Execute(ctx, q); err == nil && res != nil {
			var data interface{} = res
			if resp, ok := res.(*query.Response); ok {
				data = resp.Data
			}
			if result, ok := data.(*agentsquery.SandboxInstancesResult); ok {
				// Build a set of live sandbox IDs for quick lookup
				liveIDs := make(map[string]struct{}, len(protoInstances))
				for _, live := range protoInstances {
					liveIDs[live.Id] = struct{}{}
				}

				for i := range result.Instances {
					rm := &result.Instances[i]
					// Skip if already represented by a live instance
					if _, isLive := liveIDs[rm.ID]; isLive {
						continue
					}
					// If DB says "running" but no live instance exists, the container
					// is gone (exited, OOM-killed, etc.). Mark as "stopped" in DB
					// so it doesn't keep showing as running.
					if rm.Status == "running" {
						rm.Status = "stopped"
						if s.db != nil {
							go func(sandboxID string) {
								const uq = `UPDATE everstack.sandbox_instances SET status = 'stopped', destroyed_at = NOW() WHERE id = $1 AND status = 'running'`
								dbCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
								defer cancel()
								if _, err := s.db.ExecContext(dbCtx, uq, sandboxID); err != nil {
									logger.WithFields("sandbox_id", sandboxID, "error", err.Error()).
										Warn("sandbox: failed to mark stale instance as stopped")
								}
							}(rm.ID)
						}
					}
					protoInstances = append(protoInstances, sandboxInstanceReadModelToProto(rm))
				}
			}
		}
	}

	return connect.NewResponse(&agentspb.ListSandboxInstancesResponse{
		Instances: protoInstances,
		Total:     int32(len(protoInstances)),
	}), nil
}

func (s *Server) GetSandboxInstance(ctx context.Context, req *connect.Request[agentspb.GetSandboxInstanceRequest]) (*connect.Response[agentspb.GetSandboxInstanceResponse], error) {
	_, err := s.resolveTenantID(ctx, req.Msg.GetTenantId())
	if err != nil {
		return nil, err
	}

	// Try live instances first
	if s.sandboxMgr != nil {
		instances := s.sandboxMgr.ListInstances()
		for _, inst := range instances {
			if inst.ID == req.Msg.GetSandboxId() {
				return connect.NewResponse(&agentspb.GetSandboxInstanceResponse{
					Instance: sandboxInstanceToProto(inst),
				}), nil
			}
		}
	}

	return nil, connect.NewError(connect.CodeNotFound, errors.New("sandbox instance not found"))
}

func (s *Server) DestroySandbox(ctx context.Context, req *connect.Request[agentspb.DestroySandboxRequest]) (*connect.Response[agentspb.DestroySandboxResponse], error) {
	_, err := s.resolveTenantID(ctx, req.Msg.GetTenantId())
	if err != nil {
		return nil, err
	}

	if s.sandboxMgr == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("sandbox feature is not enabled"))
	}

	if err := s.sandboxMgr.Destroy(ctx, req.Msg.GetSessionId()); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	return connect.NewResponse(&agentspb.DestroySandboxResponse{
		Success: true,
		Message: "sandbox destroyed",
	}), nil
}

func (s *Server) ListSandboxExecutions(ctx context.Context, req *connect.Request[agentspb.ListSandboxExecutionsRequest]) (*connect.Response[agentspb.ListSandboxExecutionsResponse], error) {
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}

	tenantID, err := s.resolveTenantID(ctx, req.Msg.GetTenantId())
	if err != nil {
		return nil, err
	}

	q := agentsquery.NewListSandboxExecutionsQuery(tenantID, req.Msg.GetSandboxId(), int(req.Msg.GetLimit()), int(req.Msg.GetOffset()))
	res, err := sys.QueryBus.Execute(ctx, q)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	resp := &agentspb.ListSandboxExecutionsResponse{}
	if res != nil {
		var data interface{} = res
		if qResp, ok := res.(*query.Response); ok {
			data = qResp.Data
		}
		if result, ok := data.(*agentsquery.SandboxExecutionsResult); ok {
			resp.Total = int32(result.Total)
			for i := range result.Executions {
				resp.Executions = append(resp.Executions, sandboxExecutionToProto(&result.Executions[i]))
			}
		}
	}

	return connect.NewResponse(resp), nil
}

func (s *Server) GetSandboxStats(ctx context.Context, req *connect.Request[agentspb.GetSandboxStatsRequest]) (*connect.Response[agentspb.GetSandboxStatsResponse], error) {
	_, err := s.resolveTenantID(ctx, req.Msg.GetTenantId())
	if err != nil {
		return nil, err
	}

	if s.sandboxMgr == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("sandbox feature is not enabled"))
	}

	stats, err := s.sandboxMgr.Stats(ctx, req.Msg.GetSessionId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	return connect.NewResponse(&agentspb.GetSandboxStatsResponse{
		Stats: &agentspb.SandboxStats{
			CpuPercent:     stats.CPUPercent,
			MemoryUsage:    stats.MemoryUsage,
			MemoryLimit:    stats.MemoryLimit,
			MemoryPercent:  stats.MemoryPercent,
			NetworkRxBytes: stats.NetworkRxBytes,
			NetworkTxBytes: stats.NetworkTxBytes,
			BlockRead:      stats.BlockRead,
			BlockWrite:     stats.BlockWrite,
			Pids:           int32(stats.PIDs),
		},
	}), nil
}

// ============================================================================
// Spawn Tree
// ============================================================================

func (s *Server) GetSpawnTree(ctx context.Context, req *connect.Request[agentspb.GetSpawnTreeRequest]) (*connect.Response[agentspb.GetSpawnTreeResponse], error) {
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}

	tenantID, err := s.resolveTenantID(ctx, req.Msg.GetTenantId())
	if err != nil {
		return nil, err
	}

	q := agentsquery.NewGetSpawnTreeQuery(tenantID, req.Msg.GetTreeId())
	res, err := sys.QueryBus.Execute(ctx, q)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	resp := &agentspb.GetSpawnTreeResponse{}
	if res != nil {
		var data interface{} = res
		if qResp, ok := res.(*query.Response); ok {
			data = qResp.Data
		}
		if result, ok := data.(*agentsquery.SpawnTreeResult); ok {
			resp.Total = int32(result.Total)
			for i := range result.Nodes {
				resp.Nodes = append(resp.Nodes, spawnNodeReadModelToProto(&result.Nodes[i]))
			}
		}
	}

	return connect.NewResponse(resp), nil
}

func (s *Server) ListSpawnNodes(ctx context.Context, req *connect.Request[agentspb.ListSpawnNodesRequest]) (*connect.Response[agentspb.ListSpawnNodesResponse], error) {
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}

	tenantID, err := s.resolveTenantID(ctx, req.Msg.GetTenantId())
	if err != nil {
		return nil, err
	}

	q := agentsquery.NewListSpawnNodesQuery(tenantID, req.Msg.GetSessionId(), int(req.Msg.GetLimit()), int(req.Msg.GetOffset()))
	res, err := sys.QueryBus.Execute(ctx, q)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	resp := &agentspb.ListSpawnNodesResponse{}
	if res != nil {
		var data interface{} = res
		if qResp, ok := res.(*query.Response); ok {
			data = qResp.Data
		}
		if result, ok := data.(*agentsquery.SpawnTreeResult); ok {
			resp.Total = int32(result.Total)
			for i := range result.Nodes {
				resp.Nodes = append(resp.Nodes, spawnNodeReadModelToProto(&result.Nodes[i]))
			}
		}
	}

	return connect.NewResponse(resp), nil
}

func spawnNodeReadModelToProto(rm *agentsquery.SpawnTreeNodeReadModel) *agentspb.SpawnTreeNode {
	node := &agentspb.SpawnTreeNode{
		Id:               rm.ID,
		TreeId:           rm.TreeID,
		Depth:            rm.Depth,
		Status:           rm.Status,
		PromptTokens:     rm.PromptTokens,
		CompletionTokens: rm.CompletionTokens,
		TotalTokens:      rm.TotalTokens,
		StartedAt:        utils.ParseTimestamp(rm.StartedAt),
		TenantId:         rm.TenantID,
	}
	if rm.ParentNodeID.Valid {
		node.ParentNodeId = rm.ParentNodeID.String
	}
	if rm.AgentID.Valid {
		node.AgentId = rm.AgentID.String
	}
	if rm.Task.Valid {
		node.Task = rm.Task.String
	}
	if rm.Result.Valid {
		node.Result = rm.Result.String
	}
	if rm.CompletedAt.Valid {
		node.CompletedAt = utils.ParseTimestamp(rm.CompletedAt.String)
	}
	if rm.ExecutionID.Valid {
		node.ExecutionId = rm.ExecutionID.String
	}
	return node
}

// ============================================================================
// Sandbox Helpers
// ============================================================================

func sandboxInstanceToProto(inst *sandbox.Instance) *agentspb.SandboxInstance {
	pi := &agentspb.SandboxInstance{
		Id:          inst.ID,
		SessionId:   inst.Config.SessionID,
		TenantId:    inst.Config.TenantID,
		Backend:     inst.Backend,
		ContainerId: inst.ContainerID,
		Image:       inst.Config.Image,
		Status:      stringToSandboxStatus(string(inst.Status)),
		CreatedAt:   utils.ParseTimestamp(inst.CreatedAt.Format(time.RFC3339)),
	}
	if !inst.ExpiresAt.IsZero() {
		pi.ExpiresAt = utils.ParseTimestamp(inst.ExpiresAt.Format(time.RFC3339))
	}
	return pi
}

func sandboxInstanceReadModelToProto(rm *agentsquery.SandboxInstanceReadModel) *agentspb.SandboxInstance {
	pi := &agentspb.SandboxInstance{
		Id:          rm.ID,
		SessionId:   rm.SessionID,
		TenantId:    rm.TenantID,
		Backend:     rm.Backend,
		ContainerId: rm.ContainerID,
		Image:       rm.Image,
		Status:      stringToSandboxStatus(rm.Status),
		CreatedAt:   utils.ParseTimestamp(rm.CreatedAt),
	}
	if rm.ExpiresAt.Valid {
		pi.ExpiresAt = utils.ParseTimestamp(rm.ExpiresAt.String)
	}
	return pi
}

func sandboxExecutionToProto(rm *agentsquery.SandboxExecutionReadModel) *agentspb.SandboxExecution {
	pe := &agentspb.SandboxExecution{
		Id:         rm.ID,
		SandboxId:  rm.SandboxID,
		SessionId:  rm.SessionID,
		Command:    rm.Command,
		ExitCode:   int32(rm.ExitCode),
		DurationMs: rm.DurationMs,
		TimedOut:   rm.TimedOut,
		CreatedAt:  utils.ParseTimestamp(rm.CreatedAt),
	}
	if rm.ToolName.Valid {
		pe.ToolName = rm.ToolName.String
	}
	if rm.ToolCallID.Valid {
		pe.ToolCallId = rm.ToolCallID.String
	}
	if rm.Language.Valid {
		pe.Language = rm.Language.String
	}
	if rm.Stdout.Valid {
		pe.Stdout = rm.Stdout.String
	}
	if rm.Stderr.Valid {
		pe.Stderr = rm.Stderr.String
	}
	return pe
}

func sandboxStatusToString(status agentspb.SandboxStatus) string {
	switch status {
	case agentspb.SandboxStatus_SANDBOX_STATUS_PENDING:
		return "pending"
	case agentspb.SandboxStatus_SANDBOX_STATUS_RUNNING:
		return "running"
	case agentspb.SandboxStatus_SANDBOX_STATUS_STOPPED:
		return "stopped"
	case agentspb.SandboxStatus_SANDBOX_STATUS_FAILED:
		return "failed"
	default:
		return ""
	}
}

func stringToSandboxStatus(s string) agentspb.SandboxStatus {
	switch s {
	case "pending":
		return agentspb.SandboxStatus_SANDBOX_STATUS_PENDING
	case "running":
		return agentspb.SandboxStatus_SANDBOX_STATUS_RUNNING
	case "stopped":
		return agentspb.SandboxStatus_SANDBOX_STATUS_STOPPED
	case "failed":
		return agentspb.SandboxStatus_SANDBOX_STATUS_FAILED
	default:
		return agentspb.SandboxStatus_SANDBOX_STATUS_UNSPECIFIED
	}
}

func approvalReviewToProto(rm *agentsquery.ApprovalReviewReadModel) *agentspb.ApprovalReview {
	review := &agentspb.ApprovalReview{
		Id:            rm.ID,
		SessionId:     rm.SessionID,
		TenantId:      rm.TenantID,
		AgentId:       rm.AgentID,
		TurnNumber:    rm.TurnNumber,
		Iteration:     rm.Iteration,
		Status:        stringToApprovalStatus(rm.Status),
		DefaultAction: rm.DefaultAction,
		RequestedAt:   utils.ParseTimestamp(rm.RequestedAt),
		ExpiresAt:     utils.ParseTimestamp(rm.ExpiresAt),
	}

	if rm.ResolvedAt.Valid {
		review.ResolvedAt = utils.ParseTimestamp(rm.ResolvedAt.String)
	}
	if rm.ResolvedBy.Valid {
		review.ResolvedBy = rm.ResolvedBy.String
	}
	if rm.ResolutionReason.Valid {
		review.ResolutionReason = rm.ResolutionReason.String
	}

	// Parse tool_calls JSON into proto
	if len(rm.ToolCalls) > 0 {
		var toolCalls []struct {
			ID       string `json:"id"`
			Function struct {
				Name      string `json:"name"`
				Arguments string `json:"arguments"`
			} `json:"function"`
		}
		if err := json.Unmarshal(rm.ToolCalls, &toolCalls); err == nil {
			for _, tc := range toolCalls {
				review.ToolCalls = append(review.ToolCalls, &agentspb.PendingToolCall{
					ToolCallId: tc.ID,
					ToolName:   tc.Function.Name,
					ToolArgs:   tc.Function.Arguments,
				})
			}
		}
	}

	// Parse decisions JSON into proto
	if len(rm.Decisions) > 0 {
		var decisions []agentrt.PerToolDecision
		if err := json.Unmarshal(rm.Decisions, &decisions); err == nil {
			for _, d := range decisions {
				action := agentspb.ApprovalAction_APPROVAL_ACTION_APPROVE
				if d.Action == "deny" {
					action = agentspb.ApprovalAction_APPROVAL_ACTION_DENY
				}
				review.Decisions = append(review.Decisions, &agentspb.ToolCallDecision{
					ToolCallId: d.ToolCallID,
					Action:     action,
					Reason:     d.Reason,
				})
			}
		}
	}

	return review
}
