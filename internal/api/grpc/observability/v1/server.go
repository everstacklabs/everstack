package v1

import (
	"context"
	"net/http"

	"connectrpc.com/connect"
	tracespb "github.com/everstacklabs/everstack/pkg/grpc/everstack/traces/v1"
	tracesconnect "github.com/everstacklabs/everstack/pkg/grpc/everstack/traces/v1/tracesconnect"
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/jmoiron/sqlx"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// Server implements the ObservabilityService gRPC server using ConnectRPC.
// The service proto lives in traces/v1 since observability is an extension of the traces domain.
type Server struct {
	ctx context.Context
	// db holds custom dashboards. Nil on a gateway without a primary
	// database, where the dashboard RPCs answer Unavailable.
	db *sqlx.DB
	// dashboardGate checks the custom_dashboards feature for one call. Nil
	// means no gate (tests, dev wiring).
	dashboardGate func(ctx context.Context, procedure string) error
}

const maxObservabilityRequestBytes = 1 << 20

// SetDB sets the Postgres handle custom dashboards are stored in.
func (s *Server) SetDB(db *sqlx.DB) { s.db = db }

// SetDashboardGate sets the custom_dashboards feature check. It is applied
// inside the handlers rather than as a service interceptor because only some
// calls are gated: creating and changing, but not reading, unsharing or
// deleting.
func (s *Server) SetDashboardGate(gate func(ctx context.Context, procedure string) error) {
	s.dashboardGate = gate
}

// CreateServerWithContext creates a new observability gRPC server with context
func CreateServerWithContext(ctx context.Context) *Server {
	return &Server{ctx: ctx}
}

// RegisterConnectServer registers the Connect RPC handler
func (s *Server) RegisterConnectServer(opts ...connect.HandlerOption) (string, http.Handler) {
	// Every request on this service is a small query or a dashboard of at most
	// 24 short widgets; cap the body so one request cannot pin memory.
	all := append([]connect.HandlerOption{connect.WithReadMaxBytes(maxObservabilityRequestBytes)}, opts...)
	return tracesconnect.NewObservabilityServiceHandler(s, all...)
}

// FileDescriptor returns the file descriptor for this service
func (s *Server) FileDescriptor() protoreflect.FileDescriptor {
	return tracespb.File_everstack_traces_v1_observability_service_proto
}

// AppName returns the service name
func (s *Server) AppName() string {
	return tracesconnect.ObservabilityServiceName
}

// MethodPrefix returns the method prefix
func (s *Server) MethodPrefix() string {
	return tracesconnect.ObservabilityServiceName
}

// RegisterGateway registers the grpc-gateway REST handler
func (s *Server) RegisterGateway(ctx context.Context, mux *runtime.ServeMux, endpoint string, opts []grpc.DialOption) error {
	return tracespb.RegisterObservabilityServiceHandlerFromEndpoint(ctx, mux, endpoint, opts)
}
