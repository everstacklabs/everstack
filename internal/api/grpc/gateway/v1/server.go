package v1

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
	"github.com/everstacklabs/everstack/internal/activity"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/providers/factory"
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
	reg    *gw.Registry
	router *gw.Router
}

// GrpcServer wraps the Connect-backed Server to implement the classic gRPC service.
type GrpcServer struct {
	gatewaypb.UnimplementedGatewayServiceServer
	base *Server
}

// CreateServer builds the Connect handler server
func CreateServer(cfg *validator.GatewayConfig) *Server {
	s := &Server{cfg: cfg}
	s.bootstrapFromConfig()
	return s
}

// CreateClassicServer builds the classic gRPC server backed by the same implementation.
func CreateClassicServer(cfg *validator.GatewayConfig) gatewaypb.GatewayServiceServer {
	return &GrpcServer{base: CreateServer(cfg)}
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

// RPCs

func (s *Server) GetGateway(_ context.Context, _ *connect.Request[gatewaypb.GetGatewayRequest]) (*connect.Response[gatewaypb.GetGatewayResponse], error) {
	return connect.NewResponse(&gatewaypb.GetGatewayResponse{}), nil
}

// Classic gRPC GetGateway
func (g *GrpcServer) GetGateway(ctx context.Context, _ *gatewaypb.GetGatewayRequest) (*gatewaypb.GetGatewayResponse, error) {
	_ = ctx
	return &gatewaypb.GetGatewayResponse{}, nil
}

// Shared handler for ChatCompletion across Connect & gRPC
func processChatCompletion(ctx context.Context, base *Server, req *gatewaypb.ChatCompletionRequest, send func(*gatewaypb.ChatCompletionResponse) error) error {
	if base.router == nil {
		base.bootstrapFromConfig()
	}
	norm := toGatewayRequest(req)
	norm.Model = base.defaultModel()
	norm.Sampling = base.samplingForModel(norm.Model)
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
	retErr = processChatCompletion(ctx, s, req.Msg, func(r *gatewaypb.ChatCompletionResponse) error { return stream.Send(r) })
	return retErr
}

// Classic gRPC ChatCompletion
func (g *GrpcServer) ChatCompletion(req *gatewaypb.ChatCompletionRequest, srv gatewaypb.GatewayService_ChatCompletionServer) error {
	return processChatCompletion(srv.Context(), g.base, req, func(r *gatewaypb.ChatCompletionResponse) error { return srv.Send(r) })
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

func (s *Server) Embeddings(
	ctx context.Context,
	req *connect.Request[gatewaypb.EmbeddingsRequest],
	stream *connect.ServerStream[gatewaypb.EmbeddingsResponse],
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

// RegisterGateway allows the Gateway service to self-register its grpc-gateway handlers.
func (s *Server) RegisterGateway(ctx context.Context, mux *runtime.ServeMux, endpoint string, opts []grpc.DialOption) error {
	return gatewaypb.RegisterGatewayServiceHandlerFromEndpoint(ctx, mux, endpoint, opts)
}

// Optional: expose an SSE streaming handler that uses the same router.
// Mount this under an HTTP mux when you want SSE streaming.
func (s *Server) SSEChatHandler() (string, http.Handler) {
	if s.router == nil {
		s.bootstrapFromConfig()
	}
	path := "/v1/chat/stream"
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		msg := strings.TrimSpace(r.URL.Query().Get("message"))
		if msg == "" {
			msg = "Hello"
		}
		sender := gw.NewSSEStreamSender(w)
		req := gw.ChatCompletionRequest{Model: s.defaultModel(), Messages: []gw.Message{gw.NewMessage(gw.RoleUser, gw.Text(msg))}, Stream: true}
		_ = gw.HandleChatStream(r.Context(), s.router, req, func(c gw.ChatResponseChunk) error { return sender.Send(&c) })
	})
	return path, h
}

// bootstrapFromConfig builds providers and router from gateway.yaml config.
func (s *Server) bootstrapFromConfig() {
	reg := gw.NewRegistry()
	modelMap := map[string]string{}
	if s.cfg != nil {
		aggregated := make(map[string]*factory.AggregatedInput)
		for _, mc := range s.cfg.Models {
			provider := strings.ToLower(mc.Provider)
			for _, model := range mc.Model {
				modelMap[strings.ToLower(model)] = provider
			}
			agg := aggregated[provider]
			if agg == nil {
				agg = &factory.AggregatedInput{Provider: provider}
				aggregated[provider] = agg
			}
			if agg.APIKey == "" && mc.APIKey != "" {
				agg.APIKey = mc.APIKey
			}
			if agg.BaseURL == "" && mc.BaseURL != "" {
				agg.BaseURL = mc.BaseURL
			}
			agg.Models = append(agg.Models, mc.Model...)
			agg.Raw = append(agg.Raw, mc)
		}
		for prov, in := range aggregated {
			if f, ok := factory.Default.Get(prov); ok {
				if p, err := f(*in); err == nil && p != nil {
					reg.Register(p)
				}
			}
		}
	}
	s.reg = reg
	s.router = gw.NewRouter(reg, modelMap)
}

func (s *Server) defaultModel() string {
	if s.cfg != nil && len(s.cfg.Models) > 0 && len(s.cfg.Models[0].Model) > 0 {
		return s.cfg.Models[0].Model[0]
	}
	return "gpt-4o-mini"
}

func (s *Server) samplingForModel(model string) gw.SamplingParams {
	var out gw.SamplingParams
	if s.cfg == nil {
		return out
	}
	for _, mc := range s.cfg.Models {
		for _, m := range mc.Model {
			if strings.EqualFold(m, model) {
				out.Temperature = mc.Temperature
				out.TopP = mc.TopP
				out.MaxTokens = mc.MaxTokens
				out.Stop = mc.Stop
				return out
			}
		}
	}
	return out
}
