package v1

import (
	"context"
	"net/http"

	"connectrpc.com/connect"
	api_keypb "github.com/everstacklabs/everstack/pkg/grpc/everstack/api_key/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/api_key/v1/api_keyconnect"
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/reflect/protoreflect"
)

var _ api_keypb.ApiKeyServiceServer = (*GrpcServer)(nil)

// Ensure Server implements ConnectServer contract from internal/api/grpc/server
var _ interface {
	RegisterConnectServer(...connect.Interceptor) (string, http.Handler)
	FileDescriptor() protoreflect.FileDescriptor
} = (*Server)(nil)

type Server struct {
	ctx context.Context // Context containing CQRS system
}

type GrpcServer struct {
	api_keypb.UnimplementedApiKeyServiceServer
	base *Server
}

func CreateServer() *Server {
	return &Server{}
}

func CreateServerWithContext(ctx context.Context) *Server {
	return &Server{ctx: ctx}
}

func CreateClassicServer() api_keypb.ApiKeyServiceServer {
	return &GrpcServer{base: CreateServer()}
}

func CreateClassicServerWithContext(ctx context.Context) api_keypb.ApiKeyServiceServer {
	return &GrpcServer{base: CreateServerWithContext(ctx)}
}

func (s *Server) FileDescriptor() protoreflect.FileDescriptor {
	return api_keypb.File_everstack_api_key_v1_api_key_service_proto
}

func (s *Server) AppName() string {
	return api_keyconnect.ApiKeyServiceName
}
func (s *Server) MethodPrefix() string {
	return api_keyconnect.ApiKeyServiceName
}

// RegisterGateway wires REST endpoints under /v1 via grpc-gateway
func (s *Server) RegisterGateway(ctx context.Context, mux *runtime.ServeMux, endpoint string, opts []grpc.DialOption) error {
	// Use local server registration to avoid requiring an in-process gRPC server
	classic := &GrpcServer{base: s}
	return api_keypb.RegisterApiKeyServiceHandlerServer(ctx, mux, classic)
}
