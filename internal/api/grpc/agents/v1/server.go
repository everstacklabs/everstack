package v1

import (
	"context"
	"net/http"

	"connectrpc.com/connect"
	agentrt "github.com/everstacklabs/everstack/internal/agents/runtime"
	"github.com/everstacklabs/everstack/internal/cqrs"
	"github.com/everstacklabs/everstack/internal/functions/toolloop"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1/agentsconnect"
	gwruntime "github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/jmoiron/sqlx"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/reflect/protoreflect"
)

var _ agentspb.AgentsServiceServer = (*GrpcServer)(nil)

// Ensure Server implements ConnectServer contract from internal/api/grpc/server
var _ interface {
	RegisterConnectServer(...connect.Interceptor) (string, http.Handler)
	FileDescriptor() protoreflect.FileDescriptor
} = (*Server)(nil)

// Server implements the AgentsService Connect/gRPC service.
type Server struct {
	ctx        context.Context         // Context containing CQRS system
	engine     *agentrt.Engine         // Agent runtime engine
	sessionMgr *agentrt.SessionManager // Process-level session registry
	db         *sqlx.DB                // Database for direct queries (approvals, etc.)
}

// GrpcServer wraps Server for classic gRPC compatibility.
type GrpcServer struct {
	agentspb.UnimplementedAgentsServiceServer
	base *Server
}

func CreateServer() *Server {
	return &Server{}
}

func CreateServerWithContext(ctx context.Context) *Server {
	return &Server{ctx: ctx}
}

// CreateServerWithDeps creates a server with gateway dependencies for the runtime engine.
// db may be nil for environments without Postgres; it is used for HITL approval operations.
func CreateServerWithDeps(ctx context.Context, registry *gw.Registry, router *gw.Router, tl *toolloop.LoopManager, sys *cqrs.System, db *sqlx.DB) *Server {
	engine := agentrt.NewEngine(registry, router, tl)
	sessionMgr := agentrt.NewSessionManager(engine, tl, sys, db)
	return &Server{ctx: ctx, engine: engine, sessionMgr: sessionMgr, db: db}
}

// GetSessionManager returns the session manager for shutdown hooks.
func (s *Server) GetSessionManager() *agentrt.SessionManager {
	return s.sessionMgr
}

func CreateClassicServer() agentspb.AgentsServiceServer {
	return &GrpcServer{base: CreateServer()}
}

func CreateClassicServerWithContext(ctx context.Context) agentspb.AgentsServiceServer {
	return &GrpcServer{base: CreateServerWithContext(ctx)}
}

func (s *Server) FileDescriptor() protoreflect.FileDescriptor {
	return agentspb.File_everstack_agents_v1_agents_service_proto
}

func (s *Server) AppName() string {
	return agentsconnect.AgentsServiceName
}

func (s *Server) MethodPrefix() string {
	return agentsconnect.AgentsServiceName
}

// RegisterGateway wires REST endpoints under /v1 via grpc-gateway
func (s *Server) RegisterGateway(ctx context.Context, mux *gwruntime.ServeMux, endpoint string, opts []grpc.DialOption) error {
	return agentspb.RegisterAgentsServiceHandlerFromEndpoint(ctx, mux, endpoint, opts)
}

// GrpcServer wrapper methods for classic gRPC

func (g *GrpcServer) CreateAgent(ctx context.Context, req *agentspb.CreateAgentRequest) (*agentspb.CreateAgentResponse, error) {
	cReq := &connect.Request[agentspb.CreateAgentRequest]{Msg: req}
	resp, err := g.base.CreateAgent(ctx, cReq)
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (g *GrpcServer) GetAgent(ctx context.Context, req *agentspb.GetAgentRequest) (*agentspb.GetAgentResponse, error) {
	cReq := &connect.Request[agentspb.GetAgentRequest]{Msg: req}
	resp, err := g.base.GetAgent(ctx, cReq)
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (g *GrpcServer) ListAgents(ctx context.Context, req *agentspb.ListAgentsRequest) (*agentspb.ListAgentsResponse, error) {
	cReq := &connect.Request[agentspb.ListAgentsRequest]{Msg: req}
	resp, err := g.base.ListAgents(ctx, cReq)
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (g *GrpcServer) UpdateAgent(ctx context.Context, req *agentspb.UpdateAgentRequest) (*agentspb.UpdateAgentResponse, error) {
	cReq := &connect.Request[agentspb.UpdateAgentRequest]{Msg: req}
	resp, err := g.base.UpdateAgent(ctx, cReq)
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (g *GrpcServer) DeleteAgent(ctx context.Context, req *agentspb.DeleteAgentRequest) (*agentspb.DeleteAgentResponse, error) {
	cReq := &connect.Request[agentspb.DeleteAgentRequest]{Msg: req}
	resp, err := g.base.DeleteAgent(ctx, cReq)
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (g *GrpcServer) CreateSession(ctx context.Context, req *agentspb.CreateSessionRequest) (*agentspb.CreateSessionResponse, error) {
	cReq := &connect.Request[agentspb.CreateSessionRequest]{Msg: req}
	resp, err := g.base.CreateSession(ctx, cReq)
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (g *GrpcServer) GetSession(ctx context.Context, req *agentspb.GetSessionRequest) (*agentspb.GetSessionResponse, error) {
	cReq := &connect.Request[agentspb.GetSessionRequest]{Msg: req}
	resp, err := g.base.GetSession(ctx, cReq)
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (g *GrpcServer) ListSessions(ctx context.Context, req *agentspb.ListSessionsRequest) (*agentspb.ListSessionsResponse, error) {
	cReq := &connect.Request[agentspb.ListSessionsRequest]{Msg: req}
	resp, err := g.base.ListSessions(ctx, cReq)
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (g *GrpcServer) RunTurn(ctx context.Context, req *agentspb.RunTurnRequest) (*agentspb.RunTurnResponse, error) {
	cReq := &connect.Request[agentspb.RunTurnRequest]{Msg: req}
	resp, err := g.base.RunTurn(ctx, cReq)
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (g *GrpcServer) CancelSession(ctx context.Context, req *agentspb.CancelSessionRequest) (*agentspb.CancelSessionResponse, error) {
	cReq := &connect.Request[agentspb.CancelSessionRequest]{Msg: req}
	resp, err := g.base.CancelSession(ctx, cReq)
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

// RunTurnStream wraps the Connect streaming handler for classic gRPC.
func (g *GrpcServer) RunTurnStream(req *agentspb.RunTurnStreamRequest, stream grpc.ServerStreamingServer[agentspb.AgentEvent]) error {
	cReq := &connect.Request[agentspb.RunTurnStreamRequest]{Msg: req}
	adapter := &grpcAgentEventStreamAdapter{stream: stream}
	return g.base.runTurnStreamInternal(stream.Context(), cReq, adapter)
}

// SteerSession wraps the Connect handler for classic gRPC.
func (g *GrpcServer) SteerSession(ctx context.Context, req *agentspb.SteerSessionRequest) (*agentspb.SteerSessionResponse, error) {
	cReq := &connect.Request[agentspb.SteerSessionRequest]{Msg: req}
	resp, err := g.base.SteerSession(ctx, cReq)
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

// SubmitReview wraps the Connect handler for classic gRPC.
func (g *GrpcServer) SubmitReview(ctx context.Context, req *agentspb.SubmitReviewRequest) (*agentspb.SubmitReviewResponse, error) {
	cReq := &connect.Request[agentspb.SubmitReviewRequest]{Msg: req}
	resp, err := g.base.SubmitReview(ctx, cReq)
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

// GetReview wraps the Connect handler for classic gRPC.
func (g *GrpcServer) GetReview(ctx context.Context, req *agentspb.GetReviewRequest) (*agentspb.GetReviewResponse, error) {
	cReq := &connect.Request[agentspb.GetReviewRequest]{Msg: req}
	resp, err := g.base.GetReview(ctx, cReq)
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

// ListReviews wraps the Connect handler for classic gRPC.
func (g *GrpcServer) ListReviews(ctx context.Context, req *agentspb.ListReviewsRequest) (*agentspb.ListReviewsResponse, error) {
	cReq := &connect.Request[agentspb.ListReviewsRequest]{Msg: req}
	resp, err := g.base.ListReviews(ctx, cReq)
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

// agentEventSender abstracts the Send method for both Connect and classic gRPC streams.
type agentEventSender interface {
	Send(*agentspb.AgentEvent) error
}

// grpcAgentEventStreamAdapter adapts a classic gRPC server stream to the agentEventSender interface.
type grpcAgentEventStreamAdapter struct {
	stream grpc.ServerStreamingServer[agentspb.AgentEvent]
}

func (a *grpcAgentEventStreamAdapter) Send(msg *agentspb.AgentEvent) error {
	return a.stream.Send(msg)
}

// connectAgentEventStreamAdapter adapts a Connect server stream to the agentEventSender interface.
type connectAgentEventStreamAdapter struct {
	stream *connect.ServerStream[agentspb.AgentEvent]
}

func (a *connectAgentEventStreamAdapter) Send(msg *agentspb.AgentEvent) error {
	return a.stream.Send(msg)
}
