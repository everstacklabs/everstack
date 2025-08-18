package v1

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	gatewaypb "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
)

// Shared handler for ChatCompletion across Connect & gRPC
func processChatCompletion(ctx context.Context, base *Server, req *gatewaypb.ChatCompletionRequest, send func(*gatewaypb.ChatCompletionResponse) error) error {
	if base.router == nil {
		base.bootstrapFromConfig()
	}
	norm := toGatewayRequest(req)
	norm.Model = base.defaultModel()
	norm.Sampling = base.samplingForModel(norm.Model)
	// Presence-based defaulting: request overrides; else default to features
	defaultStream := false
	if base.feat != nil {
		defaultStream = base.feat.Gateway.EnableStreaming
	}
	// Presence-based defaulting: request overrides; else default to features
	wantStream := defaultStream
	if req.Stream != nil { // presence check (now works after proto regen)
		wantStream = req.GetStream()
	}
	if wantStream && base.feat != nil && !base.feat.Gateway.EnableStreaming {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("streaming is disabled by server policy"))
	}
	norm.Stream = wantStream
	// Server-side gate: if streaming requested but disabled by policy, reject
	if norm.Stream && base.feat != nil && !base.feat.Gateway.EnableStreaming {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("streaming is disabled by server policy"))
	}
	if len(norm.Messages) == 0 {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("messages must contain at least 1 message"))
	}
	if norm.Stream {
		return gw.HandleChatStream(ctx, base.router, norm, func(c gw.ChatResponseChunk) error { return send(toProtoResponseFromChunk(c)) })
	}
	resp, err := gw.HandleChat(ctx, base.router, norm)
	if err != nil {
		return err
	}
	return send(toProtoResponse(resp))
}

// Shared handler for Embeddings across Connect & gRPC
func processEmbeddings(ctx context.Context, base *Server, req *gatewaypb.EmbeddingsRequest, send func(*gatewaypb.EmbeddingsResponse) error) error {
	if base.router == nil {
		base.bootstrapFromConfig()
	}
	norm := gw.EmbeddingsRequest{Model: base.defaultModel(), Input: req.GetInput()}
	resp, err := gw.HandleEmbeddings(ctx, base.router, norm)
	if err != nil {
		return err
	}
	emb := make([]float32, len(resp.Embedding))
	for i, v := range resp.Embedding {
		emb[i] = float32(v)
	}
	return send(&gatewaypb.EmbeddingsResponse{Embedding: emb})
}
