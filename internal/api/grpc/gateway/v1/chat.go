package v1

import (
	"context"
	"net/http"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/activity"
	"github.com/everstacklabs/everstack/internal/lib/correlation"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	gatewaypb "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
	"google.golang.org/grpc/metadata"
)

// ChatCompletion implements the streaming Connect signature.
// It auto-picks model and sampling defaults from gateway config; request values are ignored.
func (s *Server) ChatCompletion(ctx context.Context, req *connect.Request[gatewaypb.ChatCompletionRequest], stream *connect.ServerStream[gatewaypb.ChatCompletionResponse]) (retErr error) {
	start := time.Now()
	activity.TriggerGatewayRequest(ctx, "GatewayService", "ChatCompletion")
	defer func() {
		status := 200
		if retErr != nil {
			status = 500
		}
		activity.TriggerGatewayResponse(ctx, "GatewayService", "ChatCompletion", status, time.Since(start))
	}()

	// Add correlation ID to response headers if present in context
	correlationID := correlation.GetCorrelationID(ctx)
	logger.WithFields(
		"correlation_id", correlationID,
		"procedure", "ChatCompletion",
		"has_correlation_id", correlationID != "",
	).Info("ChatCompletion correlation ID check")

	if correlationID != "" {
		stream.ResponseHeader().Set(correlation.CorrelationIDHeader, correlationID)
		logger.WithFields(
			"correlation_id", correlationID,
			"procedure", "ChatCompletion",
		).Trace("Added correlation ID to Connect response headers")
	} else {
		logger.Warn("No correlation ID found in context for ChatCompletion")
	}

	// Seed sticky key from incoming headers per gateway.yaml load_balancer.key_source
	ctx = s.withKeySourceFromHeaders(ctx, req.Header())

	retErr = processChatCompletion(ctx, s, req.Msg, func(r *gatewaypb.ChatCompletionResponse) error { return stream.Send(r) })
	return retErr
}

// Classic gRPC ChatCompletion
func (g *GrpcServer) ChatCompletion(req *gatewaypb.ChatCompletionRequest, srv gatewaypb.GatewayService_ChatCompletionServer) error {
	// Add correlation ID to response headers if present in context
	if correlationID := correlation.GetCorrelationID(srv.Context()); correlationID != "" {
		// For classic gRPC, we need to add metadata to the response
		md := metadata.New(map[string]string{
			correlation.CorrelationIDHeader: correlationID,
		})
		srv.SetHeader(md)
	}

	// Seed sticky key from incoming headers per gateway.yaml load_balancer.key_source
	if md, ok := metadata.FromIncomingContext(srv.Context()); ok {
		hdr := http.Header{}
		for k, vals := range md {
			for _, v := range vals {
				hdr.Add(k, v)
			}
		}
		ctx := g.base.withKeySourceFromHeaders(srv.Context(), hdr)
		return processChatCompletion(ctx, g.base, req, func(r *gatewaypb.ChatCompletionResponse) error { return srv.Send(r) })
	}

	return processChatCompletion(srv.Context(), g.base, req, func(r *gatewaypb.ChatCompletionResponse) error { return srv.Send(r) })
}
