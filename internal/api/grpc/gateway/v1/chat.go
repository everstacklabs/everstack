package v1

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/activity"
	"github.com/everstacklabs/everstack/internal/commands/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/cqrs"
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

	// Get resolved model for CQRS (use omitted model selection if needed)
	resolvedModel := req.Msg.Model
	if resolvedModel == "" {
		resolvedModel = s.selectOmittedModel(ctx)
		if resolvedModel == "" {
			return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("no default model configured - please specify a model in the request or configure a default provider"))
		}
	}

	// NOTE: ************** MOCK PATH **************
	// Baseline mock path: when X-MF-Mock: true is present, short-circuit provider call
	if strings.EqualFold(req.Header().Get("X-MF-Mock"), "true") {
		logger.WithFields(
			"correlation_id", correlationID,
			"procedure", "ChatCompletion",
			"mock", true,
		).Info("Connect mock short-circuit")
		resp := &gatewaypb.ChatCompletionResponse{
			Id:      correlationID,
			Created: time.Now().Unix(),
			Model:   resolvedModel,
			Choices: []*gatewaypb.Choice{
				{Index: 0, Message: &gatewaypb.Message{Role: gatewaypb.Role_ROLE_ASSISTANT, Content: []*gatewaypb.ContentPart{{Type: "text", Data: &gatewaypb.ContentPart_Text{Text: "mock response"}}}}, FinishReason: "stop"},
			},
		}
		return stream.Send(resp)
	}

	// Execute CQRS command for chat completion with resolved model
	if err := s.executeChatCommandWithModel(ctx, req.Msg, resolvedModel, correlationID); err != nil {
		logger.WithFields("correlation_id", correlationID, "error", err.Error()).Warn("failed to execute CQRS chat command")
	}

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

	// MOCK PATH for grpc-gateway calls: respect X-MF-Mock header forwarded into metadata
	if md, ok := metadata.FromIncomingContext(srv.Context()); ok {
		vals := md.Get("x-mf-mock")
		if len(vals) > 0 && strings.EqualFold(vals[0], "true") {
			cid := correlation.GetCorrelationID(srv.Context())
			logger.WithFields(
				"correlation_id", cid,
				"procedure", "ChatCompletion",
				"mock", true,
			).Info("gRPC mock short-circuit")
			model := req.GetModel()
			if model == "" {
				model = g.base.selectOmittedModel(srv.Context())
				if model == "" {
					return fmt.Errorf("no default model configured - please specify a model in the request or configure a default provider")
				}
			}
			resp := &gatewaypb.ChatCompletionResponse{
				Id:      cid,
				Created: time.Now().Unix(),
				Model:   model,
				Choices: []*gatewaypb.Choice{
					{Index: 0, Message: &gatewaypb.Message{Role: gatewaypb.Role_ROLE_ASSISTANT, Content: []*gatewaypb.ContentPart{{Type: "text", Data: &gatewaypb.ContentPart_Text{Text: "mock response"}}}}, FinishReason: "stop"},
				},
			}
			return srv.Send(resp)
		}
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

		// Execute CQRS command for chat completion with resolved model
		correlationID := correlation.GetCorrelationID(ctx)
		resolvedModel := req.Model
		if resolvedModel == "" {
			resolvedModel = g.base.selectOmittedModel(ctx)
			if resolvedModel == "" {
				return fmt.Errorf("no default model configured - please specify a model in the request or configure a default provider")
			}
		}
		if err := g.base.executeChatCommandWithModel(ctx, req, resolvedModel, correlationID); err != nil {
			logger.WithFields("correlation_id", correlationID, "error", err.Error()).Warn("failed to execute CQRS chat command")
		}

		return processChatCompletion(ctx, g.base, req, func(r *gatewaypb.ChatCompletionResponse) error { return srv.Send(r) })
	}

	// Execute CQRS command for chat completion (fallback case)
	correlationID := correlation.GetCorrelationID(srv.Context())
	resolvedModel := req.Model
	if resolvedModel == "" {
		resolvedModel = g.base.selectOmittedModel(srv.Context())
		if resolvedModel == "" {
			return fmt.Errorf("no default model configured - please specify a model in the request or configure a default provider")
		}
	}
	if err := g.base.executeChatCommandWithModel(srv.Context(), req, resolvedModel, correlationID); err != nil {
		logger.WithFields("correlation_id", correlationID, "error", err.Error()).Warn("failed to execute CQRS chat command")
	}

	return processChatCompletion(srv.Context(), g.base, req, func(r *gatewaypb.ChatCompletionResponse) error { return srv.Send(r) })
}

// executeChatCommandWithModel creates and dispatches a CQRS command for chat completion.
func (s *Server) executeChatCommandWithModel(ctx context.Context, req *gatewaypb.ChatCompletionRequest, resolvedModel, correlationID string) error {
	// Get CQRS system from server context first, then try request context
	var cqrsSystem *cqrs.System
	var err error

	if s.ctx != nil {
		cqrsSystem, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil || cqrsSystem == nil {
		cqrsSystem, err = cqrs.GetSystemFromContext(ctx)
	}
	if err != nil || cqrsSystem == nil {
		// CQRS is optional, so just log and continue
		logger.WithFields("correlation_id", correlationID).Debug("CQRS system not available in context")
		return nil
	}

	// Extract user information from headers or context
	userID := s.extractUserID(ctx)
	apiKey := s.extractAPIKey(ctx)

	// Convert protobuf messages to command format
	var messages []gateway.ChatMessage
	for _, msg := range req.Messages {
		var content []gateway.MessageContent
		for _, c := range msg.Content {
			// Map protobuf fields to command fields based on oneof structure
			var text, url string

			// Handle the oneof data field
			switch data := c.Data.(type) {
			case *gatewaypb.ContentPart_Text:
				text = data.Text
			case *gatewaypb.ContentPart_ImageUrl:
				url = data.ImageUrl
			}

			content = append(content, gateway.MessageContent{
				Type: c.Type,
				Text: text,
				URL:  url,
			})
		}

		messages = append(messages, gateway.ChatMessage{
			Role:    msg.Role.String(),
			Content: content,
			Name:    "", // Name field might not exist in protobuf
		})
	}

	// Handle stream field (might be a pointer)
	stream := false
	if req.Stream != nil {
		stream = *req.Stream
	}

	// Create and dispatch the command with resolved model
	// Get provider for the resolved model
	provider := s.getProviderForModel(resolvedModel)

	chatCmd := gateway.NewProcessChatCommand(
		resolvedModel,
		provider,
		messages,
		stream,
		userID,
		apiKey,
		correlationID,
	)

	return cqrsSystem.CommandBus.Dispatch(ctx, chatCmd)
}

// getProviderForModel returns the provider name for a given model using the router's mapping.
func (s *Server) getProviderForModel(model string) string {
	if s.router == nil {
		return "unknown"
	}

	// Try to resolve the model through the router to get the provider
	_, route, err := s.router.Resolve(model)
	if err != nil {
		return "unknown"
	}

	return route.ProviderName
}

// extractUserID extracts user ID from request context or headers.
func (s *Server) extractUserID(ctx context.Context) string {
	// Try to get from correlation context first
	if userID := correlation.GetCorrelationID(ctx); userID != "" {
		// Use correlation ID as a fallback user identifier
		return "user_" + userID[:8] // Use first 8 chars
	}

	// TODO: Implement proper user ID extraction from JWT/headers
	// For now, generate a simple user identifier
	return "anonymous"
}

// extractAPIKey extracts API key from request context or headers.
func (s *Server) extractAPIKey(ctx context.Context) string {
	// TODO: Extract from Authorization header or x-everstack-api-key
	// For now, return a placeholder
	return "api_key_placeholder"
}
