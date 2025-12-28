package logging

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"time"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/correlation"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// LoggingMiddleware wraps a provider with structured logging
type LoggingMiddleware struct {
	provider  gw.Provider
	extractor MetadataExtractor
}

// NewMiddleware creates a new logging middleware wrapper
func NewMiddleware(provider gw.Provider, extractor MetadataExtractor) gw.Provider {
	return &LoggingMiddleware{
		provider:  provider,
		extractor: extractor,
	}
}

// Name returns the wrapped provider's name
func (m *LoggingMiddleware) Name() string {
	return m.provider.Name()
}

// SupportsModel delegates to the wrapped provider
func (m *LoggingMiddleware) SupportsModel(model string) bool {
	return m.provider.SupportsModel(model)
}

// Chat wraps the provider's Chat method with structured logging
func (m *LoggingMiddleware) Chat(ctx context.Context, req gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	start := time.Now()
	cid := correlation.GetCorrelationID(ctx)
	providerName := m.provider.Name()

	// Determine endpoint (provider-specific)
	endpoint := m.getEndpoint(providerName, req.Model)

	// Extract user input for logging
	userInput := extractUserInput(req)

	// Log provider request issued with user input
	requestPayload := m.buildRequestPayload(providerName, req.Model, endpoint, userInput, cid)

	logger.WithCategory(logger.CategoryOperational).
		WithLogEvent(logger.EventProviderRequestIssued).
		WithPayload(requestPayload).
		SetFields(
			"provider", providerName,
			"endpoint", endpoint,
			"model", req.Model,
			"stream", false,
			"command_type", "ChatCompletion",
			"correlation_id", cid,
		).Info("provider request issued")

	// Call the actual provider
	resp, err := m.provider.Chat(ctx, req)
	latencyMs := time.Since(start).Milliseconds()

	if err != nil {
		// Log provider error with full error details
		errPayload := m.buildErrorPayload(providerName, req.Model, endpoint, userInput, err, cid, latencyMs)

		logger.WithCategory(logger.CategoryOperational).
			WithLogEvent(logger.EventProviderError).
			WithPayload(errPayload).
			SetFields(
				"provider", providerName,
				"error", err.Error(),
				"correlation_id", cid,
				"latency_ms", latencyMs,
			).Error("provider request failed")

		return gw.ChatCompletionResponse{}, err
	}

	// Extract metadata from response
	metadata := m.extractor.ExtractFromResponse(resp)

	// Log provider response received
	responsePayload := m.buildResponsePayload(providerName, metadata, cid, latencyMs)

	logger.WithCategory(logger.CategoryOperational).
		WithLogEvent(logger.EventProviderResponseReceived).
		WithPayload(responsePayload).
		SetFields(
			"provider", providerName,
			"correlation_id", cid,
			"command_type", "ChatCompletion",
			"latency_ms", latencyMs,
			"prompt_tokens", metadata.PromptTokens,
			"completion_tokens", metadata.CompletionTokens,
		).Info("provider response received")

	return resp, nil
}

// ChatStream wraps the provider's ChatStream method with structured logging
func (m *LoggingMiddleware) ChatStream(ctx context.Context, req gw.ChatCompletionRequest, onChunk func(gw.ChatResponseChunk) error) error {
	start := time.Now()
	cid := correlation.GetCorrelationID(ctx)
	providerName := m.provider.Name()

	// Determine endpoint
	endpoint := m.getEndpoint(providerName, req.Model)

	// Extract user input for logging
	userInput := extractUserInput(req)

	// Log provider request issued with user input
	requestPayload := m.buildRequestPayload(providerName, req.Model, endpoint, userInput, cid)

	logger.WithCategory(logger.CategoryOperational).
		WithLogEvent(logger.EventProviderRequestIssued).
		WithPayload(requestPayload).
		SetFields(
			"provider", providerName,
			"endpoint", endpoint,
			"model", req.Model,
			"stream", true,
			"command_type", "ChatCompletion",
			"correlation_id", cid,
		).Info("provider stream request issued")

	// Track streaming metadata and accumulate text
	var streamMeta StreamMetadata
	chunkCount := 0
	var fullResponseText string

	// Wrap the chunk callback to capture metadata and accumulate text
	wrappedCallback := func(chunk gw.ChatResponseChunk) error {
		if chunkCount == 0 {
			streamMeta = m.extractor.ExtractFromStreamChunk(chunk)
		}
		chunkCount++

		// Accumulate text from all chunks
		if len(chunk.Choices) > 0 {
			for _, content := range chunk.Choices[0].Delta.Content {
				if content.Type == "text" && content.Text != nil {
					fullResponseText += *content.Text
				}
			}

			// Update finish reason from chunks
			if chunk.Choices[0].FinishReason != "" {
				streamMeta.FinishReason = chunk.Choices[0].FinishReason
			}
		}

		// Update usage if present (typically in final chunk)
		if chunk.Usage != nil {
			streamMeta.PromptTokens = chunk.Usage.PromptTokens
			streamMeta.CompletionTokens = chunk.Usage.CompletionTokens
			streamMeta.TotalTokens = chunk.Usage.TotalTokens
		}

		return onChunk(chunk)
	}

	// Call the actual provider stream
	err := m.provider.ChatStream(ctx, req, wrappedCallback)
	latencyMs := time.Since(start).Milliseconds()

	if err != nil {
		// Log provider error with full error details
		errPayload := m.buildErrorPayload(providerName, req.Model, endpoint, userInput, err, cid, latencyMs)

		logger.WithCategory(logger.CategoryOperational).
			WithLogEvent(logger.EventProviderError).
			WithPayload(errPayload).
			SetFields(
				"provider", providerName,
				"error", err.Error(),
				"correlation_id", cid,
				"latency_ms", latencyMs,
				"chunks_received", chunkCount,
			).Error("provider stream failed")

		return err
	}

	// Log stream completion
	streamMeta.TotalChunks = chunkCount
	streamPayload := m.buildStreamResponsePayload(providerName, streamMeta, cid, latencyMs, fullResponseText)

	logger.WithCategory(logger.CategoryOperational).
		WithLogEvent(logger.EventProviderResponseReceived).
		WithPayload(streamPayload).
		SetFields(
			"provider", providerName,
			"correlation_id", cid,
			"command_type", "ChatCompletion",
			"latency_ms", latencyMs,
			"chunks_received", chunkCount,
			"stream", true,
			"prompt_tokens", streamMeta.PromptTokens,
			"completion_tokens", streamMeta.CompletionTokens,
		).Info("provider stream completed")

	return nil
}

// Embed wraps the provider's Embed method with structured logging
func (m *LoggingMiddleware) Embed(ctx context.Context, req gw.EmbeddingsRequest) (gw.EmbeddingsResponse, error) {
	// Skip logging for internal calls (like semantic cache embedding generation)
	// These should not appear in the request journey logs
	if contextkeys.IsInternalCall(ctx) {
		return m.provider.Embed(ctx, req)
	}

	start := time.Now()
	cid := correlation.GetCorrelationID(ctx)
	providerName := m.provider.Name()

	// Truncate input for logging (max 500 chars like ChatCompletion)
	inputPreview := req.Input
	if len(inputPreview) > 500 {
		inputPreview = inputPreview[:500] + "..."
	}

	// Build request payload for log extraction (same structure as Chat)
	requestPayload := m.buildEmbeddingRequestPayload(providerName, req.Model, inputPreview, cid)

	// Log embedding request with clear input message
	logger.WithCategory(logger.CategoryOperational).
		WithLogEvent(logger.EventProviderRequestIssued).
		WithPayload(requestPayload).
		SetFields(
			"correlation_id", cid,
			"provider", providerName,
			"model", req.Model,
			"command_type", "Embeddings",
			"input", inputPreview,
			"input_chars", len(req.Input),
		).Info(fmt.Sprintf("[%s] Embedding request: \"%s\"", cid, truncateForLog(inputPreview, 100)))

	// Call the actual provider
	resp, err := m.provider.Embed(ctx, req)
	latencyMs := time.Since(start).Milliseconds()

	if err != nil {
		logger.WithCategory(logger.CategoryOperational).
			WithLogEvent(logger.EventProviderError).
			SetFields(
				"correlation_id", cid,
				"provider", providerName,
				"model", req.Model,
				"input", inputPreview,
				"error", err.Error(),
				"latency_ms", latencyMs,
			).Error(fmt.Sprintf("[%s] Embedding failed: %s", cid, err.Error()))

		return gw.EmbeddingsResponse{}, err
	}

	// Calculate embedding summary for meaningful logging
	embSummary := summarizeEmbedding(resp.Embedding)

	// Get token usage if available
	promptTokens := 0
	if resp.Usage != nil {
		promptTokens = resp.Usage.PromptTokens
	}

	// Create a meaningful output description
	outputDescription := formatEmbeddingOutput(embSummary)

	// Build response payload for log extraction
	responsePayload := m.buildEmbeddingResponsePayload(providerName, resp.Model, embSummary, promptTokens, cid, latencyMs)

	// Log embedding response with meaningful output description
	logger.WithCategory(logger.CategoryOperational).
		WithLogEvent(logger.EventProviderResponseReceived).
		WithPayload(responsePayload).
		SetFields(
			"correlation_id", cid,
			"provider", providerName,
			"model", resp.Model,
			"command_type", "Embeddings",
			"latency_ms", latencyMs,
			"input", inputPreview,
			"output", outputDescription,
			"dimension", embSummary.Dimension,
			"magnitude", fmt.Sprintf("%.4f", embSummary.Magnitude),
			"normalized", embSummary.IsNormalized,
			"embedding_hash", embSummary.Hash,
			"prompt_tokens", promptTokens,
		).Info(fmt.Sprintf("[%s] Embedding complete: %s → %s (%dms)", cid, truncateForLog(inputPreview, 50), outputDescription, latencyMs))

	return resp, nil
}

// truncateForLog truncates a string for inline log messages
func truncateForLog(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

// formatEmbeddingOutput creates a human-readable description of the embedding
func formatEmbeddingOutput(summary embeddingSummary) string {
	normStatus := "unnormalized"
	if summary.IsNormalized {
		normStatus = "normalized"
	}
	return fmt.Sprintf("%d-dim vector (%s, magnitude=%.4f)", summary.Dimension, normStatus, summary.Magnitude)
}

// embeddingSummary contains meaningful metrics about an embedding vector
type embeddingSummary struct {
	Dimension    int       `json:"dimension"`
	Magnitude    float64   `json:"magnitude"`
	IsNormalized bool      `json:"is_normalized"`
	FirstValues  []float64 `json:"first_values"`
	Hash         string    `json:"hash"`
	MinValue     float64   `json:"min_value"`
	MaxValue     float64   `json:"max_value"`
	MeanValue    float64   `json:"mean_value"`
}

// summarizeEmbedding creates a meaningful summary of an embedding vector
func summarizeEmbedding(embedding []float64) embeddingSummary {
	summary := embeddingSummary{
		Dimension:   len(embedding),
		FirstValues: make([]float64, 0, 5),
	}

	if len(embedding) == 0 {
		return summary
	}

	// Calculate statistics
	var sumSquares float64
	var sum float64
	minVal := embedding[0]
	maxVal := embedding[0]

	for _, v := range embedding {
		sumSquares += v * v
		sum += v
		if v < minVal {
			minVal = v
		}
		if v > maxVal {
			maxVal = v
		}
	}

	// L2 norm (magnitude)
	summary.Magnitude = math.Sqrt(sumSquares)

	// Check if normalized (magnitude ≈ 1.0, within tolerance)
	summary.IsNormalized = math.Abs(summary.Magnitude-1.0) < 0.01

	// Statistics
	summary.MinValue = math.Round(minVal*10000) / 10000
	summary.MaxValue = math.Round(maxVal*10000) / 10000
	summary.MeanValue = math.Round((sum/float64(len(embedding)))*10000) / 10000

	// Get first 5 values
	count := 5
	if len(embedding) < count {
		count = len(embedding)
	}
	for i := 0; i < count; i++ {
		// Round to 6 decimal places for readability
		summary.FirstValues = append(summary.FirstValues, math.Round(embedding[i]*1000000)/1000000)
	}

	// Calculate SHA256 hash of embedding for cache debugging
	h := sha256.New()
	for _, v := range embedding {
		h.Write([]byte(fmt.Sprintf("%.10f", v)))
	}
	summary.Hash = hex.EncodeToString(h.Sum(nil))[:16] // First 16 chars

	return summary
}

// extractUserInput extracts the user's input text from the request
func extractUserInput(req gw.ChatCompletionRequest) string {
	var userInput string

	// Extract user input from first user message
	for _, msg := range req.Messages {
		if msg.Role == gw.RoleUser && len(msg.Content) > 0 {
			for _, content := range msg.Content {
				if content.Type == "text" && content.Text != nil {
					userInput = *content.Text
					// Truncate to reasonable length for logging
					if len(userInput) > 500 {
						userInput = userInput[:500] + "..."
					}
					break
				}
			}
			if userInput != "" {
				break
			}
		}
	}

	return userInput
}

// getEndpoint returns a reasonable endpoint string for logging
func (m *LoggingMiddleware) getEndpoint(providerName, model string) string {
	switch providerName {
	case "anthropic":
		return "https://api.anthropic.com/v1/messages"
	case "openai":
		return "https://api.openai.com/v1/chat/completions"
	case "cohere":
		return "https://api.cohere.ai/v2/chat"
	case "google":
		return "https://generativelanguage.googleapis.com/v1beta/models/" + model + ":generateContent"
	case "mistral":
		return "https://api.mistral.ai/v1/chat/completions"
	default:
		return providerName + "/chat/completions"
	}
}

// buildRequestPayload creates a structured payload for request logging
func (m *LoggingMiddleware) buildRequestPayload(providerName, model, endpoint, userInput, cid string) string {
	payloadData := map[string]interface{}{
		"provider": map[string]interface{}{
			"gateway.provider.name":     providerName,
			"gateway.provider.model":    model,
			"gateway.provider.endpoint": endpoint,
		},
		"request": map[string]interface{}{
			"user_input": userInput,
		},
		"correlation": map[string]interface{}{
			"correlation.id": cid,
		},
	}

	payloadJSON, _ := json.Marshal(payloadData)
	return string(payloadJSON)
}

// buildErrorPayload creates a structured payload for error logging
func (m *LoggingMiddleware) buildErrorPayload(providerName, model, endpoint, userInput string, err error, cid string, latencyMs int64) string {
	payloadData := map[string]interface{}{
		"provider": map[string]interface{}{
			"gateway.provider.name":       providerName,
			"gateway.provider.model":      model,
			"gateway.provider.endpoint":   endpoint,
			"gateway.provider.latency_ms": latencyMs,
		},
		"request": map[string]interface{}{
			"user_input": userInput,
		},
		"error": map[string]interface{}{
			"message": err.Error(),
			"type":    "provider_error",
		},
		"correlation": map[string]interface{}{
			"correlation.id": cid,
		},
	}

	payloadJSON, _ := json.Marshal(payloadData)
	return string(payloadJSON)
}

// buildResponsePayload creates a structured payload for response logging
func (m *LoggingMiddleware) buildResponsePayload(providerName string, metadata ProviderMetadata, cid string, latencyMs int64) string {
	payloadData := map[string]interface{}{
		"provider": map[string]interface{}{
			"gateway.provider.name":        providerName,
			"gateway.provider.response_id": metadata.ResponseID,
			"gateway.provider.latency_ms":  latencyMs,
		},
		"response": map[string]interface{}{
			"response_text": metadata.ResponseText,
			"finish_reason": metadata.FinishReason,
			"model":         metadata.Model,
		},
		"usage": map[string]interface{}{
			"input_tokens":  metadata.PromptTokens,
			"output_tokens": metadata.CompletionTokens,
			"total_tokens":  metadata.TotalTokens,
		},
		"correlation": map[string]interface{}{
			"correlation.id": cid,
		},
	}

	payloadJSON, _ := json.Marshal(payloadData)
	return string(payloadJSON)
}

// buildStreamResponsePayload creates a structured payload for stream completion logging
func (m *LoggingMiddleware) buildStreamResponsePayload(providerName string, metadata StreamMetadata, cid string, latencyMs int64, responseText string) string {
	payloadData := map[string]interface{}{
		"provider": map[string]interface{}{
			"gateway.provider.name":        providerName,
			"gateway.provider.response_id": metadata.ResponseID,
			"gateway.provider.latency_ms":  latencyMs,
		},
		"response": map[string]interface{}{
			"response_text":    responseText,
			"chatbot_output":   responseText, // Alias for compatibility
			"first_chunk_text": metadata.FirstChunkText,
			"finish_reason":    metadata.FinishReason,
			"model":            metadata.Model,
			"chunks_received":  metadata.TotalChunks,
		},
		"usage": map[string]interface{}{
			"input_tokens":  metadata.PromptTokens,
			"output_tokens": metadata.CompletionTokens,
			"total_tokens":  metadata.TotalTokens,
		},
		"correlation": map[string]interface{}{
			"correlation.id": cid,
		},
	}

	payloadJSON, _ := json.Marshal(payloadData)
	return string(payloadJSON)
}

// buildEmbeddingRequestPayload creates a structured payload for embedding request logging
func (m *LoggingMiddleware) buildEmbeddingRequestPayload(providerName, model, inputText, cid string) string {
	payloadData := map[string]interface{}{
		"provider": map[string]interface{}{
			"gateway.provider.name":  providerName,
			"gateway.provider.model": model,
		},
		"request": map[string]interface{}{
			"user_input":           inputText,
			"gateway.request.type": "embedding",
			"model":                model,
		},
		"correlation": map[string]interface{}{
			"correlation.id": cid,
		},
	}

	payloadJSON, _ := json.Marshal(payloadData)
	return string(payloadJSON)
}

// buildEmbeddingResponsePayload creates a structured payload for embedding response logging
func (m *LoggingMiddleware) buildEmbeddingResponsePayload(providerName, model string, summary embeddingSummary, promptTokens int, cid string, latencyMs int64) string {
	// Create a human-readable output description instead of raw float array
	outputDescription := formatEmbeddingOutput(summary)

	payloadData := map[string]interface{}{
		"provider": map[string]interface{}{
			"gateway.provider.name":       providerName,
			"gateway.provider.model":      model,
			"gateway.provider.latency_ms": latencyMs,
		},
		"response": map[string]interface{}{
			// Human-readable output for display
			"response_text":    outputDescription,
			"embedding_output": outputDescription,
			// Embedding metadata
			"dimension":     summary.Dimension,
			"magnitude":     fmt.Sprintf("%.4f", summary.Magnitude),
			"is_normalized": summary.IsNormalized,
			"hash":          summary.Hash,
			// Statistics
			"min_value":  summary.MinValue,
			"max_value":  summary.MaxValue,
			"mean_value": summary.MeanValue,
		},
		"usage": map[string]interface{}{
			"input_tokens": promptTokens,
			"total_tokens": promptTokens,
		},
		"correlation": map[string]interface{}{
			"correlation.id": cid,
		},
	}

	payloadJSON, _ := json.Marshal(payloadData)
	return string(payloadJSON)
}
