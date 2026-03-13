package v1

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"reflect"

	"connectrpc.com/connect"
	agentscmd "github.com/everstacklabs/everstack/internal/commands/handlers/agents"
	"github.com/everstacklabs/everstack/internal/cqrs"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/lib/utils"
	"github.com/everstacklabs/everstack/internal/query"
	agentsquery "github.com/everstacklabs/everstack/internal/query/handlers/agents"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/telemetry"
	attrs "github.com/everstacklabs/everstack/internal/telemetry/attributes"
	"github.com/everstacklabs/everstack/internal/trooper"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"go.opentelemetry.io/otel/attribute"
	"google.golang.org/protobuf/types/known/structpb"
)

// defaultStr returns s if non-empty, otherwise fallback.
func defaultStr(s, fallback string) string {
	if s != "" {
		return s
	}
	return fallback
}

// ─── Agent Lifecycle ──────────────────────────────────────────────────────

func (s *Server) ProvisionAgent(ctx context.Context, req *connect.Request[agentspb.ProvisionAgentRequest]) (*connect.Response[agentspb.ProvisionAgentResponse], error) {
	spanCtx, span := telemetry.StartGatewaySpan(ctx, "agents.provision_agent")
	ctx = spanCtx
	defer span.End()
	telemetry.AddSpanEvent(span, attrs.EventRequestReceived)
	span.SetAttributes(attribute.String(attrs.AgentID, req.Msg.GetAgentId()))

	if s.trooperMgr == nil {
		err := errors.New("trooper manager not available")
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}

	tenantID, err := s.resolveTenantID(ctx, req.Msg.GetTenantId())
	if err != nil {
		telemetry.RecordError(span, err)
		return nil, err
	}
	userID := contextkeys.GetUserID(ctx)
	span.SetAttributes(
		attribute.String(attrs.TenantID, tenantID),
		attribute.String(attrs.UserID, userID),
	)

	// Load agent via query bus
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}

	q := agentsquery.NewGetAgentByIDQuery(req.Msg.GetAgentId(), tenantID)
	res, err := sys.QueryBus.Execute(ctx, q)
	if err != nil {
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if res == nil {
		err = errors.New("agent not found")
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeNotFound, err)
	}

	var data interface{} = res
	if resp, ok := res.(*query.Response); ok {
		data = resp.Data
	}

	rm, ok := data.(*agentsquery.AgentDefinitionReadModel)
	if !ok {
		err = errors.New("unexpected data type")
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	// Verify lifecycle_mode == "persistent"
	if strings.ToLower(rm.LifecycleMode) != "persistent" {
		err = fmt.Errorf("agent %s has lifecycle_mode %q; only persistent agents can be provisioned", rm.ID, rm.LifecycleMode)
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}

	// Dispatch ProvisionAgentCommand (sets lifecycle_status to "provisioning")
	cmd := agentscmd.NewProvisionAgentCommand(rm.ID, tenantID, userID, "")
	if err := sys.CommandBus.Dispatch(ctx, cmd); err != nil {
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	// Check if the agent config specifies a linked sandbox (skip provisioning a new one)
	var linkedSessionID string
	if len(rm.Config) > 0 {
		var agentCfg map[string]interface{}
		if err := json.Unmarshal(rm.Config, &agentCfg); err == nil {
			if sbx, ok := agentCfg["sandbox"].(map[string]interface{}); ok {
				if lsid, ok := sbx["linked_session_id"].(string); ok && lsid != "" {
					linkedSessionID = lsid
				}
			}
		}
	}

	if linkedSessionID != "" {
		// Link to existing sandbox: verify it exists and belongs to same tenant
		if s.sandboxMgr != nil {
			inst, linkErr := s.sandboxMgr.GetLinked(ctx, linkedSessionID, "trp-"+rm.ID, tenantID)
			if linkErr != nil {
				telemetry.RecordError(span, linkErr)
				return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("cannot link sandbox: %w", linkErr))
			}

			// Create a primary session for the persistent agent
			linkedPrimaryCmd := agentscmd.NewCreateSessionCommand(tenantID, rm.ID, map[string]interface{}{
				"source": "system",
				"type":   "primary",
			}, defaultStr(contextkeys.GetUserID(ctx), "system"), "")
			if dispatchErr := sys.CommandBus.Dispatch(ctx, linkedPrimaryCmd); dispatchErr != nil {
				logger.WithFields("agent_id", rm.ID, "error", dispatchErr.Error()).
					Warn("failed to create primary session during linked provisioning")
			}
			linkedPrimarySessionID := linkedPrimaryCmd.AggregateID()

			// Wait for the session projection before referencing it as a FK
			if s.db != nil {
				waitCtx, waitCancel := context.WithTimeout(ctx, 5*time.Second)
				defer waitCancel()
				for {
					var exists bool
					_ = s.db.GetContext(waitCtx, &exists, `SELECT EXISTS(SELECT 1 FROM agent_sessions WHERE id = $1)`, linkedPrimarySessionID)
					if exists {
						break
					}
					select {
					case <-waitCtx.Done():
						logger.WithFields("agent_id", rm.ID, "session_id", linkedPrimarySessionID).
							Warn("timed out waiting for primary session projection (linked)")
						break
					case <-time.After(100 * time.Millisecond):
					}
					if waitCtx.Err() != nil {
						break
					}
				}
			}

			// Update agent_definitions: lifecycle_status='idle', sandbox_id, primary_session_id
			if s.db != nil {
				_, dbErr := s.db.ExecContext(ctx, `
					UPDATE agent_definitions
					SET lifecycle_status = 'idle', sandbox_id = $2, primary_session_id = $3, updated_at = NOW()
					WHERE id = $1
				`, rm.ID, inst.ID, linkedPrimarySessionID)
				if dbErr != nil {
					logger.WithFields("agent_id", rm.ID, "error", dbErr.Error()).
						Warn("failed to update agent lifecycle_status after linking sandbox")
				}
			}

			span.SetAttributes(attribute.String("sandbox_id", inst.ID))
			telemetry.AddSpanEvent(span, attrs.EventRequestComplete)

			agent := agentReadModelToProto(rm)
			agent.LifecycleStatus = agentspb.AgentLifecycleStatus_AGENT_LIFECYCLE_STATUS_IDLE
			agent.SandboxId = inst.ID

			return connect.NewResponse(&agentspb.ProvisionAgentResponse{
				Agent: agent,
			}), nil
		}
		err := errors.New("sandbox manager not available for linked sandbox")
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}

	cfg := buildProvisionConfigFromReadModel(rm, tenantID)
	sandboxID, err := s.trooperMgr.Provision(ctx, cfg)
	if err != nil {
		telemetry.RecordError(span, err)
		// Rollback lifecycle_status so agent doesn't stay stuck in "provisioning".
		// Use context.Background() — the request context may have timed out
		// which would cause this DB update to fail silently.
		if s.db != nil {
			s.db.ExecContext(context.Background(), `UPDATE agent_definitions SET lifecycle_status = 'created', updated_at = NOW() WHERE id = $1`, rm.ID)
		}
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	// Create a primary session for the persistent agent.
	// All triggers (peer messages, webhooks, cron) route through this session.
	primarySessionCmd := agentscmd.NewCreateSessionCommand(tenantID, rm.ID, map[string]interface{}{
		"source": "system",
		"type":   "primary",
	}, defaultStr(contextkeys.GetUserID(ctx), "system"), "")
	if err := sys.CommandBus.Dispatch(ctx, primarySessionCmd); err != nil {
		logger.WithFields("agent_id", rm.ID, "error", err.Error()).
			Warn("failed to create primary session during provisioning")
		// Still set to idle with sandbox — session can be created later.
		// Use context.Background() to ensure this succeeds even if request ctx timed out.
		if s.db != nil {
			s.db.ExecContext(context.Background(), `
				UPDATE agent_definitions SET lifecycle_status = 'idle', sandbox_id = $2, updated_at = NOW()
				WHERE id = $1
			`, rm.ID, sandboxID)
		}
		agent := agentReadModelToProto(rm)
		agent.LifecycleStatus = agentspb.AgentLifecycleStatus_AGENT_LIFECYCLE_STATUS_IDLE
		agent.SandboxId = sandboxID
		return connect.NewResponse(&agentspb.ProvisionAgentResponse{Agent: agent}), nil
	}
	primarySessionID := primarySessionCmd.AggregateID()

	// Wait for the session projection to persist the row before referencing it
	// as a foreign key in agent_definitions. The CQRS projection runs async,
	// so the INSERT into agent_sessions may not have completed yet.
	if s.db != nil {
		waitCtx, waitCancel := context.WithTimeout(ctx, 5*time.Second)
		defer waitCancel()
		for {
			var exists bool
			_ = s.db.GetContext(waitCtx, &exists, `SELECT EXISTS(SELECT 1 FROM agent_sessions WHERE id = $1)`, primarySessionID)
			if exists {
				break
			}
			select {
			case <-waitCtx.Done():
				logger.WithFields("agent_id", rm.ID, "session_id", primarySessionID).
					Warn("timed out waiting for primary session projection")
				break
			case <-time.After(100 * time.Millisecond):
			}
			if waitCtx.Err() != nil {
				break
			}
		}
	}

	// Update agent_definitions: lifecycle_status='idle', sandbox_id, primary_session_id.
	// Use context.Background() — the request context may have timed out during
	// the session projection wait, but we still need to persist the result.
	if s.db != nil {
		_, dbErr := s.db.ExecContext(context.Background(), `
			UPDATE agent_definitions
			SET lifecycle_status = 'idle', sandbox_id = $2, primary_session_id = $3, updated_at = NOW()
			WHERE id = $1
		`, rm.ID, sandboxID, primarySessionID)
		if dbErr != nil {
			logger.WithFields("agent_id", rm.ID, "error", dbErr.Error()).
				Warn("failed to update agent lifecycle_status after provisioning")
		}
	}

	span.SetAttributes(attribute.String("sandbox_id", sandboxID))
	telemetry.AddSpanEvent(span, attrs.EventRequestComplete)

	// Re-read the agent for the response
	agent := agentReadModelToProto(rm)
	agent.LifecycleStatus = agentspb.AgentLifecycleStatus_AGENT_LIFECYCLE_STATUS_IDLE
	agent.SandboxId = sandboxID

	return connect.NewResponse(&agentspb.ProvisionAgentResponse{
		Agent: agent,
	}), nil
}

func (s *Server) SleepAgent(ctx context.Context, req *connect.Request[agentspb.SleepAgentRequest]) (*connect.Response[agentspb.SleepAgentResponse], error) {
	spanCtx, span := telemetry.StartGatewaySpan(ctx, "agents.sleep_agent")
	ctx = spanCtx
	defer span.End()
	telemetry.AddSpanEvent(span, attrs.EventRequestReceived)
	span.SetAttributes(attribute.String(attrs.AgentID, req.Msg.GetAgentId()))

	if s.trooperMgr == nil {
		err := errors.New("trooper manager not available")
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}

	tenantID, err := s.resolveTenantID(ctx, req.Msg.GetTenantId())
	if err != nil {
		telemetry.RecordError(span, err)
		return nil, err
	}
	span.SetAttributes(attribute.String(attrs.TenantID, tenantID))

	// Load agent via query bus
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}

	q := agentsquery.NewGetAgentByIDQuery(req.Msg.GetAgentId(), tenantID)
	res, err := sys.QueryBus.Execute(ctx, q)
	if err != nil {
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if res == nil {
		err = errors.New("agent not found")
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeNotFound, err)
	}

	var data interface{} = res
	if resp, ok := res.(*query.Response); ok {
		data = resp.Data
	}

	rm, ok := data.(*agentsquery.AgentDefinitionReadModel)
	if !ok {
		err = errors.New("unexpected data type")
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	// Verify lifecycle_mode == "persistent" and lifecycle_status == "running"
	if strings.ToLower(rm.LifecycleMode) != "persistent" {
		err = fmt.Errorf("agent %s has lifecycle_mode %q; only persistent agents can be put to sleep", rm.ID, rm.LifecycleMode)
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	lcStatus := strings.ToLower(rm.LifecycleStatus)
	if lcStatus != "running" && lcStatus != "idle" {
		err = fmt.Errorf("agent %s has lifecycle_status %q; only running or idle agents can be put to sleep", rm.ID, rm.LifecycleStatus)
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}

	// Call trooperMgr.Sleep with the agent ID
	if err := s.trooperMgr.Sleep(ctx, req.Msg.GetAgentId()); err != nil {
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	// Update agent_definitions: lifecycle_status='sleeping'
	if s.db != nil {
		_, dbErr := s.db.ExecContext(ctx, `
			UPDATE agent_definitions SET lifecycle_status = 'sleeping', updated_at = NOW()
			WHERE id = $1
		`, req.Msg.GetAgentId())
		if dbErr != nil {
			logger.WithFields("agent_id", req.Msg.GetAgentId(), "error", dbErr.Error()).
				Warn("failed to update agent lifecycle_status to sleeping")
		}
	}

	telemetry.AddSpanEvent(span, attrs.EventRequestComplete)

	return connect.NewResponse(&agentspb.SleepAgentResponse{
		Success: true,
		Message: "agent is sleeping",
	}), nil
}

func (s *Server) WakeAgent(ctx context.Context, req *connect.Request[agentspb.WakeAgentRequest]) (*connect.Response[agentspb.WakeAgentResponse], error) {
	spanCtx, span := telemetry.StartGatewaySpan(ctx, "agents.wake_agent")
	ctx = spanCtx
	defer span.End()
	telemetry.AddSpanEvent(span, attrs.EventRequestReceived)
	span.SetAttributes(attribute.String(attrs.AgentID, req.Msg.GetAgentId()))

	if s.trooperMgr == nil {
		err := errors.New("trooper manager not available")
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}

	tenantID, err := s.resolveTenantID(ctx, req.Msg.GetTenantId())
	if err != nil {
		telemetry.RecordError(span, err)
		return nil, err
	}
	span.SetAttributes(attribute.String(attrs.TenantID, tenantID))

	// Load agent via query bus
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}

	q := agentsquery.NewGetAgentByIDQuery(req.Msg.GetAgentId(), tenantID)
	res, err := sys.QueryBus.Execute(ctx, q)
	if err != nil {
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if res == nil {
		err = errors.New("agent not found")
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeNotFound, err)
	}

	var data interface{} = res
	if resp, ok := res.(*query.Response); ok {
		data = resp.Data
	}

	rm, ok := data.(*agentsquery.AgentDefinitionReadModel)
	if !ok {
		err = errors.New("unexpected data type")
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	// Verify lifecycle_mode == "persistent" and lifecycle_status == "sleeping"
	if strings.ToLower(rm.LifecycleMode) != "persistent" {
		err = fmt.Errorf("agent %s has lifecycle_mode %q; only persistent agents can be woken", rm.ID, rm.LifecycleMode)
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	if strings.ToLower(rm.LifecycleStatus) != "sleeping" {
		err = fmt.Errorf("agent %s has lifecycle_status %q; only sleeping agents can be woken", rm.ID, rm.LifecycleStatus)
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}

	// Call trooperMgr.Wake with the agent ID
	if err := s.trooperMgr.Wake(ctx, req.Msg.GetAgentId()); err != nil {
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	// Update agent_definitions: lifecycle_status='idle' (not 'running' — no turn is active yet)
	if s.db != nil {
		_, dbErr := s.db.ExecContext(ctx, `
			UPDATE agent_definitions SET lifecycle_status = 'idle', updated_at = NOW()
			WHERE id = $1
		`, req.Msg.GetAgentId())
		if dbErr != nil {
			logger.WithFields("agent_id", req.Msg.GetAgentId(), "error", dbErr.Error()).
				Warn("failed to update agent lifecycle_status to idle")
		}
	}

	telemetry.AddSpanEvent(span, attrs.EventRequestComplete)

	// Return the updated agent
	agent := agentReadModelToProto(rm)
	agent.LifecycleStatus = agentspb.AgentLifecycleStatus_AGENT_LIFECYCLE_STATUS_IDLE

	return connect.NewResponse(&agentspb.WakeAgentResponse{
		Agent: agent,
	}), nil
}

// ─── Agent Links ──────────────────────────────────────────────────────────

func (s *Server) CreateAgentLink(ctx context.Context, req *connect.Request[agentspb.CreateAgentLinkRequest]) (*connect.Response[agentspb.CreateAgentLinkResponse], error) {
	spanCtx, span := telemetry.StartGatewaySpan(ctx, "agents.create_agent_link")
	ctx = spanCtx
	defer span.End()
	telemetry.AddSpanEvent(span, attrs.EventRequestReceived)

	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}

	tenantID, err := s.resolveTenantID(ctx, req.Msg.GetTenantId())
	if err != nil {
		telemetry.RecordError(span, err)
		return nil, err
	}
	userID := contextkeys.GetUserID(ctx)
	span.SetAttributes(
		attribute.String(attrs.TenantID, tenantID),
		attribute.String(attrs.UserID, userID),
		attribute.String(attrs.AgentID, req.Msg.GetSourceAgentId()),
	)

	var config map[string]interface{}
	if req.Msg.GetConfig() != nil {
		config = req.Msg.GetConfig().AsMap()
	}

	cmd := agentscmd.NewCreateAgentLinkCommand(
		tenantID,
		req.Msg.GetSourceAgentId(),
		req.Msg.GetTargetType(),
		req.Msg.GetTargetId(),
		req.Msg.GetTargetName(),
		protoAgentLinkTypeToString(req.Msg.GetLinkType()),
		protoAgentLinkProtocolToString(req.Msg.GetProtocol()),
		config,
		userID, "",
	)

	if err := sys.CommandBus.Dispatch(ctx, cmd); err != nil {
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	telemetry.AddSpanEvent(span, attrs.EventRequestComplete)

	return connect.NewResponse(&agentspb.CreateAgentLinkResponse{
		Link: &agentspb.AgentLink{
			Id:            cmd.ID,
			TenantId:      tenantID,
			SourceAgentId: req.Msg.GetSourceAgentId(),
			TargetType:    req.Msg.GetTargetType(),
			TargetId:      req.Msg.GetTargetId(),
		},
	}), nil
}

func (s *Server) ListAgentLinks(ctx context.Context, req *connect.Request[agentspb.ListAgentLinksRequest]) (*connect.Response[agentspb.ListAgentLinksResponse], error) {
	spanCtx, span := telemetry.StartGatewaySpan(ctx, "agents.list_agent_links")
	ctx = spanCtx
	defer span.End()
	telemetry.AddSpanEvent(span, attrs.EventRequestReceived)
	span.SetAttributes(attribute.String(attrs.AgentID, req.Msg.GetAgentId()))

	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}

	tenantID, err := s.resolveTenantID(ctx, req.Msg.GetTenantId())
	if err != nil {
		telemetry.RecordError(span, err)
		return nil, err
	}
	span.SetAttributes(attribute.String(attrs.TenantID, tenantID))

	q := agentsquery.NewListAgentLinksQuery(tenantID, req.Msg.GetAgentId())
	res, err := sys.QueryBus.Execute(ctx, q)
	if err != nil {
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	var data interface{} = res
	if resp, ok := res.(*query.Response); ok {
		data = resp.Data
	}

	links, ok := data.([]agentsquery.AgentLinkReadModel)
	if !ok {
		err = errors.New("unexpected data type")
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	var protos []*agentspb.AgentLink
	for _, l := range links {
		protos = append(protos, agentLinkReadModelToProto(&l))
	}

	telemetry.AddSpanEvent(span, attrs.EventRequestComplete)

	return connect.NewResponse(&agentspb.ListAgentLinksResponse{
		Links: protos,
		Total: int32(len(protos)),
	}), nil
}

func (s *Server) DeleteAgentLink(ctx context.Context, req *connect.Request[agentspb.DeleteAgentLinkRequest]) (*connect.Response[agentspb.DeleteAgentLinkResponse], error) {
	spanCtx, span := telemetry.StartGatewaySpan(ctx, "agents.delete_agent_link")
	ctx = spanCtx
	defer span.End()
	telemetry.AddSpanEvent(span, attrs.EventRequestReceived)

	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}

	tenantID, err := s.resolveTenantID(ctx, req.Msg.GetTenantId())
	if err != nil {
		telemetry.RecordError(span, err)
		return nil, err
	}
	userID := contextkeys.GetUserID(ctx)
	span.SetAttributes(
		attribute.String(attrs.TenantID, tenantID),
		attribute.String(attrs.UserID, userID),
	)

	cmd := agentscmd.NewDeleteAgentLinkCommand(req.Msg.GetLinkId(), tenantID, userID, "")
	if err := sys.CommandBus.Dispatch(ctx, cmd); err != nil {
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	telemetry.AddSpanEvent(span, attrs.EventRequestComplete)

	return connect.NewResponse(&agentspb.DeleteAgentLinkResponse{
		Success: true,
		Message: "link deleted",
	}), nil
}

// ─── Agent Channel Bindings ───────────────────────────────────────────────

func (s *Server) BindAgentChannel(ctx context.Context, req *connect.Request[agentspb.BindAgentChannelRequest]) (*connect.Response[agentspb.BindAgentChannelResponse], error) {
	spanCtx, span := telemetry.StartGatewaySpan(ctx, "agents.bind_agent_channel")
	ctx = spanCtx
	defer span.End()
	telemetry.AddSpanEvent(span, attrs.EventRequestReceived)
	span.SetAttributes(attribute.String(attrs.AgentID, req.Msg.GetAgentId()))

	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}

	tenantID, err := s.resolveTenantID(ctx, req.Msg.GetTenantId())
	if err != nil {
		telemetry.RecordError(span, err)
		return nil, err
	}
	userID := contextkeys.GetUserID(ctx)
	span.SetAttributes(
		attribute.String(attrs.TenantID, tenantID),
		attribute.String(attrs.UserID, userID),
	)

	cmd := agentscmd.NewBindAgentChannelCommand(
		tenantID, req.Msg.GetAgentId(), req.Msg.GetChannelConfigId(),
		userID, "",
	)

	if err := sys.CommandBus.Dispatch(ctx, cmd); err != nil {
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	telemetry.AddSpanEvent(span, attrs.EventRequestComplete)

	return connect.NewResponse(&agentspb.BindAgentChannelResponse{
		Binding: &agentspb.AgentChannelBinding{
			Id:              cmd.ID,
			AgentId:         req.Msg.GetAgentId(),
			ChannelConfigId: req.Msg.GetChannelConfigId(),
			Enabled:         true,
		},
	}), nil
}

func (s *Server) UnbindAgentChannel(ctx context.Context, req *connect.Request[agentspb.UnbindAgentChannelRequest]) (*connect.Response[agentspb.UnbindAgentChannelResponse], error) {
	spanCtx, span := telemetry.StartGatewaySpan(ctx, "agents.unbind_agent_channel")
	ctx = spanCtx
	defer span.End()
	telemetry.AddSpanEvent(span, attrs.EventRequestReceived)
	span.SetAttributes(attribute.String(attrs.AgentID, req.Msg.GetAgentId()))

	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}

	tenantID, err := s.resolveTenantID(ctx, req.Msg.GetTenantId())
	if err != nil {
		telemetry.RecordError(span, err)
		return nil, err
	}
	userID := contextkeys.GetUserID(ctx)
	span.SetAttributes(
		attribute.String(attrs.TenantID, tenantID),
		attribute.String(attrs.UserID, userID),
	)

	cmd := agentscmd.NewUnbindAgentChannelCommand(
		tenantID, req.Msg.GetAgentId(), req.Msg.GetChannelConfigId(),
		userID, "",
	)

	if err := sys.CommandBus.Dispatch(ctx, cmd); err != nil {
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	telemetry.AddSpanEvent(span, attrs.EventRequestComplete)

	return connect.NewResponse(&agentspb.UnbindAgentChannelResponse{
		Success: true,
		Message: "channel unbound",
	}), nil
}

func (s *Server) ListAgentChannelBindings(ctx context.Context, req *connect.Request[agentspb.ListAgentChannelBindingsRequest]) (*connect.Response[agentspb.ListAgentChannelBindingsResponse], error) {
	spanCtx, span := telemetry.StartGatewaySpan(ctx, "agents.list_agent_channel_bindings")
	ctx = spanCtx
	defer span.End()
	telemetry.AddSpanEvent(span, attrs.EventRequestReceived)
	span.SetAttributes(attribute.String(attrs.AgentID, req.Msg.GetAgentId()))

	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}

	tenantID, err := s.resolveTenantID(ctx, req.Msg.GetTenantId())
	if err != nil {
		telemetry.RecordError(span, err)
		return nil, err
	}
	span.SetAttributes(attribute.String(attrs.TenantID, tenantID))

	q := agentsquery.NewListAgentChannelBindingsQuery(tenantID, req.Msg.GetAgentId())
	res, err := sys.QueryBus.Execute(ctx, q)
	if err != nil {
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	var data interface{} = res
	if resp, ok := res.(*query.Response); ok {
		data = resp.Data
	}

	bindings, ok := data.([]agentsquery.AgentChannelBindingReadModel)
	if !ok {
		err = errors.New("unexpected data type")
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	var protos []*agentspb.AgentChannelBinding
	for _, b := range bindings {
		protos = append(protos, &agentspb.AgentChannelBinding{
			Id:              b.ID,
			AgentId:         b.AgentID,
			ChannelConfigId: b.ChannelConfigID,
			Enabled:         b.Enabled,
		})
	}

	telemetry.AddSpanEvent(span, attrs.EventRequestComplete)

	return connect.NewResponse(&agentspb.ListAgentChannelBindingsResponse{
		Bindings: protos,
		Total:    int32(len(protos)),
	}), nil
}

// ─── Helpers ──────────────────────────────────────────────────────────────

func agentLinkReadModelToProto(rm *agentsquery.AgentLinkReadModel) *agentspb.AgentLink {
	link := &agentspb.AgentLink{
		Id:            rm.ID,
		TenantId:      rm.TenantID,
		SourceAgentId: rm.SourceAgentID,
		TargetType:    rm.TargetType,
		TargetId:      rm.TargetID,
		TargetName:    rm.TargetName,
		LinkType:      stringToProtoAgentLinkType(rm.LinkType),
		Protocol:      stringToProtoAgentLinkProtocol(rm.Protocol),
		Status:        stringToProtoAgentLinkStatus(rm.Status),
		CreatedAt:     utils.ParseTimestamp(rm.CreatedAt),
		UpdatedAt:     utils.ParseTimestamp(rm.UpdatedAt),
	}
	if len(rm.Config) > 0 {
		var configMap map[string]interface{}
		if err := json.Unmarshal(rm.Config, &configMap); err == nil {
			if s, err := structpb.NewStruct(configMap); err == nil {
				link.Config = s
			}
		}
	}
	return link
}

// ─── Startup Reconciliation ───────────────────────────────────────────────

// ReconcilePersistentAgents checks all persistent agents whose lifecycle_status
// indicates they should have a running sandbox (idle, running, sleeping) and
// re-provisions any whose sandbox is actually missing. This is called once at
// server startup to recover from restarts that lose in-memory sandbox state.
func (s *Server) ReconcilePersistentAgents(ctx context.Context) {
	if s.db == nil || s.trooperMgr == nil || s.sandboxMgr == nil {
		return
	}

	logger.Info("agents: reconciling persistent agent sandboxes after startup")

	type orphanedAgent struct {
		ID               string         `db:"id"`
		TenantID         string         `db:"tenant_id"`
		SandboxID        sql.NullString `db:"sandbox_id"`
		LifecycleStatus  string         `db:"lifecycle_status"`
		PrimarySessionID sql.NullString `db:"primary_session_id"`
	}

	var agents []orphanedAgent
	err := s.db.SelectContext(ctx, &agents, `
		SELECT id, tenant_id, sandbox_id, lifecycle_status, primary_session_id
		FROM agent_definitions
		WHERE lifecycle_mode = 'persistent'
		  AND lifecycle_status IN ('idle', 'running', 'sleeping', 'provisioning')
		  AND deleted_at IS NULL
	`)
	if err != nil {
		logger.WithError(err).Error("agents: failed to query persistent agents for reconciliation")
		return
	}

	if len(agents) == 0 {
		logger.Info("agents: no persistent agents to reconcile")
		return
	}

	logger.WithFields("count", len(agents)).Info("agents: checking persistent agents for sandbox health")

	for _, ag := range agents {
		agentID := ag.ID
		sandboxID := ag.SandboxID.String

		// Check if the sandbox is actually alive and running
		sandboxUsable := false
		if sandboxID != "" {
			if inst, err := s.sandboxMgr.BackendStatus(ctx, sandboxID); err == nil && inst != nil {
				// Only consider it usable if the container is actually running
				if inst.Status == "running" {
					sandboxUsable = true
				} else {
					logger.WithFields(
						"agent_id", agentID,
						"sandbox_id", sandboxID,
						"sandbox_status", string(inst.Status),
					).Warn("agents: persistent agent sandbox exists but not running")
				}
			}
		}

		if sandboxUsable {
			logger.WithFields("agent_id", agentID, "sandbox_id", sandboxID).
				Info("agents: persistent agent sandbox is healthy, skipping")
			continue
		}

		// Sandbox is gone or not running — re-provision in background
		logger.WithFields(
			"agent_id", agentID,
			"old_sandbox_id", sandboxID,
			"lifecycle_status", ag.LifecycleStatus,
		).Warn("agents: persistent agent sandbox unavailable, auto-reprovisioning")

		// Use background context — the parent ctx may be cancelled after startup
		go s.reprovisionOrphanedAgent(context.Background(), agentID, ag.TenantID)
	}
}

// reprovisionOrphanedAgent re-provisions a persistent agent whose sandbox
// was lost (e.g. after server restart). It loads the full agent read model,
// builds a provision config, and creates a new sandbox.
func (s *Server) reprovisionOrphanedAgent(ctx context.Context, agentID, tenantID string) {
	// Use a generous timeout — K8s pod cleanup + image pull can take minutes.
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	// resetStatus is a helper that always uses a fresh context so the DB
	// update succeeds even if the provisioning context has timed out.
	resetStatus := func(status string) {
		if _, err := s.db.ExecContext(context.Background(),
			`UPDATE agent_definitions SET lifecycle_status = $2, updated_at = NOW() WHERE id = $1`,
			agentID, status); err != nil {
			logger.WithFields("agent_id", agentID, "target_status", status, "error", err.Error()).
				Error("agents: failed to reset lifecycle_status after reprovision failure")
		}
	}

	// Safety net: if this goroutine panics, ensure the agent doesn't stay
	// stuck in 'provisioning' forever.
	defer func() {
		if r := recover(); r != nil {
			logger.WithFields("agent_id", agentID, "panic", fmt.Sprintf("%v", r)).
				Error("agents: reprovisionOrphanedAgent panicked, resetting to created")
			resetStatus("created")
		}
	}()

	// Set lifecycle_status to 'provisioning'
	if _, err := s.db.ExecContext(ctx, `
		UPDATE agent_definitions SET lifecycle_status = 'provisioning', updated_at = NOW()
		WHERE id = $1
	`, agentID); err != nil {
		logger.WithFields("agent_id", agentID, "error", err.Error()).
			Error("agents: failed to set provisioning status during auto-reprovision")
		return
	}

	rm := s.reloadAgentReadModel(ctx, agentID, tenantID)
	if rm == nil {
		logger.WithFields("agent_id", agentID).
			Error("agents: failed to load agent for auto-reprovision")
		resetStatus("created")
		return
	}

	// Destroy the old sandbox (stopped/orphaned) before creating a new one.
	// This prevents the K8s backend from hanging on waitForPodDeletion.
	if rm.SandboxID.Valid && rm.SandboxID.String != "" {
		logger.WithFields("agent_id", agentID, "old_sandbox_id", rm.SandboxID.String).
			Info("agents: destroying old sandbox before reprovision")
		if err := s.sandboxMgr.BackendDestroy(ctx, rm.SandboxID.String); err != nil {
			logger.WithFields("agent_id", agentID, "old_sandbox_id", rm.SandboxID.String, "error", err.Error()).
				Warn("agents: failed to destroy old sandbox, proceeding with reprovision anyway")
		}
		// Brief wait for the backend to fully release the resource
		time.Sleep(2 * time.Second)
	}

	cfg := buildProvisionConfigFromReadModel(rm, tenantID)

	// Retry provisioning up to 3 times — the K8s creation semaphore or
	// lingering pod cleanup can cause transient failures.
	var newSandboxID string
	var provisionErr error
	for attempt := 1; attempt <= 3; attempt++ {
		newSandboxID, provisionErr = s.trooperMgr.Provision(ctx, cfg)
		if provisionErr == nil {
			break
		}
		logger.WithFields("agent_id", agentID, "attempt", attempt, "error", provisionErr.Error()).
			Warn("agents: auto-reprovision attempt failed")
		if attempt < 3 {
			select {
			case <-time.After(time.Duration(attempt*5) * time.Second):
			case <-ctx.Done():
				provisionErr = ctx.Err()
			}
		}
	}
	if provisionErr != nil {
		logger.WithFields("agent_id", agentID, "error", provisionErr.Error()).
			Error("agents: auto-reprovision failed after retries")
		resetStatus("created")
		return
	}

	// Ensure primary session exists — create one if it was lost
	primarySessionID := rm.PrimarySessionID.String
	if primarySessionID == "" {
		sys, err := cqrs.GetSystemFromContext(ctx)
		if err != nil && s.ctx != nil {
			sys, err = cqrs.GetSystemFromContext(s.ctx)
		}
		if err == nil {
			primaryCmd := agentscmd.NewCreateSessionCommand(tenantID, agentID, map[string]interface{}{
				"source": "system",
				"type":   "primary",
			}, "system", "")
			if dispatchErr := sys.CommandBus.Dispatch(ctx, primaryCmd); dispatchErr == nil {
				primarySessionID = primaryCmd.AggregateID()
				// Wait for projection
				waitCtx, waitCancel := context.WithTimeout(ctx, 5*time.Second)
				defer waitCancel()
				for {
					var exists bool
					_ = s.db.GetContext(waitCtx, &exists, `SELECT EXISTS(SELECT 1 FROM agent_sessions WHERE id = $1)`, primarySessionID)
					if exists || waitCtx.Err() != nil {
						break
					}
					time.Sleep(100 * time.Millisecond)
				}
			} else {
				logger.WithFields("agent_id", agentID, "error", dispatchErr.Error()).
					Warn("agents: failed to create primary session during auto-reprovision")
			}
		}
	}

	// Update agent with new sandbox_id and idle status.
	// Use context.Background() — the provisioning context may have expired
	// but we still need to persist the successful result.
	bgCtx := context.Background()
	if primarySessionID != "" {
		s.db.ExecContext(bgCtx, `
			UPDATE agent_definitions
			SET sandbox_id = $2, primary_session_id = $3, lifecycle_status = 'idle', updated_at = NOW()
			WHERE id = $1
		`, agentID, newSandboxID, primarySessionID)
	} else {
		s.db.ExecContext(bgCtx, `
			UPDATE agent_definitions
			SET sandbox_id = $2, lifecycle_status = 'idle', updated_at = NOW()
			WHERE id = $1
		`, agentID, newSandboxID)
	}

	logger.WithFields(
		"agent_id", agentID,
		"new_sandbox_id", newSandboxID,
	).Info("agents: auto-reprovisioned persistent agent sandbox")
}

// ─── Shared Provision Helpers ─────────────────────────────────────────────

// buildProvisionConfigFromReadModel builds a trooper.ProvisionConfig from the
// agent read model, applying sensible defaults for unset fields.
func buildProvisionConfigFromReadModel(rm *agentsquery.AgentDefinitionReadModel, tenantID string) trooper.ProvisionConfig {
	image := "everstacklabs/sandbox:base"
	if rm.SandboxImage.Valid && rm.SandboxImage.String != "" {
		image = rm.SandboxImage.String
	}
	cpuLimit := 1.0
	if rm.SandboxCPULimit.Valid && rm.SandboxCPULimit.Float64 > 0 {
		cpuLimit = rm.SandboxCPULimit.Float64
	}
	var memoryMB int64 = 512
	if rm.SandboxMemoryMB.Valid && rm.SandboxMemoryMB.Int32 > 0 {
		memoryMB = int64(rm.SandboxMemoryMB.Int32)
	}
	var diskMB int64 = 2048
	if rm.SandboxDiskMB.Valid && rm.SandboxDiskMB.Int32 > 0 {
		diskMB = int64(rm.SandboxDiskMB.Int32)
	}
	networkMode := "allow"
	if rm.SandboxNetworkMode.Valid && rm.SandboxNetworkMode.String != "" {
		networkMode = rm.SandboxNetworkMode.String
	}
	sshEnabled := false
	if rm.SandboxSSHEnabled.Valid {
		sshEnabled = rm.SandboxSSHEnabled.Bool
	}
	gitURL := ""
	if rm.SandboxGitRepoURL.Valid {
		gitURL = rm.SandboxGitRepoURL.String
	}
	gitBranch := ""
	if rm.SandboxGitBranch.Valid {
		gitBranch = rm.SandboxGitBranch.String
	}
	sqlitePath := "/trooper/data/trooper.db"
	if rm.DBSqlitePath.Valid && rm.DBSqlitePath.String != "" {
		sqlitePath = rm.DBSqlitePath.String
	}
	lancedbPath := "/trooper/data/lancedb"
	if rm.DBLanceDBPath.Valid && rm.DBLanceDBPath.String != "" {
		lancedbPath = rm.DBLanceDBPath.String
	}
	redbPath := "/trooper/data/trooper.redb"
	if rm.DBRedbPath.Valid && rm.DBRedbPath.String != "" {
		redbPath = rm.DBRedbPath.String
	}

	var envVars map[string]string
	if len(rm.SandboxEnvVars) > 0 {
		if err := json.Unmarshal(rm.SandboxEnvVars, &envVars); err != nil {
			logger.WithFields("agent_id", rm.ID, "error", err.Error()).
				Warn("failed to parse sandbox env vars")
		}
	}

	// Parse browser config from agent config JSON
	var browserSidecar *sandbox.BrowserSidecarConfig
	if len(rm.Config) > 0 {
		var agentConfig map[string]interface{}
		if err := json.Unmarshal(rm.Config, &agentConfig); err == nil {
			browserCfg := sandbox.ParseBrowserConfig(agentConfig)
			browserSidecar = browserCfg.ToSidecarConfig()
		}
	}

	return trooper.ProvisionConfig{
		TrooperID:      rm.ID,
		TenantID:       tenantID,
		Name:           rm.Name,
		Image:          image,
		CPULimit:       cpuLimit,
		MemoryMB:       memoryMB,
		DiskMB:         diskMB,
		NetworkMode:    networkMode,
		EnvVars:        envVars,
		SSHEnabled:     sshEnabled,
		GitRepoURL:     gitURL,
		GitBranch:      gitBranch,
		BrowserSidecar: browserSidecar,
		Identity: trooper.IdentityFiles{
			SoulMD:     rm.SoulMD,
			IdentityMD: rm.IdentityMD,
			UserMD:     rm.UserMD,
			RoleMD:     rm.RoleMD,
		},
		Databases: trooper.DatabaseConfig{
			SqlitePath:  sqlitePath,
			LanceDBPath: lancedbPath,
			RedbPath:    redbPath,
		},
	}
}

// maybeReprovisionAgent checks whether the UpdateAgentCommand changed any
// sandbox-infrastructure fields on a provisioned persistent agent, and if so,
// terminates the old sandbox and provisions a new one. If only identity files
// changed, it syncs them to the running sandbox without full reprovision.
func (s *Server) maybeReprovisionAgent(ctx context.Context, rm *agentsquery.AgentDefinitionReadModel, cmd *agentscmd.UpdateAgentCommand) {
	infraChanged := s.detectInfraChanges(rm, cmd)
	identityChanged := s.detectIdentityChanges(rm, cmd)

	logger.WithFields(
		"agent_id", rm.ID,
		"infra_changed", infraChanged,
		"identity_changed", identityChanged,
	).Info("agents: maybeReprovisionAgent check")

	if !infraChanged && !identityChanged {
		return
	}

	if infraChanged {
		// Refuse reprovision if a session is actively running
		if rm.PrimarySessionID.Valid && rm.PrimarySessionID.String != "" {
			runner := s.sessionMgr.GetRunner(rm.PrimarySessionID.String)
			if runner != nil && runner.IsRunning() {
				logger.WithFields("agent_id", rm.ID).
					Warn("skipping reprovision: session is actively running; retry after session completes")
				return
			}
		}

		// Set lifecycle_status to 'provisioning'
		if s.db != nil {
			_, err := s.db.ExecContext(ctx, `
				UPDATE agent_definitions SET lifecycle_status = 'provisioning', updated_at = NOW()
				WHERE id = $1
			`, rm.ID)
			if err != nil {
				logger.WithFields("agent_id", rm.ID, "error", err.Error()).
					Warn("failed to set lifecycle_status to provisioning for reprovision")
			}
		}

		// Terminate old sandbox
		oldSandboxID := rm.SandboxID.String
		if err := s.sandboxMgr.TerminateSandbox(ctx, oldSandboxID); err != nil {
			logger.WithFields("agent_id", rm.ID, "sandbox_id", oldSandboxID, "error", err.Error()).
				Error("failed to terminate old sandbox during reprovision")
			// Revert lifecycle_status to idle since reprovision failed
			if s.db != nil {
				s.db.ExecContext(context.Background(), `UPDATE agent_definitions SET lifecycle_status = 'idle', updated_at = NOW() WHERE id = $1`, rm.ID)
			}
			return
		}

		// Re-read agent to get updated field values (the command has already been dispatched)
		newRM := s.reloadAgentReadModel(ctx, rm.ID, rm.TenantID)
		if newRM == nil {
			logger.WithFields("agent_id", rm.ID).
				Error("failed to reload agent after update for reprovision")
			if s.db != nil {
				s.db.ExecContext(context.Background(), `UPDATE agent_definitions SET lifecycle_status = 'idle', updated_at = NOW() WHERE id = $1`, rm.ID)
			}
			return
		}

		// Provision new sandbox using the updated read model
		cfg := buildProvisionConfigFromReadModel(newRM, rm.TenantID)
		newSandboxID, err := s.trooperMgr.Provision(ctx, cfg)
		if err != nil {
			logger.WithFields("agent_id", rm.ID, "error", err.Error()).
				Error("failed to provision new sandbox during reprovision")
			if s.db != nil {
				s.db.ExecContext(context.Background(), `UPDATE agent_definitions SET lifecycle_status = 'idle', sandbox_id = NULL, updated_at = NOW() WHERE id = $1`, rm.ID)
			}
			return
		}

		// Update sandbox_id and lifecycle_status
		if s.db != nil {
			_, err := s.db.ExecContext(context.Background(), `
				UPDATE agent_definitions SET sandbox_id = $2, lifecycle_status = 'idle', updated_at = NOW()
				WHERE id = $1
			`, rm.ID, newSandboxID)
			if err != nil {
				logger.WithFields("agent_id", rm.ID, "error", err.Error()).
					Warn("failed to update sandbox_id after reprovision")
			}
		}

		logger.WithFields("agent_id", rm.ID, "old_sandbox_id", oldSandboxID, "new_sandbox_id", newSandboxID).
			Info("reprovisioned persistent agent sandbox after config update")
		return
	}

	// Identity-only change — sync files to running sandbox
	if identityChanged {
		identity := trooper.IdentityFiles{
			SoulMD:     rm.SoulMD,
			IdentityMD: rm.IdentityMD,
			UserMD:     rm.UserMD,
			RoleMD:     rm.RoleMD,
		}
		// Apply new values from the command
		if cmd.SoulMD != nil {
			identity.SoulMD = *cmd.SoulMD
		}
		if cmd.IdentityMD != nil {
			identity.IdentityMD = *cmd.IdentityMD
		}
		if cmd.UserMD != nil {
			identity.UserMD = *cmd.UserMD
		}
		if cmd.RoleMD != nil {
			identity.RoleMD = *cmd.RoleMD
		}
		if err := s.trooperMgr.SyncIdentityFiles(ctx, "trp-"+rm.ID, identity); err != nil {
			logger.WithFields("agent_id", rm.ID, "error", err.Error()).
				Warn("failed to sync identity files after update")
		} else {
			logger.WithFields("agent_id", rm.ID).
				Info("synced identity files to running sandbox after update")
		}
	}
}

// detectInfraChanges returns true if the update command changes any sandbox
// infrastructure field that requires a full reprovision.
func (s *Server) detectInfraChanges(rm *agentsquery.AgentDefinitionReadModel, cmd *agentscmd.UpdateAgentCommand) bool {
	if cmd.SandboxImage != nil && *cmd.SandboxImage != rm.SandboxImage.String {
		return true
	}
	if cmd.SandboxCPULimit != nil && *cmd.SandboxCPULimit != rm.SandboxCPULimit.Float64 {
		return true
	}
	if cmd.SandboxMemoryMB != nil && *cmd.SandboxMemoryMB != int64(rm.SandboxMemoryMB.Int32) {
		return true
	}
	if cmd.SandboxDiskMB != nil && *cmd.SandboxDiskMB != int64(rm.SandboxDiskMB.Int32) {
		return true
	}
	if cmd.SandboxNetworkMode != nil && *cmd.SandboxNetworkMode != rm.SandboxNetworkMode.String {
		return true
	}
	if cmd.SandboxSSHEnabled != nil && *cmd.SandboxSSHEnabled != rm.SandboxSSHEnabled.Bool {
		return true
	}
	if cmd.SandboxGitRepoURL != nil && *cmd.SandboxGitRepoURL != rm.SandboxGitRepoURL.String {
		return true
	}
	if cmd.SandboxGitBranch != nil && *cmd.SandboxGitBranch != rm.SandboxGitBranch.String {
		return true
	}
	if cmd.SandboxTimeoutSeconds != nil && *cmd.SandboxTimeoutSeconds != rm.SandboxTimeoutSeconds.Int32 {
		return true
	}
	if len(cmd.SandboxAllowedHosts) > 0 && !reflect.DeepEqual(cmd.SandboxAllowedHosts, []string(rm.SandboxAllowedHosts)) {
		return true
	}
	if len(cmd.SandboxEnvVars) > 0 {
		var existingEnvVars map[string]string
		if len(rm.SandboxEnvVars) > 0 {
			json.Unmarshal(rm.SandboxEnvVars, &existingEnvVars)
		}
		if !reflect.DeepEqual(cmd.SandboxEnvVars, existingEnvVars) {
			return true
		}
	}
	return false
}

// detectIdentityChanges returns true if the update command changes any
// identity field (soul_md, identity_md, user_md, role_md).
func (s *Server) detectIdentityChanges(rm *agentsquery.AgentDefinitionReadModel, cmd *agentscmd.UpdateAgentCommand) bool {
	if cmd.SoulMD != nil && *cmd.SoulMD != rm.SoulMD {
		return true
	}
	if cmd.IdentityMD != nil && *cmd.IdentityMD != rm.IdentityMD {
		return true
	}
	if cmd.UserMD != nil && *cmd.UserMD != rm.UserMD {
		return true
	}
	if cmd.RoleMD != nil && *cmd.RoleMD != rm.RoleMD {
		return true
	}
	return false
}

// reloadAgentReadModel re-reads an agent from the DB via the query bus.
func (s *Server) reloadAgentReadModel(ctx context.Context, agentID, tenantID string) *agentsquery.AgentDefinitionReadModel {
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil
	}
	q := agentsquery.NewGetAgentByIDQuery(agentID, tenantID)
	res, err := sys.QueryBus.Execute(ctx, q)
	if err != nil || res == nil {
		return nil
	}
	var data interface{} = res
	if resp, ok := res.(*query.Response); ok {
		data = resp.Data
	}
	rm, ok := data.(*agentsquery.AgentDefinitionReadModel)
	if !ok {
		return nil
	}
	return rm
}
