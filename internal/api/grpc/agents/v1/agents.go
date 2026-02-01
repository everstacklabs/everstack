package v1

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"connectrpc.com/connect"
	agentrt "github.com/everstacklabs/everstack/internal/agents/runtime"
	agentscmd "github.com/everstacklabs/everstack/internal/commands/handlers/agents"
	"github.com/everstacklabs/everstack/internal/cqrs"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/lib/utils"
	"github.com/everstacklabs/everstack/internal/query"
	agentsquery "github.com/everstacklabs/everstack/internal/query/handlers/agents"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"google.golang.org/protobuf/types/known/structpb"
)

// resolveTenantID extracts the tenant ID from context or request, returning
// an error if neither provides one. This prevents cross-tenant data leaks
// when tenant middleware is misconfigured.
func resolveTenantID(ctx context.Context, requestTenantID string) (string, error) {
	tenantID := contextkeys.GetTenantID(ctx)
	if tenantID == "" {
		tenantID = requestTenantID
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

	tenantID, err := resolveTenantID(ctx, req.Msg.GetTenantId())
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

	tenantID, err := resolveTenantID(ctx, req.Msg.GetTenantId())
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

	tenantID, err := resolveTenantID(ctx, req.Msg.GetTenantId())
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

	tenantID, err := resolveTenantID(ctx, req.Msg.GetTenantId())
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

	tenantID, err := resolveTenantID(ctx, req.Msg.GetTenantId())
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

	tenantID, err := resolveTenantID(ctx, req.Msg.GetTenantId())
	if err != nil {
		return nil, err
	}
	userID := contextkeys.GetUserID(ctx)

	// Verify agent exists
	agentQ := agentsquery.NewGetAgentByIDQuery(req.Msg.GetAgentId(), tenantID)
	agentRes, err := sys.QueryBus.Execute(ctx, agentQ)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if agentRes == nil {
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

	tenantID, err := resolveTenantID(ctx, req.Msg.GetTenantId())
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

	tenantID, err := resolveTenantID(ctx, req.Msg.GetTenantId())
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

	tenantID, err := resolveTenantID(ctx, req.Msg.GetTenantId())
	if err != nil {
		return nil, err
	}

	// Look up session
	sessionQ := agentsquery.NewGetSessionByIDQuery(req.Msg.GetSessionId(), tenantID)
	sessionRes, err := sys.QueryBus.Execute(ctx, sessionQ)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if sessionRes == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}

	var sessionData interface{} = sessionRes
	if resp, ok := sessionRes.(*query.Response); ok {
		sessionData = resp.Data
	}
	swt, ok := sessionData.(*agentsquery.SessionWithTurns)
	if !ok {
		return nil, connect.NewError(connect.CodeInternal, errors.New("unexpected session data type"))
	}

	// Check session status
	if swt.Session.Status == "completed" || swt.Session.Status == "cancelled" || swt.Session.Status == "failed" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("session is already "+swt.Session.Status))
	}

	// Look up agent definition
	agentQ := agentsquery.NewGetAgentByIDQuery(swt.Session.AgentID, tenantID)
	agentRes, err := sys.QueryBus.Execute(ctx, agentQ)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if agentRes == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("agent definition not found"))
	}

	var agentData interface{} = agentRes
	if resp, ok := agentRes.(*query.Response); ok {
		agentData = resp.Data
	}
	agent, ok := agentData.(*agentsquery.AgentDefinitionReadModel)
	if !ok {
		return nil, connect.NewError(connect.CodeInternal, errors.New("unexpected agent data type"))
	}

	// Check max turns
	nextTurnNumber := int32(len(swt.Turns)) + 1
	if nextTurnNumber > agent.MaxTurns {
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
	} else if result.FinishReason == "stop" || result.FinishReason == "end_turn" {
		sessionStatus = "completed"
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

	return connect.NewResponse(&agentspb.CancelSessionResponse{
		Success: true,
		Message: "session cancellation dispatched",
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

	tenantID, err := resolveTenantID(ctx, req.Msg.GetTenantId())
	if err != nil {
		return err
	}

	// Look up session
	sessionQ := agentsquery.NewGetSessionByIDQuery(req.Msg.GetSessionId(), tenantID)
	sessionRes, err := sys.QueryBus.Execute(ctx, sessionQ)
	if err != nil {
		return connect.NewError(connect.CodeInternal, err)
	}
	if sessionRes == nil {
		return connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}

	var sessionData interface{} = sessionRes
	if resp, ok := sessionRes.(*query.Response); ok {
		sessionData = resp.Data
	}
	swt, ok := sessionData.(*agentsquery.SessionWithTurns)
	if !ok {
		return connect.NewError(connect.CodeInternal, errors.New("unexpected session data type"))
	}

	// Check session status
	if swt.Session.Status == "completed" || swt.Session.Status == "cancelled" || swt.Session.Status == "failed" {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("session is already "+swt.Session.Status))
	}

	// Look up agent definition
	agentQ := agentsquery.NewGetAgentByIDQuery(swt.Session.AgentID, tenantID)
	agentRes, err := sys.QueryBus.Execute(ctx, agentQ)
	if err != nil {
		return connect.NewError(connect.CodeInternal, err)
	}
	if agentRes == nil {
		return connect.NewError(connect.CodeNotFound, errors.New("agent definition not found"))
	}

	var agentData interface{} = agentRes
	if resp, ok := agentRes.(*query.Response); ok {
		agentData = resp.Data
	}
	agent, ok := agentData.(*agentsquery.AgentDefinitionReadModel)
	if !ok {
		return connect.NewError(connect.CodeInternal, errors.New("unexpected agent data type"))
	}

	// Check session-level max turns
	nextStreamTurnNumber := int32(len(swt.Turns)) + 1
	if nextStreamTurnNumber > agent.MaxTurns {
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

	loopConfig := agentrt.LoopConfig{
		MaxIterations:       0, // Use loop default (25 iterations per turn)
		MaxToolCallsPerTurn: agent.MaxToolCallsPerTurn,
		EnableStreaming:      enableStreaming,
		TurnTimeout:         turnTimeout,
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
	}

	// Prepare session first (creates runner but does NOT start goroutine)
	emitter, err := s.sessionMgr.PrepareSession(swt.Session.ID, agent.ID, tenantID, loopInput, config)
	if err != nil {
		return connect.NewError(connect.CodeInternal, err)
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
	if err := s.sessionMgr.LaunchSession(ctx, swt.Session.ID, loopInput); err != nil {
		return connect.NewError(connect.CodeInternal, err)
	}

	runner := s.sessionMgr.GetRunner(swt.Session.ID)
	if runner == nil {
		return connect.NewError(connect.CodeInternal, errors.New("session runner not found after start"))
	}

	// Stream events to client until session ends
	for {
		select {
		case <-ctx.Done():
			return nil
		case event, ok := <-eventCh:
			if !ok {
				return nil
			}
			protoEvent := runtimeEventToProto(&event)
			if err := stream.Send(protoEvent); err != nil {
				return err
			}
			// Stop streaming when session ends
			if event.Type == agentrt.EventSessionEnd || event.Type == agentrt.EventSessionError {
				return nil
			}
		case <-runner.Done():
			// Drain remaining events
			for {
				select {
				case event := <-eventCh:
					protoEvent := runtimeEventToProto(&event)
					_ = stream.Send(protoEvent)
				default:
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

	tenantID, err := resolveTenantID(ctx, req.Msg.GetTenantId())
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

	tenantID, err := resolveTenantID(ctx, req.Msg.GetTenantId())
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

	tenantID, err := resolveTenantID(ctx, req.Msg.GetTenantId())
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
