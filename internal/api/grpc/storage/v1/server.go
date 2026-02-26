package v1

import (
	"context"
	"net/http"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/storage"
	storagepb "github.com/everstacklabs/everstack/pkg/grpc/everstack/storage/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/storage/v1/storageconnect"
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/jmoiron/sqlx"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/reflect/protoreflect"
)

var _ storagepb.ObjectStorageServiceServer = (*GrpcServer)(nil)

var _ interface {
	RegisterConnectServer(...connect.Interceptor) (string, http.Handler)
	FileDescriptor() protoreflect.FileDescriptor
} = (*Server)(nil)

type Server struct {
	ctx   context.Context
	store storage.ObjectStore
	db    *sqlx.DB
}

type GrpcServer struct {
	storagepb.UnimplementedObjectStorageServiceServer
	base *Server
}

func CreateServer() *Server {
	return &Server{}
}

func CreateServerWithContext(ctx context.Context) *Server {
	return &Server{ctx: ctx}
}

func CreateServerWithDeps(ctx context.Context, store storage.ObjectStore, db *sqlx.DB) *Server {
	return &Server{ctx: ctx, store: store, db: db}
}

func CreateClassicServer() storagepb.ObjectStorageServiceServer {
	return &GrpcServer{base: CreateServer()}
}

func CreateClassicServerWithContext(ctx context.Context) storagepb.ObjectStorageServiceServer {
	return &GrpcServer{base: CreateServerWithContext(ctx)}
}

func (s *Server) FileDescriptor() protoreflect.FileDescriptor {
	return storagepb.File_everstack_storage_v1_storage_service_proto
}

func (s *Server) AppName() string {
	return storageconnect.ObjectStorageServiceName
}

func (s *Server) MethodPrefix() string {
	return storageconnect.ObjectStorageServiceName
}

func (s *Server) RegisterGateway(ctx context.Context, mux *runtime.ServeMux, endpoint string, opts []grpc.DialOption) error {
	return storagepb.RegisterObjectStorageServiceHandlerFromEndpoint(ctx, mux, endpoint, opts)
}

// GrpcServer wrapper methods
func (g *GrpcServer) ConfigureStorage(ctx context.Context, req *storagepb.ConfigureStorageRequest) (*storagepb.ConfigureStorageResponse, error) {
	cReq := &connect.Request[storagepb.ConfigureStorageRequest]{Msg: req}
	resp, err := g.base.ConfigureStorage(ctx, cReq)
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (g *GrpcServer) GetStorageConfig(ctx context.Context, req *storagepb.GetStorageConfigRequest) (*storagepb.GetStorageConfigResponse, error) {
	cReq := &connect.Request[storagepb.GetStorageConfigRequest]{Msg: req}
	resp, err := g.base.GetStorageConfig(ctx, cReq)
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (g *GrpcServer) ListStorageConfigs(ctx context.Context, req *storagepb.ListStorageConfigsRequest) (*storagepb.ListStorageConfigsResponse, error) {
	cReq := &connect.Request[storagepb.ListStorageConfigsRequest]{Msg: req}
	resp, err := g.base.ListStorageConfigs(ctx, cReq)
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (g *GrpcServer) UpdateStorageConfig(ctx context.Context, req *storagepb.UpdateStorageConfigRequest) (*storagepb.UpdateStorageConfigResponse, error) {
	cReq := &connect.Request[storagepb.UpdateStorageConfigRequest]{Msg: req}
	resp, err := g.base.UpdateStorageConfig(ctx, cReq)
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (g *GrpcServer) DeleteStorageConfig(ctx context.Context, req *storagepb.DeleteStorageConfigRequest) (*storagepb.DeleteStorageConfigResponse, error) {
	cReq := &connect.Request[storagepb.DeleteStorageConfigRequest]{Msg: req}
	resp, err := g.base.DeleteStorageConfig(ctx, cReq)
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (g *GrpcServer) GetPresignedUploadURL(ctx context.Context, req *storagepb.GetPresignedUploadURLRequest) (*storagepb.GetPresignedUploadURLResponse, error) {
	cReq := &connect.Request[storagepb.GetPresignedUploadURLRequest]{Msg: req}
	resp, err := g.base.GetPresignedUploadURL(ctx, cReq)
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (g *GrpcServer) CompleteUpload(ctx context.Context, req *storagepb.CompleteUploadRequest) (*storagepb.CompleteUploadResponse, error) {
	cReq := &connect.Request[storagepb.CompleteUploadRequest]{Msg: req}
	resp, err := g.base.CompleteUpload(ctx, cReq)
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (g *GrpcServer) GetPresignedDownloadURL(ctx context.Context, req *storagepb.GetPresignedDownloadURLRequest) (*storagepb.GetPresignedDownloadURLResponse, error) {
	cReq := &connect.Request[storagepb.GetPresignedDownloadURLRequest]{Msg: req}
	resp, err := g.base.GetPresignedDownloadURL(ctx, cReq)
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (g *GrpcServer) DeleteObject(ctx context.Context, req *storagepb.DeleteObjectRequest) (*storagepb.DeleteObjectResponse, error) {
	cReq := &connect.Request[storagepb.DeleteObjectRequest]{Msg: req}
	resp, err := g.base.DeleteObject(ctx, cReq)
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (g *GrpcServer) ListObjects(ctx context.Context, req *storagepb.ListObjectsRequest) (*storagepb.ListObjectsResponse, error) {
	cReq := &connect.Request[storagepb.ListObjectsRequest]{Msg: req}
	resp, err := g.base.ListObjects(ctx, cReq)
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (g *GrpcServer) GetStorageUsage(ctx context.Context, req *storagepb.GetStorageUsageRequest) (*storagepb.GetStorageUsageResponse, error) {
	cReq := &connect.Request[storagepb.GetStorageUsageRequest]{Msg: req}
	resp, err := g.base.GetStorageUsage(ctx, cReq)
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}
