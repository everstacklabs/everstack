package logging

import (
	"context"
	"encoding/json"
	"time"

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
	start := time.Now()
	cid := correlation.GetCorrelationID(ctx)
	providerName := m.provider.Name()

	// Log embedding request issued
	logger.WithCategory(logger.CategoryOperational).
		WithLogEvent(logger.EventProviderRequestIssued).
		SetFields(
			"provider", providerName,
			"model", req.Model,
			"input_count", len(req.Input),
			"command_type", "Embeddings",
			"correlation_id", cid,
		).Info("provider embedding request issued")

	// Call the actual provider
	resp, err := m.provider.Embed(ctx, req)
	latencyMs := time.Since(start).Milliseconds()

	if err != nil {
		logger.WithCategory(logger.CategoryOperational).
			WithLogEvent(logger.EventProviderError).
			SetFields(
				"provider", providerName,
				"error", err.Error(),
				"correlation_id", cid,
				"latency_ms", latencyMs,
			).Error("provider embedding request failed")

		return gw.EmbeddingsResponse{}, err
	}

	// Log embedding response received
	logger.WithCategory(logger.CategoryOperational).
		WithLogEvent(logger.EventProviderResponseReceived).
		SetFields(
			"provider", providerName,
			"correlation_id", cid,
			"command_type", "Embeddings",
			"latency_ms", latencyMs,
			"dimension", len(resp.Embedding),
		).Info("provider embedding response received")

	return resp, nil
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
