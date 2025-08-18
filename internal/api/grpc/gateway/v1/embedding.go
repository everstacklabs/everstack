package v1

import (
	"context"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/activity"
	gatewaypb "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
)

func (s *Server) Embeddings(ctx context.Context, req *connect.Request[gatewaypb.EmbeddingsRequest], stream *connect.ServerStream[gatewaypb.EmbeddingsResponse],
) (retErr error) {
	start := time.Now()
	activity.TriggerGatewayRequest(ctx, "GatewayService", "Embeddings")
	defer func() {
		status := 200
		if retErr != nil {
			status = 500
		}
		activity.TriggerGatewayResponse(ctx, "GatewayService", "Embeddings", status, time.Since(start))
	}()
	retErr = processEmbeddings(ctx, s, req.Msg, func(r *gatewaypb.EmbeddingsResponse) error { return stream.Send(r) })
	return retErr
}

// Classic gRPC Embeddings
func (g *GrpcServer) Embeddings(req *gatewaypb.EmbeddingsRequest, srv gatewaypb.GatewayService_EmbeddingsServer) error {
	return processEmbeddings(srv.Context(), g.base, req, func(r *gatewaypb.EmbeddingsResponse) error { return srv.Send(r) })
}
