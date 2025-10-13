package v1

import (
	"context"
	"hash/fnv"
	"net/http"
	"sort"
	"strings"
	"time"

	"sync"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
	"github.com/everstacklabs/everstack/internal/api/common"
	"github.com/everstacklabs/everstack/internal/lib/correlation"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	_ "github.com/everstacklabs/everstack/internal/providers/anthropic"
	_ "github.com/everstacklabs/everstack/internal/providers/cohere"
	_ "github.com/everstacklabs/everstack/internal/providers/google"
	_ "github.com/everstacklabs/everstack/internal/providers/huggingface"
	_ "github.com/everstacklabs/everstack/internal/providers/mistral"
	_ "github.com/everstacklabs/everstack/internal/providers/ollama"
	_ "github.com/everstacklabs/everstack/internal/providers/openai"
	_ "github.com/everstacklabs/everstack/internal/providers/openrouter"
	gatewaypb "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
	gatewayconnect "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1/gatewayconnect"
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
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
	ctx    context.Context // Context containing CQRS system

	mu sync.RWMutex
}

// contextKey is a private type for context keys in this package.
type contextKey string

const stickyKeyContextKey contextKey = "everstack/sticky-key"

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

// CreateServerWithContext builds the Connect handler server with context
func CreateServerWithContext(ctx context.Context, cfg *validator.GatewayConfig, features *validator.FeaturesConfig) *Server {
	s := &Server{cfg: cfg, feat: features, ctx: ctx}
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

func (s *Server) AppName() string { return gatewayconnect.GatewayServiceName }

func (s *Server) MethodPrefix() string { return gatewayconnect.GatewayServiceName }

// RegisterGateway allows the Gateway service to self-register its grpc-gateway handlers.
func (s *Server) RegisterGateway(ctx context.Context, mux *runtime.ServeMux, endpoint string, opts []grpc.DialOption) error {
	return gatewaypb.RegisterGatewayServiceHandlerFromEndpoint(ctx, mux, endpoint, opts)
}

func (s *Server) defaultModel() string {
	// Prefer configured default alias or default flag; fallback to first model entry
	if s.cfg != nil {
		// Prefer explicit default_alias
		for _, mc := range s.cfg.Models {
			if mc.DefaultAlias != "" {
				return mc.DefaultAlias
			}
		}
		// Then any entry marked default
		for _, mc := range s.cfg.Models {
			if mc.Default && len(mc.Model) > 0 {
				return mc.Model[0]
			}
		}
		// Fallback: first configured
		if len(s.cfg.Models) > 0 && len(s.cfg.Models[0].Model) > 0 {
			return s.cfg.Models[0].Model[0]
		}
	}
	return "gpt-4o-mini"
}

// FallbackStep represents a single fallback attempt step.
type FallbackStep struct {
	Aliases     []string // one or many aliases; many means try in parallel
	Strategy    string   // "priority" | "round_robin" | "parallel"
	TimeoutMs   int      // per-step timeout (ms)
	BackoffMs   int      // per-attempt backoff (ms)
	MaxAttempts int      // attempts per alias
}

// fallbackPlan builds an ordered plan of fallback steps based on config factors.
func (s *Server) fallbackPlan(ctx context.Context) []FallbackStep {
	if s.cfg == nil || !s.cfg.LoadBalancer.Fallback.Enabled {
		return nil
	}
	steps := make([]FallbackStep, 0)
	// Default block first if enabled
	if s.cfg.LoadBalancer.Fallback.Default.Enabled && s.cfg.LoadBalancer.Fallback.Default.Model != "" {
		steps = append(steps, FallbackStep{Aliases: []string{strings.ToLower(s.cfg.LoadBalancer.Fallback.Default.Model)}, Strategy: "priority"})
	}
	// Factors ordered by priority asc
	factors := append([]validator.FallbackFactorConfig(nil), s.cfg.LoadBalancer.Fallback.Factors...)
	sort.Slice(factors, func(i, j int) bool { return factors[i].Priority < factors[j].Priority })
	for _, f := range factors {
		aliases := make([]string, 0, len(f.Models))
		for _, m := range f.Models {
			if m.Model != "" {
				aliases = append(aliases, strings.ToLower(m.Model))
			}
		}
		if len(aliases) == 0 {
			continue
		}
		switch strings.ToLower(f.Strategy) {
		case "parallel":
			steps = append(steps, FallbackStep{Aliases: aliases, Strategy: "parallel", TimeoutMs: f.TimeoutMs, BackoffMs: f.BackoffMs, MaxAttempts: f.MaxAttempts})
		case "round_robin":
			// rotate per request using correlation ID
			rot := 0
			key := correlation.GetCorrelationID(ctx)
			if key == "" {
				key = time.Now().UTC().Format(time.RFC3339Nano)
			}
			h := fnv.New32a()
			_, _ = h.Write([]byte(key))
			rot = int(h.Sum32() % uint32(len(aliases)))
			rotAliases := append(aliases[rot:], aliases[:rot]...)
			// enqueue sequentially after rotation
			for _, a := range rotAliases {
				steps = append(steps, FallbackStep{Aliases: []string{a}, Strategy: "priority", TimeoutMs: f.TimeoutMs, BackoffMs: f.BackoffMs, MaxAttempts: f.MaxAttempts})
			}
		default:
			// priority: enqueue sequential one-by-one
			for _, a := range aliases {
				steps = append(steps, FallbackStep{Aliases: []string{a}, Strategy: "priority", TimeoutMs: f.TimeoutMs, BackoffMs: f.BackoffMs, MaxAttempts: f.MaxAttempts})
			}
		}
	}
	return steps
}

// fallbackAliasOrder flattens the fallback plan into a de-duplicated sequential
// list of model aliases to try for unary requests. Aliases are lower-cased.
func (s *Server) fallbackAliasOrder(ctx context.Context) []string {
	steps := s.fallbackPlan(ctx)
	if len(steps) == 0 {
		return nil
	}
	ordered := make([]string, 0, len(steps))
	seen := make(map[string]struct{})
	for _, step := range steps {
		for _, alias := range step.Aliases {
			al := strings.ToLower(alias)
			if _, ok := seen[al]; ok {
				continue
			}
			seen[al] = struct{}{}
			ordered = append(ordered, al)
		}
	}
	return ordered
}

// hashKeyFromContext derives a sticky key; we rely on correlation ID for now.
func (s *Server) hashKeyFromContext(ctx context.Context) string {
	if v, ok := ctx.Value(stickyKeyContextKey).(string); ok && v != "" {
		return v
	}
	return correlation.GetCorrelationID(ctx)
}

// extractStickyKey chooses a sticky key from a getter based on configured key source.
func (s *Server) extractStickyKey(source string, get func(string) string) string {
	switch strings.ToLower(source) {
	case "api_key":
		key := get(common.EverstackApiKey)
		return key
	case "user_id":
		return get(common.XUserID)
	case "ip":
		ff := get(common.ForwardedFor)
		if ff != "" {
			parts := strings.Split(ff, ",")
			if len(parts) > 0 {
				return strings.TrimSpace(parts[0])
			}
		}
		if v := get("x-real-ip"); v != "" {
			return v
		}
	}
	return ""
}

// withKeySourceFromHeaders injects a sticky key into context based on configured key_source.
func (s *Server) withKeySourceFromHeaders(ctx context.Context, headers http.Header) context.Context {
	if s.cfg == nil {
		return ctx
	}
	key := s.extractStickyKey(s.cfg.LoadBalancer.KeySource, headers.Get)
	if key == "" {
		return ctx
	}
	return context.WithValue(ctx, stickyKeyContextKey, key)
}

// withKeySourceFromMetadata injects a sticky key into context from gRPC metadata.
func (s *Server) withKeySourceFromMetadata(ctx context.Context, md metadata.MD) context.Context {
	if s.cfg == nil {
		return ctx
	}
	getter := func(k string) string {
		v := md.Get(strings.ToLower(k))
		if len(v) > 0 {
			return v[0]
		}
		return ""
	}
	key := s.extractStickyKey(s.cfg.LoadBalancer.KeySource, getter)
	if key == "" {
		return ctx
	}
	return context.WithValue(ctx, stickyKeyContextKey, key)
}

// selectOmittedModel chooses a model alias when the request omits it.
// Stateless: derives choice from config and a stable hash (sticky key) per request.
func (s *Server) selectOmittedModel(ctx context.Context) string {
	if s.cfg == nil || !s.cfg.LoadBalancer.Enabled {
		return s.defaultModel()
	}
	// Strategy switch
	strategy := strings.ToLower(s.cfg.LoadBalancer.Strategy)

	// Build provider -> aliases from config and a flat alias list
	provToAliases := make(map[string][]string)
	providerList := make([]string, 0)
	seenProv := make(map[string]struct{})
	aliasList := make([]string, 0)
	for _, mc := range s.cfg.Models {
		prov := strings.ToLower(mc.Provider)
		for _, m := range mc.Model {
			al := strings.ToLower(m)
			provToAliases[prov] = append(provToAliases[prov], al)
			aliasList = append(aliasList, al)
		}
		if _, ok := seenProv[prov]; !ok {
			providerList = append(providerList, prov)
			seenProv[prov] = struct{}{}
		}
	}
	if len(providerList) == 0 {
		return s.defaultModel()
	}

	// priority: always choose default model
	if strategy == "priority" {
		return s.defaultModel()
	}

	// round_robin: rotate deterministically across all aliases using sticky key
	if strategy == "round_robin" && len(aliasList) > 0 {
		key := s.hashKeyFromContext(ctx)
		if key == "" {
			key = time.Now().UTC().Format(time.RFC3339Nano)
		}
		h := fnv.New32a()
		_, _ = h.Write([]byte(key))
		idx := int(h.Sum32() % uint32(len(aliasList)))
		return aliasList[idx]
	}

	// Build cumulative weights
	weights := s.cfg.LoadBalancer.Weights
	cum := make([]int, 0, len(providerList))
	provs := make([]string, 0, len(providerList))
	total := 0
	sort.Strings(providerList)
	for _, prov := range providerList {
		w := 1
		if v, ok := weights[prov]; ok && v > 0 {
			w = v
		}
		total += w
		cum = append(cum, total)
		provs = append(provs, prov)
	}

	// Sticky key from configured source, fallback to correlation/time
	key := s.hashKeyFromContext(ctx)
	if key == "" {
		key = time.Now().UTC().Format(time.RFC3339Nano)
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	r := int(h.Sum32() % uint32(total))
	// pick index
	idx := sort.SearchInts(cum, r+1)
	if idx < 0 || idx >= len(provs) {
		return s.defaultModel()
	}
	prov := provs[idx]
	aliases := provToAliases[prov]
	if len(aliases) > 0 {
		return aliases[0]
	}
	return s.defaultModel()
}
