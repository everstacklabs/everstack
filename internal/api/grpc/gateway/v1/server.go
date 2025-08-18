package v1

import (
	"context"
	"net/http"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	_ "github.com/everstacklabs/everstack/internal/providers/anthropic"
	_ "github.com/everstacklabs/everstack/internal/providers/openai"
	gatewaypb "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
	gatewayconnect "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1/gatewayconnect"
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/reflect/protoreflect"
)

var _ gatewayconnect.GatewayServiceHandler = (*Server)(nil)

// Also expose a classic gRPC wrapper
var _ gatewaypb.GatewayServiceServer = (*GrpcServer)(nil)

type Server struct {
	cfg    *validator.GatewayConfig
	feat   *validator.FeaturesConfig
	reg    *gw.Registry
	router *gw.Router
}

// GrpcServer wraps the Connect-backed Server to implement the classic gRPC service.
type GrpcServer struct {
	gatewaypb.UnimplementedGatewayServiceServer
	base *Server
}

// CreateServer builds the Connect handler server
func CreateServer(cfg *validator.GatewayConfig, features *validator.FeaturesConfig) *Server {
	s := &Server{cfg: cfg, feat: features}
	s.bootstrapFromConfig()
	return s
}

// CreateClassicServer builds the classic gRPC server backed by the same implementation.
func CreateClassicServer(cfg *validator.GatewayConfig, features *validator.FeaturesConfig) gatewaypb.GatewayServiceServer {
	return &GrpcServer{base: CreateServer(cfg, features)}
}

func (s *Server) FileDescriptor() protoreflect.FileDescriptor {
	return gatewaypb.File_everstack_gateway_v1_gateway_service_proto
}

func (s *Server) AppName() string {
	return gatewayconnect.GatewayServiceName
}

func (s *Server) MethodPrefix() string {
	return gatewayconnect.GatewayServiceName
}

// RegisterGateway allows the Gateway service to self-register its grpc-gateway handlers.
func (s *Server) RegisterGateway(ctx context.Context, mux *runtime.ServeMux, endpoint string, opts []grpc.DialOption) error {
	return gatewaypb.RegisterGatewayServiceHandlerFromEndpoint(ctx, mux, endpoint, opts)
}
