package v1

import (
	"context"
	"errors"
	"fmt"
	"time"

	"sync/atomic"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/lib/correlation"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/lib/retrypolicy"
	gatewaypb "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
	"google.golang.org/grpc/metadata"
)

// Provider latency EWMA in milliseconds (alpha≈0.2 via integer smoothing)
var providerLatencyMsEWMA int64

// updateProviderLatency updates the EWMA of provider latency
func updateProviderLatency(d time.Duration) {
	ms := d.Milliseconds()
	if ms <= 0 {
		return
	}
	old := atomic.LoadInt64(&providerLatencyMsEWMA)
	if old == 0 {
		atomic.StoreInt64(&providerLatencyMsEWMA, ms)
		return
	}
	// new = (4*old + ms)/5  (alpha = 0.2)
	newV := (4*old + ms) / 5
	atomic.StoreInt64(&providerLatencyMsEWMA, newV)
}

// ProviderLatencyMsEWMA exposes the current EWMA for tuning
func ProviderLatencyMsEWMA() int64 { return atomic.LoadInt64(&providerLatencyMsEWMA) }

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
		if model == "" {
			return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("no default model configured - please specify a model in the request or configure a default provider"))
		}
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
		// Streaming: mid-stream fallback with per-step timeout/backoff/attempts
		steps := base.fallbackPlan(ctx)
		if len(steps) == 0 {
			steps = []FallbackStep{{Aliases: []string{model}, Strategy: "priority"}}
		} else {
			// Ensure primary alias is first in plan if absent
			hasPrimary := false
			for _, st := range steps {
				for _, al := range st.Aliases {
					if al == model {
						hasPrimary = true
						break
					}
				}
			}
			if !hasPrimary {
				steps = append([]FallbackStep{{Aliases: []string{model}, Strategy: "priority"}}, steps...)
			}
		}
		var lastErr error
		for _, step := range steps {
			for _, alias := range step.Aliases {
				attempts := step.MaxAttempts
				if attempts <= 0 {
					attempts = 1
				}
				for a := 1; a <= attempts; a++ {
					start := time.Now()
					tx := ctx
					var cancel context.CancelFunc = func() {}
					if step.TimeoutMs > 0 {
						tx, cancel = context.WithTimeout(ctx, time.Duration(step.TimeoutMs)*time.Millisecond)
					}
					r := norm
					r.Model = alias
					err := gw.HandleChatStream(tx, base.router, r, func(c gw.ChatResponseChunk) error { return send(toProtoResponseFromChunk(c)) })
					elapsed := time.Since(start)
					if cancel != nil {
						cancel()
					}
					if err == nil {
						logger.WithFields(
							"metric", "gateway_stream_success_latency_ms",
							"alias", alias,
							"attempt", a,
							"elapsed_ms", elapsed.Milliseconds(),
						).Info("metric: stream success")
						return nil
					}
					lastErr = err
					logger.WithFields(
						"alias", alias,
						"attempt", a,
						"elapsed_ms", elapsed.Milliseconds(),
						"retryable", retrypolicy.IsRetryable(err),
					).Warn("stream attempt failed")

					// If auth error on first attempt, try key rotation before giving up on this alias
					if a == 1 && retrypolicy.IsAuthenticationError(err) {
						logger.WithFields("alias", alias, "error", err.Error()).Info("gateway: stream auth error, attempting key rotation")
						maxKeyRotations := 10
						for keyRotation := 0; keyRotation < maxKeyRotations; keyRotation++ {
							rotated, currentKeyID := base.attemptKeyRotation(ctx, alias)
							if !rotated {
								break
							}
							if currentKeyID != "" {
								base.markFailedKey(currentKeyID)
							}

							// Retry with rotated key
							logger.WithFields("alias", alias, "rotation_attempt", keyRotation+1).Info("gateway: stream retrying with rotated key")
							tx2 := ctx
							var cancel2 context.CancelFunc = func() {}
							if step.TimeoutMs > 0 {
								tx2, cancel2 = context.WithTimeout(ctx, time.Duration(step.TimeoutMs)*time.Millisecond)
							}
							r2 := norm
							r2.Model = alias
							err = gw.HandleChatStream(tx2, base.router, r2, func(c gw.ChatResponseChunk) error { return send(toProtoResponseFromChunk(c)) })
							if cancel2 != nil {
								cancel2()
							}

							if err == nil {
								if currentKeyID != "" {
									base.clearFailedKey(currentKeyID)
								}
								logger.WithFields("alias", alias, "rotation_attempt", keyRotation+1).Info("gateway: stream success after key rotation")
								return nil
							}

							if !retrypolicy.IsAuthenticationError(err) {
								break // Different error, stop rotating
							}
							logger.WithFields("alias", alias, "rotation_attempt", keyRotation+1).Info("gateway: stream key rotation failed")
						}
						// After all rotations, update lastErr and break to next alias
						lastErr = err
						break
					}

					if !retrypolicy.IsRetryable(err) || a == attempts {
						break
					}
					if step.BackoffMs > 0 {
						time.Sleep(time.Duration(step.BackoffMs) * time.Millisecond)
					}
				}
			}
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

	// If auth error, attempt key rotation before provider fallback
	if retrypolicy.IsAuthenticationError(err) {
		logger.WithFields("model", model, "error", err.Error()).Info("gateway: authentication error detected, attempting key rotation")

		// Try rotating through all available keys for this provider
		maxKeyRotations := 10 // Prevent infinite loop
		for keyRotation := 0; keyRotation < maxKeyRotations; keyRotation++ {
			rotated, currentKeyID := base.attemptKeyRotation(ctx, model)
			if !rotated {
				logger.Info("gateway: no more keys available for rotation, proceeding to provider fallback")
				break
			}

			// Mark the current key as failed
			if currentKeyID != "" {
				base.markFailedKey(currentKeyID)
			}

			// Retry with rotated provider
			logger.WithFields("model", model, "rotation_attempt", keyRotation+1).Info("gateway: retrying with rotated key")
			resp, err = gw.HandleChat(ctx, base.router, norm)
			if err == nil {
				// Success! Clear the failed key marker for next request
				if currentKeyID != "" {
					base.clearFailedKey(currentKeyID)
				}
				return send(toProtoResponse(resp))
			}

			// Check if still auth error
			if !retrypolicy.IsAuthenticationError(err) {
				logger.WithFields("model", model, "error", err.Error()).Info("gateway: non-auth error after key rotation")
				break // Different error type, proceed to fallback
			}

			logger.WithFields("model", model, "rotation_attempt", keyRotation+1, "error", err.Error()).Info("gateway: key rotation attempt failed")
		}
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
				// timeout/cancel without success; proceed to next step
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
				start := time.Now()
				r := norm
				r.Model = alias
				if rr, e := gw.HandleChat(tx, base.router, r); e == nil {
					if cancel != nil {
						cancel()
					}
					elapsed := time.Since(start)
					logger.WithFields(
						"metric", "gateway_unary_success_latency_ms",
						"alias", alias,
						"attempt", a,
						"elapsed_ms", elapsed.Milliseconds(),
					).Info("metric: unary success")
					return send(toProtoResponse(rr))
				} else {
					last = e
					if cancel != nil {
						cancel()
					}
					elapsed := time.Since(start)
					logger.WithFields(
						"alias", alias,
						"attempt", a,
						"elapsed_ms", elapsed.Milliseconds(),
						"retryable", retrypolicy.IsRetryable(e),
					).Warn("unary attempt failed")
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
		if model == "" {
			return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("no default model configured - please specify a model in the request or configure a default provider"))
		}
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
