package v1

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/agents/revision"
	agentrt "github.com/everstacklabs/everstack/internal/agents/runtime"
	agenttools "github.com/everstacklabs/everstack/internal/agents/runtime/tools"
	"github.com/everstacklabs/everstack/internal/cqrs"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/query"
	agentsquery "github.com/everstacklabs/everstack/internal/query/handlers/agents"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/trooper"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type linkedAgentBus struct {
	agent *agentsquery.AgentDefinitionReadModel
}

func (b linkedAgentBus) RegisterHandler(query.QueryHandler) {}
func (b linkedAgentBus) Execute(_ context.Context, q query.Query) (interface{}, error) {
	if _, ok := q.(*agentsquery.GetSessionByIDQuery); ok {
		return &query.Response{Data: &agentsquery.SessionWithTurns{Session: agentsquery.AgentSessionReadModel{
			ID: "turn", TenantID: b.agent.TenantID, AgentID: sql.NullString{String: b.agent.ID, Valid: true},
		}}}, nil
	}
	return &query.Response{Data: b.agent}, nil
}

func TestProductionAgentLinkAndTurn(t *testing.T) {
	s, tenant, targets := productionRPCFixture(t)
	s.db = s.sandboxApps.Projects.DB
	waker := trooper.NewManager(s.sandboxMgr, s.db)
	for _, target := range targets {
		require.ErrorIs(t, waker.WakeForAgent(t.Context(), target.trooper, tenant), sandbox.ErrAgentProduction)
		require.ErrorIs(t, waker.WakeForAgent(t.Context(), target.trooper, uuid.NewString()), sandbox.ErrSessionOwnedElsewhere)
	}
	s.SetRevisionStore(revision.NewPostgresStore(s.db))
	registry := gw.NewRegistry()
	s.engine = agentrt.NewEngine(registry, gw.NewRouter(registry, nil), nil)
	s.sessionMgr = &agentrt.SessionManager{}
	server := machineTransports(t, s)
	commands := &recordingCommandBus{}
	agent := &agentsquery.AgentDefinitionReadModel{ID: uuid.NewString(), TenantID: tenant, Model: "test"}
	for _, actor := range machineCallers {
		ctx := cqrs.WithSystem(actor.context(t.Context(), tenant), &cqrs.System{CommandBus: commands, QueryBus: linkedAgentBus{agent}})
		call := func(handler http.Handler, method, path, body string) {
			t.Helper()
			w := httptest.NewRecorder()
			r := httptest.NewRequestWithContext(ctx, method, path, strings.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Connect-Protocol-Version", "1")
			handler.ServeHTTP(w, r)
			require.Equal(t, 403, w.Code, "%s %s %s %s", actor.name, method, path, w.Body.String())
			require.Contains(t, w.Body.String(), sandbox.ErrAgentProduction.Error())
		}
		for _, id := range []string{"main", "peer"} {
			agent.Config = []byte(`{"sandbox":{"linked_session_id":"sid-` + id + `"}}`)
			for _, body := range []string{`{"name":"run","model":"test","config":` + string(agent.Config) + "}", `{"sandbox_config":{"linked_session_id":"sid-` + id + `"}}`} {
				call(server.gateway, "POST", "/v1/agents", body)
				call(server.gateway, "PATCH", "/v1/agents/"+agent.ID, body)
			}
			// The gRPC adapter does not implement CreateAgentRevision. The
			// registered Connect service is the live creation path.
			call(server.connect, "POST", "/"+s.AppName()+"/CreateAgentRevision", `{"agent_id":"`+agent.ID+`","files":[{"path":"app.py","content":"MQ=="}]}`)
			_, err := s.sandboxMgr.GetLinked(ctx, "sid-"+id, "turn", tenant)
			require.ErrorIs(t, err, sandbox.ErrAgentProduction)
			err = s.runTurnStreamInternal(ctx, connect.NewRequest(&pb.RunTurnStreamRequest{SessionId: "turn", UserInput: "test"}), nil)
			require.ErrorIs(t, err, sandbox.ErrAgentProduction)
			require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
			_, err = s.buildChannelSessionLoop(ctx, "turn", tenant, "test", agent, nil, false)
			require.ErrorIs(t, err, sandbox.ErrAgentProduction)
			_, exists := s.sandboxMgr.GetInstance("turn")
			require.False(t, exists)
		}
	}
	require.Zero(t, commands.dispatched)
	mgr := &sandbox.SandboxManager{}
	mgr.SetProductionPolicy(s.sandboxApps.Projects)
	mgr.SetDBForTest(s.db)
	_, err := mgr.GetLinked(t.Context(), "sid-peer", "cold", tenant)
	require.ErrorIs(t, err, sandbox.ErrAgentProduction)
	agent.Config = nil
	agent.SandboxID = sql.NullString{String: "peer", Valid: true}
	agent.LifecycleMode = "persistent"
	agent.LifecycleStatus = "sleeping"
	ctx := cqrs.WithSystem(machineCallers[0].context(t.Context(), tenant), &cqrs.System{CommandBus: commands, QueryBus: linkedAgentBus{agent}})
	err = s.runTurnStreamInternal(ctx, connect.NewRequest(&pb.RunTurnStreamRequest{SessionId: "turn"}), nil)
	require.ErrorIs(t, err, sandbox.ErrAgentProduction)
	// A missing backend during an authorized edit must not cause the
	// production workspace to be marked terminated or replaced.
	s.SetTrooperManager(waker)
	name := "updated"
	_, err = s.UpdateAgent(ctx, connect.NewRequest(&pb.UpdateAgentRequest{Id: agent.ID, Name: &name}))
	require.NoError(t, err)
	var state string
	require.NoError(t, s.db.Get(&state, `SELECT lifecycle_state FROM sandbox_instances WHERE id='peer'`))
	require.Equal(t, "running", state)
	_, err = s.db.Exec(`ALTER TABLE hosting_placements RENAME TO unavailable_placements`)
	require.NoError(t, err)
	_, err = mgr.GetLinked(ctx, "sid-peer", "cold", tenant)
	require.ErrorIs(t, err, sandbox.ErrProductionUnavailable)
}

func TestProductionPlacementDuringAgentSession(t *testing.T) {
	s, tenant, _ := productionRPCFixture(t)
	store := s.sandboxApps.Projects
	backend := &commandCaptureBackend{}
	mgr := sandbox.NewManager(backend, sandbox.GlobalSandboxConfig{})
	t.Cleanup(func() { mgr.SeedSessionsForTest(nil); _ = mgr.DestroyAll(context.Background()) })
	mgr.SetProductionPolicy(store)
	inst, ok := s.sandboxMgr.GetInstance("sid-peer")
	require.True(t, ok)
	mgr.SeedLiveInstancesForTest(map[string]*sandbox.Instance{"peer": inst})
	ctx := machineCallers[0].context(t.Context(), tenant)
	page, err := store.List(ctx, tenant, "")
	require.NoError(t, err)
	require.Len(t, page.Projects, 1)
	project := page.Projects[0]
	var component string
	require.NoError(t, store.DB.Get(&component, `SELECT id FROM hosting_components WHERE tenant_id=$1 AND project_id=$2`, tenant, project.ID))
	project, err = store.Remove(ctx, tenant, project.ID, project.ProductionID, component, project.Revision)
	require.NoError(t, err)
	_, err = mgr.GetLinked(ctx, "sid-peer", "turn", tenant)
	require.NoError(t, err)
	session := &agenttools.SandboxSessionContext{Manager: mgr, TenantID: tenant, SessionID: "turn", LinkedSessionID: "sid-peer"}
	handlers := agenttools.NewSandboxHandlers(session)
	_, err = session.ExecWithRecovery(ctx, sandbox.ExecRequest{Command: []string{"before"}})
	require.NoError(t, err)
	require.Equal(t, []string{"before"}, backend.request.Command)
	_, err = store.Place(ctx, tenant, project.ID, project.ProductionID, projects.Placement{Revision: project.Revision, Name: "Web", Slug: "web", SandboxID: "main"})
	require.NoError(t, err)
	for _, h := range handlers {
		_, err = h.Execute(ctx, map[string]any{"command": "after"})
		require.ErrorIs(t, err, sandbox.ErrAgentProduction, h.Name())
	}
	_, err = session.ExecWithRecovery(ctx, sandbox.ExecRequest{Command: []string{"after"}})
	require.ErrorIs(t, err, sandbox.ErrAgentProduction)
	require.ErrorIs(t, session.WriteFileWithRecovery(ctx, "/workspace/file", nil), sandbox.ErrAgentProduction)
	_, err = mgr.GetOrCreateTrooper(ctx, "child", "turn", tenant, sandbox.SandboxConfig{})
	require.ErrorIs(t, err, sandbox.ErrAgentProduction)
	_, err = mgr.GetOrCreate(sandbox.WithAgentSandbox(ctx), "turn", tenant, sandbox.SandboxConfig{})
	require.ErrorIs(t, err, sandbox.ErrAgentProduction)
	agentCtx := sandbox.WithAgentSandbox(ctx)
	_, err = mgr.SearchFiles(agentCtx, "turn", "/workspace", "", 1)
	require.ErrorIs(t, err, sandbox.ErrAgentProduction)
	_, err = mgr.ListExposedPorts(agentCtx, "turn")
	require.ErrorIs(t, err, sandbox.ErrAgentProduction)
	_, err = mgr.DetectListeningPorts(agentCtx, "turn")
	require.ErrorIs(t, err, sandbox.ErrAgentProduction)
	require.ErrorIs(t, mgr.Destroy(agentCtx, "turn"), sandbox.ErrAgentProduction)
	require.Equal(t, []string{"before"}, backend.request.Command)
	require.Zero(t, backend.destroys)
	actual, ok := mgr.GetInstance("turn")
	require.True(t, ok)
	require.Same(t, inst, actual)
	mgr.SetProductionPolicy(nil)
	_, err = session.ExecWithRecovery(ctx, sandbox.ExecRequest{Command: []string{"off"}})
	require.NoError(t, err)
	require.Equal(t, []string{"off"}, backend.request.Command)
}
