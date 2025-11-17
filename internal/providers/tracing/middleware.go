package tracing

import (
	"context"
	"time"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/services/catalog"
	"github.com/everstacklabs/everstack/internal/telemetry"
	"github.com/everstacklabs/everstack/internal/telemetry/cost"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
)

// TracingMiddleware wraps a provider with distributed tracing
type TracingMiddleware struct {
	provider       gw.Provider
	costCalculator *cost.Calculator
}

// SetCostCalculator sets the cost calculator for the middleware
func (m *TracingMiddleware) SetCostCalculator(calc *cost.Calculator) {
	m.costCalculator = calc
}

// NewMiddleware creates a new tracing middleware wrapper
func NewMiddleware(provider gw.Provider) gw.Provider {
	return &TracingMiddleware{
		provider: provider,
	}
}

// NewMiddlewareWithCatalog creates middleware with cost calculation support
func NewMiddlewareWithCatalog(provider gw.Provider, catalogCache *catalog.Cache) gw.Provider {
	return &TracingMiddleware{
		provider:       provider,
		costCalculator: cost.NewCalculator(catalogCache),
	}
}

// Name returns the wrapped provider's name
func (m *TracingMiddleware) Name() string {
	return m.provider.Name()
}

// SupportsModel delegates to the wrapped provider
func (m *TracingMiddleware) SupportsModel(model string) bool {
	return m.provider.SupportsModel(model)
}

// Chat wraps the provider's Chat method with tracing
func (m *TracingMiddleware) Chat(ctx context.Context, req gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	// Check if provider tracing is enabled
	config := telemetry.GetGlobalTracingConfig()
	if config == nil || !config.TraceProviderCalls {
		// Tracing disabled, call provider directly
		return m.provider.Chat(ctx, req)
	}

	// Start child span for provider call
	ctx, span := telemetry.StartProviderSpan(ctx, m.provider.Name(), req.Model)
	defer span.End()

	// Add step number from trace context
	traceCtx := telemetry.GetTraceContext(ctx)
	if traceCtx != nil {
		stepNum := traceCtx.NextStep()
		telemetry.SetStepNumber(span, stepNum)
	}

	// Add node name (provider name for now, will be workflow node later)
	telemetry.SetNodeName(span, m.provider.Name())

	// Capture request details with payload
	span.SetAttributes(
		attribute.String("llm.request.model", req.Model),
		attribute.Int("llm.request.message_count", len(req.Messages)),
		attribute.Bool("llm.request.stream", req.Stream),
	)

	// Serialize and store request messages (truncate if too large)
	messagesJSON := telemetry.SerializeAndTruncate(req.Messages, 10*1024)
	if messagesJSON != "" {
		span.SetAttributes(attribute.String("llm.request.messages", messagesJSON))
	}

	// Capture model parameters from request
	if req.Sampling.Temperature != 0 || req.Sampling.TopP != 0 || req.Sampling.MaxTokens != 0 {
		paramsJSON := telemetry.SerializeToJSON(map[string]interface{}{
			"temperature": req.Sampling.Temperature,
			"top_p":       req.Sampling.TopP,
			"max_tokens":  req.Sampling.MaxTokens,
			"stop":        req.Sampling.Stop,
		})
		if paramsJSON != "" {
			span.SetAttributes(attribute.String("llm.request.model_parameters", paramsJSON))
		}
	}

	// Call actual provider
	start := time.Now()
	resp, err := m.provider.Chat(ctx, req)
	latencyMs := time.Since(start).Milliseconds()

	// Record response metrics
	if err != nil {
		telemetry.RecordError(span, err)
		telemetry.SetObservationLevel(span, telemetry.ObservationLevelError)
		return gw.ChatCompletionResponse{}, err
	}

	// Record success metrics
	span.SetAttributes(
		attribute.String("llm.response.model", resp.Model),
		attribute.String("llm.response.id", resp.ID),
	)

	// Serialize and store response choices
	choicesJSON := telemetry.SerializeAndTruncate(resp.Choices, 10*1024)
	if choicesJSON != "" {
		span.SetAttributes(attribute.String("llm.response.choices", choicesJSON))
	}

	// Capture finish reason from first choice
	if len(resp.Choices) > 0 {
		span.SetAttributes(attribute.String("llm.response.finish_reason", resp.Choices[0].FinishReason))
	}

	// Record token usage and costs
	if resp.Usage.PromptTokens > 0 || resp.Usage.CompletionTokens > 0 {
		// Calculate costs if calculator is available
		if m.costCalculator != nil {
			breakdown := m.costCalculator.Calculate(
				m.provider.Name(),
				resp.Model,
				int64(resp.Usage.PromptTokens),
				int64(resp.Usage.CompletionTokens),
			)

			telemetry.RecordLLMMetricsWithCost(span,
				int64(resp.Usage.PromptTokens),
				int64(resp.Usage.CompletionTokens),
				breakdown.InputCost,
				breakdown.OutputCost,
				breakdown.TotalCost,
				latencyMs,
			)
		} else {
			// Fallback to old method without cost breakdown
			telemetry.RecordLLMMetrics(span,
				int64(resp.Usage.PromptTokens),
				int64(resp.Usage.CompletionTokens),
				0.0,
				latencyMs,
			)
		}
	}

	span.SetStatus(codes.Ok, "success")
	return resp, nil
}

// ChatStream wraps the provider's ChatStream method with tracing
func (m *TracingMiddleware) ChatStream(ctx context.Context, req gw.ChatCompletionRequest, onChunk func(gw.ChatResponseChunk) error) error {
	// Check if provider tracing is enabled
	config := telemetry.GetGlobalTracingConfig()
	if config == nil || !config.TraceProviderCalls {
		// Tracing disabled, call provider directly
		return m.provider.ChatStream(ctx, req, onChunk)
	}

	// Start child span for provider stream call
	ctx, span := telemetry.StartProviderSpan(ctx, m.provider.Name(), req.Model)
	defer span.End()

	// Add step number and node name
	traceCtx := telemetry.GetTraceContext(ctx)
	if traceCtx != nil {
		stepNum := traceCtx.NextStep()
		telemetry.SetStepNumber(span, stepNum)
	}
	telemetry.SetNodeName(span, m.provider.Name())

	// Add request attributes
	span.SetAttributes(
		attribute.String("llm.request.model", req.Model),
		attribute.Int("llm.request.message_count", len(req.Messages)),
		attribute.Bool("llm.request.stream", true),
	)

	// Track streaming metrics
	start := time.Now()
	chunkCount := 0
	var firstChunkTime time.Time

	// Wrap callback to track chunks
	wrappedCallback := func(chunk gw.ChatResponseChunk) error {
		if chunkCount == 0 {
			firstChunkTime = time.Now()
		}
		chunkCount++

		// Optionally trace individual chunks if detailed mode
		if config.TraceStreamChunks {
			_, chunkSpan := telemetry.StartStreamChunkSpan(ctx, chunkCount-1)
			chunkSpan.SetAttributes(
				attribute.Int("llm.stream.chunk_index", chunkCount-1),
			)
			chunkSpan.End()
		}

		return onChunk(chunk)
	}

	// Call actual provider stream
	err := m.provider.ChatStream(ctx, req, wrappedCallback)
	totalLatencyMs := time.Since(start).Milliseconds()

	// Record streaming metrics
	if chunkCount > 0 {
		firstChunkLatencyMs := firstChunkTime.Sub(start).Milliseconds()
		telemetry.RecordStreamingMetrics(span, chunkCount, firstChunkLatencyMs, totalLatencyMs)
	}

	if err != nil {
		telemetry.RecordError(span, err)
		return err
	}

	span.SetStatus(codes.Ok, "success")
	return nil
}

// Embed wraps the provider's Embed method with tracing
func (m *TracingMiddleware) Embed(ctx context.Context, req gw.EmbeddingsRequest) (gw.EmbeddingsResponse, error) {
	// Check if provider tracing is enabled
	config := telemetry.GetGlobalTracingConfig()
	if config == nil || !config.TraceProviderCalls {
		// Tracing disabled, call provider directly
		return m.provider.Embed(ctx, req)
	}

	// Start child span for provider embedding call
	ctx, span := telemetry.StartProviderSpan(ctx, m.provider.Name(), req.Model)
	defer span.End()

	// Add step number and node name
	traceCtx := telemetry.GetTraceContext(ctx)
	if traceCtx != nil {
		stepNum := traceCtx.NextStep()
		telemetry.SetStepNumber(span, stepNum)
	}
	telemetry.SetNodeName(span, m.provider.Name())

	// Add request attributes
	span.SetAttributes(
		attribute.String("llm.operation", "embeddings"),
		attribute.String("llm.request.model", req.Model),
		attribute.Int("llm.embeddings.input_count", len(req.Input)),
	)

	// Call actual provider
	start := time.Now()
	resp, err := m.provider.Embed(ctx, req)
	latencyMs := time.Since(start).Milliseconds()

	if err != nil {
		telemetry.RecordError(span, err)
		return gw.EmbeddingsResponse{}, err
	}

	// Record success metrics
	span.SetAttributes(
		attribute.Int("llm.embeddings.dimension", len(resp.Embedding)),
		attribute.Int64("latency_ms", latencyMs),
	)

	span.SetStatus(codes.Ok, "success")
	return resp, nil
}
