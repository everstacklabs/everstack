package v1

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/lib/correlation"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/lib/retrypolicy"
	gatewaypb "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
	"google.golang.org/grpc/metadata"
)

// Shared handler for ChatCompletion across Connect & gRPC
func processChatCompletion(ctx context.Context, base *Server, req *gatewaypb.ChatCompletionRequest, send func(*gatewaypb.ChatCompletionResponse) error) error {
	if base.router == nil {
		base.bootstrapFromConfig()
	}
	// Ensure a server-side correlation ID exists for this request
	ctx, _ = correlation.EnsureCorrelationID(ctx)
	// Inject sticky key from gRPC metadata if configured
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		ctx = base.withKeySourceFromMetadata(ctx, md)
	}
	// pick model: request overrides; else select via LB/defaults
	model := req.GetModel()
	if model == "" {
		model = base.selectOmittedModel(ctx)
	}
	// build normalized request
	norm := toGatewayRequest(req)
	norm.Model = model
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
		// Mid-stream fallback: try primary, on retryable error continue with next alias
		aliases := []string{model}
		for _, a := range base.fallbackAliasOrder(ctx) {
			if a != "" && a != model {
				aliases = append(aliases, a)
			}
		}
		var lastErr error
		for _, alias := range aliases {
			r := norm
			r.Model = alias
			err := gw.HandleChatStream(ctx, base.router, r, func(c gw.ChatResponseChunk) error { return send(toProtoResponseFromChunk(c)) })
			if err == nil {
				return nil
			}
			lastErr = err
			if !retrypolicy.IsRetryable(err) {
				return err
			}
			// continue to next alias
		}
		if lastErr != nil {
			return lastErr
		}
		return nil
	}
	// Unary: try primary, then fallbacks per plan
	logger.WithFields(
		"lb_selected_model", model,
		"lb_strategy", base.cfg.LoadBalancer.Strategy,
		"lb_key_source", base.cfg.LoadBalancer.KeySource,
		"fallback_chain", base.fallbackAliasOrder(ctx),
	).Debug("gateway: primary selection")
	resp, err := gw.HandleChat(ctx, base.router, norm)
	if err == nil {
		return send(toProtoResponse(resp))
	}
	// Build fallback plan (supports priority, round_robin, parallel)
	plan := base.fallbackPlan(ctx)
	for _, step := range plan {
		if len(step.Aliases) == 0 {
			continue
		}
		if step.Strategy == "parallel" && len(step.Aliases) > 1 {
			// Race all aliases; return first success
			var tx context.Context = ctx
			var cancel context.CancelFunc = func() {}
			if step.TimeoutMs > 0 {
				tx, cancel = context.WithTimeout(ctx, time.Duration(step.TimeoutMs)*time.Millisecond)
			} else {
				tx, cancel = context.WithCancel(ctx)
			}
			defer cancel()
			resCh := make(chan gw.ChatCompletionResponse, 1)
			errCh := make(chan error, len(step.Aliases))
			for _, alias := range step.Aliases {
				al := alias
				go func() {
					r := norm
					r.Model = al
					if rr, e := gw.HandleChat(tx, base.router, r); e == nil {
						select {
						case resCh <- rr:
						default:
						}
					} else {
						errCh <- e
					}
				}()
			}
			select {
			case rr := <-resCh:
				cancel()
				return send(toProtoResponse(rr))
			case <-tx.Done():
				// context canceled; continue
			default:
				// If no immediate success, drain errors and continue after small window
				cancel()
			}
			continue
		}
		// priority / round_robin already expanded into single-alias steps
		for _, alias := range step.Aliases {
			if alias == "" || alias == model {
				continue
			}
			attempts := step.MaxAttempts
			if attempts <= 0 {
				attempts = 1
			}
			var last error
			for a := 1; a <= attempts; a++ {
				var tx context.Context = ctx
				var cancel context.CancelFunc = func() {}
				if step.TimeoutMs > 0 {
					tx, cancel = context.WithTimeout(ctx, time.Duration(step.TimeoutMs)*time.Millisecond)
				}
				r := norm
				r.Model = alias
				if rr, e := gw.HandleChat(tx, base.router, r); e == nil {
					if cancel != nil {
						cancel()
					}
					return send(toProtoResponse(rr))
				} else {
					last = e
					if cancel != nil {
						cancel()
					}
					if !retrypolicy.IsRetryable(e) || a == attempts {
						break
					}
					if step.BackoffMs > 0 {
						time.Sleep(time.Duration(step.BackoffMs) * time.Millisecond)
					}
				}
			}
			if last == nil {
				continue
			}
		}
	}
	// return original error if all failed
	return err
}

// Shared handler for Embeddings across Connect & gRPC
func processEmbeddings(ctx context.Context, base *Server, req *gatewaypb.EmbeddingsRequest, send func(*gatewaypb.EmbeddingsResponse) error) error {
	if base.router == nil {
		base.bootstrapFromConfig()
	}
	// Ensure a server-side correlation ID exists for this request
	ctx, _ = correlation.EnsureCorrelationID(ctx)
	model := req.GetModel()
	if model == "" {
		model = base.selectOmittedModel(ctx)
	}
	// Primary
	norm := gw.EmbeddingsRequest{Model: model, Input: req.GetInput()}
	resp, err := gw.HandleEmbeddings(ctx, base.router, norm)
	if err == nil {
		emb := make([]float32, len(resp.Embedding))
		for i, v := range resp.Embedding {
			emb[i] = float32(v)
		}
		return send(&gatewaypb.EmbeddingsResponse{Embedding: emb})
	}
	// Fallbacks
	plan := base.fallbackPlan(ctx)
	for _, step := range plan {
		if len(step.Aliases) == 0 {
			continue
		}
		if step.Strategy == "parallel" && len(step.Aliases) > 1 {
			tx, cancel := context.WithCancel(ctx)
			resCh := make(chan gw.EmbeddingsResponse, 1)
			errCh := make(chan error, len(step.Aliases))
			for _, alias := range step.Aliases {
				al := alias
				go func() {
					if rr, e := gw.HandleEmbeddings(tx, base.router, gw.EmbeddingsRequest{Model: al, Input: req.GetInput()}); e == nil {
						select {
						case resCh <- rr:
						default:
						}
					} else {
						errCh <- e
					}
				}()
			}
			select {
			case rr := <-resCh:
				cancel()
				emb := make([]float32, len(rr.Embedding))
				for i, v := range rr.Embedding {
					emb[i] = float32(v)
				}
				return send(&gatewaypb.EmbeddingsResponse{Embedding: emb})
			case <-tx.Done():
				cancel()
			}
			continue
		}
		for _, alias := range step.Aliases {
			if alias == "" || alias == model {
				continue
			}
			if rr, e := gw.HandleEmbeddings(ctx, base.router, gw.EmbeddingsRequest{Model: alias, Input: req.GetInput()}); e == nil {
				emb := make([]float32, len(rr.Embedding))
				for i, v := range rr.Embedding {
					emb[i] = float32(v)
				}
				return send(&gatewaypb.EmbeddingsResponse{Embedding: emb})
			}
		}
	}
	return err
}
