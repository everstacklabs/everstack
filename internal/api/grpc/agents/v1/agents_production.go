package v1

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	agentsquery "github.com/everstacklabs/everstack/internal/query/handlers/agents"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"google.golang.org/protobuf/types/known/structpb"
)

// A link is checked when saved for immediate feedback. It grants no future
// access. Every turn and tool resolves the machine again.
func (s *Server) validateAgentLink(ctx context.Context, tenant string, config *structpb.Struct, typed string) error {
	linked := config.GetFields()["sandbox"].GetStructValue().GetFields()["linked_session_id"].GetStringValue()
	for _, session := range []string{linked, typed} {
		if session == "" {
			continue
		}
		err := s.checkAgentTarget(ctx, tenant, sandbox.AgentTarget{LinkedSessionID: session})
		// A proposed link to an absent or foreign session must look identical.
		// GetLinked enforces ownership when the agent actually uses the link.
		if err != nil && !errors.Is(err, sandbox.ErrSessionOwnedElsewhere) {
			return err
		}
	}
	return nil
}

func (s *Server) checkAgentWorkspace(ctx context.Context, tenant, session string, agent *agentsquery.AgentDefinitionReadModel) error {
	if agent == nil || s.productionProjects().For(tenant) == nil {
		return nil
	}
	return s.checkAgentTarget(ctx, tenant, sandbox.AgentTarget{
		AgentID: agent.ID, SandboxID: agent.SandboxID.String, SessionID: session, LinkedSessionID: linkedSessionIDFromAgentConfig(agent.Config),
	})
}

func (s *Server) checkAgentTarget(ctx context.Context, tenant string, target sandbox.AgentTarget) error {
	if s.productionProjects().For(tenant) == nil {
		return nil
	}
	if !s.sandboxMgr.ProductionEnabled(tenant) {
		return productionError(sandbox.ErrProductionUnavailable)
	}
	err := s.sandboxMgr.CheckAgentTarget(ctx, tenant, target)
	switch {
	case errors.Is(err, sandbox.ErrAgentProduction):
		return connect.NewError(connect.CodePermissionDenied, sandbox.ErrAgentProduction)
	case errors.Is(err, sandbox.ErrSessionOwnedElsewhere):
		return connect.NewError(connect.CodeNotFound, sandbox.ErrSessionOwnedElsewhere)
	default:
		return productionError(err)
	}
}
