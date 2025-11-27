package v1

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"sync/atomic"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/commands/handlers/gateway/chat"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/correlation"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/lib/retrypolicy"
	"github.com/everstacklabs/everstack/internal/telemetry"
	attrs "github.com/everstacklabs/everstack/internal/telemetry/attributes"
	gatewaypb "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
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
	// Inject repository from server context into request context
	if base.ctx != nil {
		if repo := base.ctx.Value(contextkeys.ProviderRepo); repo != nil {
			ctx = context.WithValue(ctx, contextkeys.ProviderRepo, repo)
		}
	}

	// Ensure a server-side correlation ID exists for this request
	ctx, _ = correlation.EnsureCorrelationID(ctx)

	// Extract correlation ID for consistent use across all events
	correlationID := correlation.GetCorrelationID(ctx)

	// Start distributed trace span for gateway request
	ctx, span := telemetry.StartGatewaySpan(ctx, "gateway.chat.completion",
		telemetry.WithRequestID(correlationID),
	)
	defer span.End()

	// Enrich trace context with metadata
	traceCtx := telemetry.GetTraceContext(ctx)
	traceCtx.TraceName = "Chat Completion"

	// Extract userId, sessionId from context
	if userID := base.extractUserID(ctx); userID != "" {
		traceCtx.UserID = userID
	}
	if apiKey := base.extractAPIKey(ctx); apiKey != "" {
		// Use correlation ID as session ID (can be customized)
		traceCtx.SessionID = correlationID
	}

	// Set environment and release from environment variables or defaults
	traceCtx.Environment = "development"
	if env := os.Getenv("DEPLOYMENT_ENV"); env != "" {
		traceCtx.Environment = env
	}
	if release := os.Getenv("APP_VERSION"); release != "" {
		traceCtx.Release = release
	}

	ctx = telemetry.WithTraceContext(ctx, traceCtx)

	startTime := time.Now()

	// Inject sticky key from gRPC metadata if configured
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		ctx = base.withKeySourceFromMetadata(ctx, md)
	}
	// pick model: request overrides; else select via LB/defaults
	model := req.GetModel()
	if model == "" {
		model = base.selectOmittedModel(ctx)
		if model == "" {
			err := connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("no default model configured - please specify a model in the request or configure a default provider"))
			span.RecordError(err)
			span.SetStatus(codes.Error, "no default model configured")
			return err
		}
	}

	// Add model to span
	span.SetAttributes(
		attribute.String("model.requested", model),
	)

	// Build normalized request with tracing
	normStart := time.Now()
	ctx, normSpan := telemetry.StartRequestNormalizationSpan(ctx)
	norm := toGatewayRequest(req)
	norm.Model = model

	// Apply sampling params: database/config settings always take precedence if set
	configSampling := base.samplingForModel(norm.Model)
	configApplied := false
	if configSampling.Temperature != 0 {
		norm.Sampling.Temperature = configSampling.Temperature
		configApplied = true
	}
	if configSampling.TopP != 0 {
		norm.Sampling.TopP = configSampling.TopP
		configApplied = true
	}
	if configSampling.MaxTokens != 0 {
		norm.Sampling.MaxTokens = configSampling.MaxTokens
		configApplied = true
	}
	if configSampling.MaxCompletionTokens != 0 {
		norm.Sampling.MaxCompletionTokens = int(configSampling.MaxCompletionTokens)
		configApplied = true
	}
	if len(configSampling.Stop) > 0 {
		norm.Sampling.Stop = configSampling.Stop
		configApplied = true
	}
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
		normSpan.End()
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("streaming is disabled by server policy"))
	}
	norm.Stream = wantStream
	// Server-side gate: if streaming requested but disabled by policy, reject
	if norm.Stream && base.feat != nil && !base.feat.Gateway.EnableStreaming {
		normSpan.End()
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("streaming is disabled by server policy"))
	}
	if len(norm.Messages) == 0 {
		normSpan.End()
		return connect.NewError(connect.CodeInvalidArgument, errors.New("messages must contain at least 1 message"))
	}

	// Use centralized attribute setters
	// Analyze messages for rich metadata
	msgMetadata := attrs.AnalyzeMessages(norm.Messages)

	// Set request metadata
	attrs.SetRequestMetadata(normSpan, len(norm.Messages), norm.Stream, norm.Sampling)

	// Set message structure metadata
	attrs.SetMessageStructure(normSpan, msgMetadata)

	// Set business context
	userID := base.extractUserID(ctx)
	apiKeyHash := chat.HashAPIKey(base.extractAPIKey(ctx))
	tenantID := "" // TODO: Extract tenant ID if available
	attrs.SetBusinessContext(normSpan, userID, apiKeyHash, tenantID)

	// Set normalization metadata
	normDuration := time.Since(normStart).Milliseconds()
	attrs.SetNormalizationMetadata(normSpan, normDuration, configApplied)

	// Capture input at trace level (root span)
	attrs.SetTraceInput(span, norm.Messages)

	// Update trace context with model parameters
	traceCtx = telemetry.GetTraceContext(ctx)
	traceCtx.ModelParameters = map[string]interface{}{
		"temperature":           norm.Sampling.Temperature,
		"top_p":                 norm.Sampling.TopP,
		"max_tokens":            norm.Sampling.MaxTokens,
		"max_completion_tokens": norm.Sampling.MaxCompletionTokens,
		"stop":                  norm.Sampling.Stop,
	}
	ctx = telemetry.WithTraceContext(ctx, traceCtx)

	normSpan.End()

	// Validate model exists BEFORE dispatching command with tracing
	// This prevents session.started events for model-not-found errors
	if base.router != nil {
		resolveStart := time.Now()
		ctx, resolveSpan := telemetry.StartModelResolutionSpan(ctx, model)
		provider, actualModel, err := base.router.ResolveWithContext(ctx, model)
		resolveDuration := time.Since(resolveStart).Milliseconds()

		if err != nil {
			resolveSpan.RecordError(err)
			resolveSpan.SetStatus(codes.Error, "model not found")
			resolveSpan.End()

			// Model not found - emit session.error AND model.not_found events
			userID := base.extractUserID(ctx)
			apiKeyHash := chat.HashAPIKey(base.extractAPIKey(ctx))
			sessionID := correlationID // Use correlation ID as session ID for failed requests

			// Emit session.error event for complete audit trail
			base.emitSessionErrorEvent(ctx, sessionID, model, "model_not_found", err.Error(), userID, apiKeyHash, correlationID, "ChatCompletion")

			// Also emit model.not_found event for specific model tracking
			base.emitModelNotFoundEvent(ctx, model, userID, apiKeyHash, correlationID)

			return connect.NewError(connect.CodeNotFound, err)
		}

		// Use centralized setter for model resolution
		fallbackSteps := base.fallbackPlan(ctx)
		attrs.SetModelResolution(
			resolveSpan,
			model,                  // requested
			provider.Name(),        // provider
			actualModel.ModelName,  // resolved
			"direct",               // strategy
			resolveDuration,        // durationMs
			true,                   // routerEnabled
			len(fallbackSteps) > 0, // fallbackAvailable
		)

		resolveSpan.SetStatus(codes.Ok, "model resolved")
		resolveSpan.End()
	}

	// Execute CQRS command for chat completion asynchronously (after validation, before processing)
	// This ensures session.started events only fire for valid requests that will be processed
	// Run in goroutine to avoid blocking the request path with database writes
	go func() {
		// Use background context to ensure command completes even if request is canceled
		bgCtx := correlation.WithCorrelationID(context.Background(), correlationID)
		if err := base.executeChatCommandWithModel(bgCtx, req, model, correlationID); err != nil {
			logger.WithCategory(logger.CategoryOperational).SetFields("correlation_id", correlationID, "error", err.Error()).Warn("failed to execute CQRS chat command")
		}
	}()

	// Operational logging (bridges to OTEL automatically via logger)
	// userID and apiKeyHash already extracted earlier for span attributes
	logger.WithFields(
		"correlation_id", correlationID,
		"model", model,
		"user_id", userID,
		"api_key_hash", apiKeyHash,
		"stream", norm.Stream,
		"message_count", len(norm.Messages),
	).Info("chat completion request processing")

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
							"correlation_id", correlationID,
							"requested_model", model,
							"actual_model", alias,
							"user_id", userID,
							"api_key_hash", apiKeyHash,
						).Info("chat completion succeeded")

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
						logger.WithCategory(logger.CategoryOperational).SetFields("alias", alias, "error", err.Error()).Info("gateway: stream auth error, attempting key rotation")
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
							logger.WithCategory(logger.CategoryOperational).SetFields("alias", alias, "rotation_attempt", keyRotation+1).Info("gateway: stream retrying with rotated key")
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
								logger.WithCategory(logger.CategoryOperational).SetFields("alias", alias, "rotation_attempt", keyRotation+1).Info("gateway: stream success after key rotation")
								return nil
							}

							if !retrypolicy.IsAuthenticationError(err) {
								break // Different error, stop rotating
							}
							logger.WithCategory(logger.CategoryOperational).SetFields("alias", alias, "rotation_attempt", keyRotation+1).Info("gateway: stream key rotation failed")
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

	requestedModel := model // Store for fallback tracking
	resp, err := gw.HandleChat(ctx, base.router, norm)
	if err == nil {
		// Success - process response with tracing
		respStart := time.Now()
		_, respSpan := telemetry.StartResponseProcessingSpan(ctx)

		latencyMs := time.Since(startTime).Milliseconds()
		span.SetAttributes(
			attribute.String("model.served", resp.Model),
			attribute.String("provider", telemetry.GetProviderForModel(resp.Model)),
			attribute.Int64("latency_ms", latencyMs),
			attribute.Bool("fallback.triggered", false),
		)

		// Record token usage if available
		if resp.Usage.PromptTokens > 0 || resp.Usage.CompletionTokens > 0 {
			// Record token usage on response processing span
			attrs.SetLLMTokens(respSpan,
				int64(resp.Usage.PromptTokens),
				int64(resp.Usage.CompletionTokens),
				int64(resp.Usage.TotalTokens),
			)
		}

		// Use centralized setter for response processing
		respMetadata := attrs.AnalyzeResponse(resp)
		respDuration := time.Since(respStart).Milliseconds()
		attrs.SetResponseProcessing(respSpan, resp.Model, resp.ID, respMetadata, respDuration)

		respSpan.SetStatus(codes.Ok, "response processed")
		respSpan.End()

		// Capture output at trace level (root span)
		attrs.SetTraceOutput(span, resp.Choices)

		span.SetStatus(codes.Ok, "success")
		return send(toProtoResponse(resp))
	}

	// Check if this is a model not found error - these should NOT trigger fallback
	// Model not found means configuration issue, not a transient error
	// NOTE: With early validation (line 95), this should rarely be reached for model-not-found
	// but serves as a safety net for edge cases
	if gw.IsNonRetriableError(err) {
		logger.WithFields(
			"model", model,
			"error", err.Error(),
			"correlation_id", correlationID,
		).Error("gateway: non-retriable error - failing fast without fallback")

		// Only emit model.not_found event if it's actually a model-not-found error
		// (not other non-retriable errors like malformed requests)
		if gw.IsModelNotFoundError(err) {
			userID := base.extractUserID(ctx)
			apiKeyHash := chat.HashAPIKey(base.extractAPIKey(ctx))
			base.emitModelNotFoundEvent(ctx, model, userID, apiKeyHash, correlationID)
		}

		// Record error on span
		telemetry.RecordError(span, err)
		span.SetStatus(codes.Error, "non-retriable error")

		return connect.NewError(connect.CodeNotFound, err)
	}

	// If auth error, attempt key rotation before provider fallback
	if retrypolicy.IsAuthenticationError(err) {
		logger.WithCategory(logger.CategoryOperational).SetFields("model", model, "error", err.Error()).Info("gateway: authentication error detected, attempting key rotation")

		// Try rotating through all available keys for this provider
		maxKeyRotations := 10 // Prevent infinite loop
		for keyRotation := 0; keyRotation < maxKeyRotations; keyRotation++ {
			rotated, currentKeyID := base.attemptKeyRotation(ctx, model)
			if !rotated {
				logger.WithCategory(logger.CategoryOperational).Info("gateway: no more keys available for rotation, proceeding to provider fallback")
				break
			}

			// Mark the current key as failed
			if currentKeyID != "" {
				base.markFailedKey(currentKeyID)
			}

			// Retry with rotated provider
			logger.WithCategory(logger.CategoryOperational).SetFields("model", model, "rotation_attempt", keyRotation+1).Info("gateway: retrying with rotated key")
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
				logger.WithCategory(logger.CategoryOperational).SetFields("model", model, "error", err.Error()).Info("gateway: non-auth error after key rotation")
				break // Different error type, proceed to fallback
			}

			logger.WithCategory(logger.CategoryOperational).SetFields("model", model, "rotation_attempt", keyRotation+1, "error", err.Error()).Info("gateway: key rotation attempt failed")
		}
	}

	// Build fallback plan (supports priority, round_robin, parallel)
	plan := base.fallbackPlan(ctx)
	fallbackAttempts := int32(0)
	fallbackStartTime := time.Now()

	// Mark that fallback was triggered
	span.SetAttributes(attribute.Bool("fallback.triggered", true))
	span.AddEvent("fallback.started", trace.WithAttributes(attribute.String("reason", "primary model failed")))

	// User info already extracted earlier for OTEL logging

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
			cfg := telemetry.GetGlobalTracingConfig()
			for i, alias := range step.Aliases {
				al := alias
				attemptNum := int(fallbackAttempts) + i + 1
				go func(attemptIdx int) {
					r := norm
					r.Model = al

					// Create fallback span for this parallel attempt if tracing is enabled
					var fallbackCtx context.Context = tx
					var fallbackSpan trace.Span
					if cfg != nil && cfg.TraceFallbacks {
						fallbackCtx, fallbackSpan = telemetry.StartFallbackSpan(tx, attemptIdx, step.Name+" (parallel)",
							telemetry.WithRequestID(correlationID),
							telemetry.WithModel(al))
						defer fallbackSpan.End()
					}

					if rr, e := gw.HandleChat(fallbackCtx, base.router, r); e == nil {
						if fallbackSpan != nil {
							fallbackSpan.SetStatus(codes.Ok, "parallel fallback succeeded")
						}
						select {
						case resCh <- rr:
						default:
						}
					} else {
						if fallbackSpan != nil {
							telemetry.RecordError(fallbackSpan, e)
						}
						errCh <- e
					}
				}(attemptNum)
			}
			select {
			case rr := <-resCh:
				cancel()
				fallbackAttempts++
				durationMs := time.Since(fallbackStartTime).Milliseconds()
				logger.WithFields(
					"requested_model", requestedModel,
					"fallback_model", rr.Model,
					"fallback_reason", step.Name,
					"attempts", fallbackAttempts,
					"correlation_id", correlationID,
				).Warn("gateway: fallback succeeded (parallel strategy)")

				// Emit fallback succeeded event
				base.emitFallbackSucceededEvent(ctx, requestedModel, rr.Model, step.Name, fallbackAttempts, userID, apiKeyHash, correlationID, durationMs)

				// Record fallback success on main span
				span.SetAttributes(
					attribute.String("model.served", rr.Model),
					attribute.String("provider", telemetry.GetProviderForModel(rr.Model)),
					attribute.Int("fallback.attempts", int(fallbackAttempts)),
				)
				span.SetStatus(codes.Ok, "fallback succeeded")

				return send(attachFallbackInfo(toProtoResponse(rr), requestedModel, rr.Model, step.Name, fallbackAttempts))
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

				// Create fallback span if tracing is enabled
				cfg := telemetry.GetGlobalTracingConfig()
				var fallbackSpan trace.Span
				if cfg != nil && cfg.TraceFallbacks {
					tx, fallbackSpan = telemetry.StartFallbackSpan(tx, int(fallbackAttempts)+1, step.Name,
						telemetry.WithRequestID(correlationID),
						telemetry.WithModel(alias))
					defer fallbackSpan.End()
				}

				if rr, e := gw.HandleChat(tx, base.router, r); e == nil {
					if cancel != nil {
						cancel()
					}
					elapsed := time.Since(start)
					fallbackAttempts++
					durationMs := time.Since(fallbackStartTime).Milliseconds()
					logger.WithFields(
						"metric", "gateway_unary_success_latency_ms",
						"requested_model", requestedModel,
						"fallback_model", alias,
						"fallback_reason", step.Name,
						"alias", alias,
						"attempt", a,
						"elapsed_ms", elapsed.Milliseconds(),
						"correlation_id", correlationID,
					).Warn("gateway: fallback succeeded (priority/round_robin strategy)")

					// Emit fallback succeeded event
					base.emitFallbackSucceededEvent(ctx, requestedModel, rr.Model, step.Name, fallbackAttempts, userID, apiKeyHash, correlationID, durationMs)

					// Record fallback success on fallback span if it exists
					if fallbackSpan != nil {
						fallbackSpan.SetStatus(codes.Ok, "fallback succeeded")
					}

					// Record fallback success on main span
					span.SetAttributes(
						attribute.String("model.served", rr.Model),
						attribute.String("provider", telemetry.GetProviderForModel(rr.Model)),
						attribute.Int("fallback.attempts", int(fallbackAttempts)),
						attribute.Int64("latency_ms", elapsed.Milliseconds()),
					)
					span.SetStatus(codes.Ok, "fallback succeeded")

					return send(attachFallbackInfo(toProtoResponse(rr), requestedModel, rr.Model, step.Name, fallbackAttempts))
				} else {
					last = e
					if cancel != nil {
						cancel()
					}
					elapsed := time.Since(start)

					// Record error on fallback span if it exists
					if fallbackSpan != nil {
						telemetry.RecordError(fallbackSpan, e)
					}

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
	// All fallback attempts exhausted - emit failure event
	if fallbackAttempts > 0 {
		lastError := "all fallback models exhausted"
		if err != nil {
			lastError = err.Error()
		}
		base.emitFallbackFailedEvent(ctx, requestedModel, "fallback_exhausted", fallbackAttempts, userID, apiKeyHash, correlationID, lastError)
		logger.WithFields(
			"requested_model", requestedModel,
			"attempts", fallbackAttempts,
			"correlation_id", correlationID,
		).Error("gateway: all fallback attempts failed")

		// Record fallback failure on span
		span.SetAttributes(
			attribute.Int("fallback.attempts", int(fallbackAttempts)),
		)
	}

	// Record final error on span
	if err != nil {
		telemetry.RecordError(span, err)
		span.SetStatus(codes.Error, "request failed")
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

	// Extract correlation ID
	correlationID := correlation.GetCorrelationID(ctx)

	// Start distributed trace span for embedding request
	ctx, span := telemetry.StartEmbeddingSpan(ctx, req.GetModel(), len(req.GetInput()),
		telemetry.WithRequestID(correlationID),
	)
	defer span.End()

	startTime := time.Now()

	model := req.GetModel()
	if model == "" {
		model = base.selectOmittedModel(ctx)
		if model == "" {
			err := connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("no default model configured - please specify a model in the request or configure a default provider"))
			span.RecordError(err)
			span.SetStatus(codes.Error, "no default model configured")
			return err
		}
	}

	// Add model to span
	span.SetAttributes(
		attribute.String("llm.request.model", model),
	)

	// Primary
	norm := gw.EmbeddingsRequest{Model: model, Input: req.GetInput()}
	resp, err := gw.HandleEmbeddings(ctx, base.router, norm)
	if err == nil {
		// Record success metrics
		latencyMs := time.Since(startTime).Milliseconds()
		span.SetAttributes(
			attribute.Int("llm.embeddings.dimension", len(resp.Embedding)),
			attribute.Int64("latency_ms", latencyMs),
		)
		span.SetStatus(codes.Ok, "success")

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

				// Record fallback success
				latencyMs := time.Since(startTime).Milliseconds()
				span.SetAttributes(
					attribute.Bool("fallback.triggered", true),
					attribute.Int("llm.embeddings.dimension", len(rr.Embedding)),
					attribute.Int64("latency_ms", latencyMs),
				)
				span.SetStatus(codes.Ok, "fallback succeeded")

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
				// Record fallback success
				latencyMs := time.Since(startTime).Milliseconds()
				span.SetAttributes(
					attribute.Bool("fallback.triggered", true),
					attribute.String("fallback.model", alias),
					attribute.Int("llm.embeddings.dimension", len(rr.Embedding)),
					attribute.Int64("latency_ms", latencyMs),
				)
				span.SetStatus(codes.Ok, "fallback succeeded")

				emb := make([]float32, len(rr.Embedding))
				for i, v := range rr.Embedding {
					emb[i] = float32(v)
				}
				return send(&gatewaypb.EmbeddingsResponse{Embedding: emb})
			}
		}
	}

	// Record final error (err is guaranteed to be non-nil here)
	telemetry.RecordError(span, err)

	return err
}
