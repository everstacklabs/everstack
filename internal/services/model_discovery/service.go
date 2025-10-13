package model_discovery

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// DiscoveredModel represents a model discovered from a meta-provider's API
type DiscoveredModel struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	DisplayName   string            `json:"display_name"`
	Provider      string            `json:"provider"`
	Metadata      map[string]string `json:"metadata"`
	Description   string            `json:"description"`
	Capabilities  []string          `json:"capabilities"`
	ContextLength int64             `json:"context_length"`
	PricingInfo   string            `json:"pricing_info"`
}

// Service provides model discovery functionality for meta-providers
type Service struct {
	httpClient *http.Client
}

// NewService creates a new model discovery service
func NewService() *Service {
	return &Service{
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

// SearchOpenRouterModels searches for models from OpenRouter
func (s *Service) SearchOpenRouterModels(ctx context.Context, apiKey, query string, limit int) ([]DiscoveredModel, error) {
	endpoint := "https://openrouter.ai/api/v1/models"

	req, err := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	// Add authorization header
	if apiKey != "" {
		req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", apiKey))
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch models: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("openrouter API returned status %d: %s", resp.StatusCode, string(body))
	}

	var result struct {
		Data []struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			Description string `json:"description"`
			Pricing     struct {
				Prompt     float64 `json:"prompt,string"`
				Completion float64 `json:"completion,string"`
			} `json:"pricing"`
			ContextLength int64 `json:"context_length"`
			TopProvider   struct {
				MaxCompletionTokens int64 `json:"max_completion_tokens"`
			} `json:"top_provider"`
		} `json:"data"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	models := make([]DiscoveredModel, 0, len(result.Data))
	for i, model := range result.Data {
		if limit > 0 && i >= limit {
			break
		}

		// Filter by query if provided
		if query != "" {
			// Simple substring match for now
			// TODO: Implement better fuzzy matching
			if !contains(model.Name, query) && !contains(model.Description, query) {
				continue
			}
		}

		pricingJSON, _ := json.Marshal(map[string]interface{}{
			"input_cost_per_1m":  model.Pricing.Prompt,
			"output_cost_per_1m": model.Pricing.Completion,
		})

		discovered := DiscoveredModel{
			ID:            model.ID,
			Name:          model.ID,
			DisplayName:   model.Name,
			Provider:      "openrouter",
			Description:   model.Description,
			ContextLength: model.ContextLength,
			PricingInfo:   string(pricingJSON),
			Metadata: map[string]string{
				"context_length": fmt.Sprintf("%d", model.ContextLength),
				"max_tokens":     fmt.Sprintf("%d", model.TopProvider.MaxCompletionTokens),
			},
			Capabilities: []string{"chat", "completions"},
		}

		models = append(models, discovered)
	}

	return models, nil
}

// SearchHuggingFaceModels searches for models from Hugging Face
func (s *Service) SearchHuggingFaceModels(ctx context.Context, apiKey, query string, limit int) ([]DiscoveredModel, error) {
	endpoint := "https://huggingface.co/api/models"

	// Build URL with query parameters
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("failed to parse URL: %w", err)
	}

	q := u.Query()
	if query != "" {
		q.Set("search", query)
	}
	q.Set("filter", "text-generation")
	if limit > 0 {
		q.Set("limit", fmt.Sprintf("%d", limit))
	}
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	// Add authorization header if provided
	if apiKey != "" {
		req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", apiKey))
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch models: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("huggingface API returned status %d: %s", resp.StatusCode, string(body))
	}

	var result []struct {
		ID        string   `json:"id"`
		ModelID   string   `json:"modelId"`
		Tags      []string `json:"tags"`
		Downloads int64    `json:"downloads"`
		Likes     int64    `json:"likes"`
		Private   bool     `json:"private"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	models := make([]DiscoveredModel, 0, len(result))
	for _, model := range result {
		if model.Private {
			continue
		}

		discovered := DiscoveredModel{
			ID:          model.ModelID,
			Name:        model.ModelID,
			DisplayName: model.ModelID,
			Provider:    "huggingface",
			Description: fmt.Sprintf("HuggingFace model with %d downloads", model.Downloads),
			Metadata: map[string]string{
				"downloads": fmt.Sprintf("%d", model.Downloads),
				"likes":     fmt.Sprintf("%d", model.Likes),
				"tags":      fmt.Sprintf("%v", model.Tags),
			},
			Capabilities: []string{"chat", "completions"},
		}

		models = append(models, discovered)
	}

	return models, nil
}

// ListOllamaModels lists available models from a local Ollama instance
func (s *Service) ListOllamaModels(ctx context.Context, baseURL string) ([]DiscoveredModel, error) {
	if baseURL == "" {
		baseURL = "http://localhost:11434"
	}

	endpoint := fmt.Sprintf("%s/api/tags", baseURL)

	// Create context with 10 second timeout
	timeoutCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(timeoutCtx, "GET", endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		// Check if it's a timeout or connection error
		if timeoutCtx.Err() == context.DeadlineExceeded {
			return nil, fmt.Errorf("connection to Ollama timed out. Please ensure Ollama is running at %s", baseURL)
		}
		// Check for connection refused or similar errors
		if isConnectionError(err) {
			return nil, fmt.Errorf("cannot connect to Ollama at %s. Please start the Ollama server to use local models", baseURL)
		}
		return nil, fmt.Errorf("failed to fetch models from Ollama: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("ollama API returned status %d: %s", resp.StatusCode, string(body))
	}

	var result struct {
		Models []struct {
			Name       string `json:"name"`
			Model      string `json:"model"`
			ModifiedAt string `json:"modified_at"`
			Size       int64  `json:"size"`
			Digest     string `json:"digest"`
			Details    struct {
				Format            string   `json:"format"`
				Family            string   `json:"family"`
				Families          []string `json:"families"`
				ParameterSize     string   `json:"parameter_size"`
				QuantizationLevel string   `json:"quantization_level"`
			} `json:"details"`
		} `json:"models"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	models := make([]DiscoveredModel, 0, len(result.Models))
	for _, model := range result.Models {
		discovered := DiscoveredModel{
			ID:          model.Name,
			Name:        model.Name,
			DisplayName: model.Name,
			Provider:    "ollama",
			Description: fmt.Sprintf("Ollama %s model (%s)", model.Details.Family, model.Details.ParameterSize),
			Metadata: map[string]string{
				"size":               fmt.Sprintf("%d", model.Size),
				"family":             model.Details.Family,
				"parameter_size":     model.Details.ParameterSize,
				"quantization_level": model.Details.QuantizationLevel,
				"format":             model.Details.Format,
			},
			Capabilities: []string{"chat", "completions"},
		}

		models = append(models, discovered)
	}

	return models, nil
}

// contains checks if a string contains a substring (case-insensitive)
func contains(s, substr string) bool {
	return len(s) >= len(substr) &&
		(s == substr ||
			len(s) > len(substr) &&
				(s[:len(substr)] == substr ||
					s[len(s)-len(substr):] == substr ||
					findSubstring(s, substr)))
}

func findSubstring(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

// isConnectionError checks if an error is a connection-related error
func isConnectionError(err error) bool {
	if err == nil {
		return false
	}
	errStr := err.Error()
	// Check for common connection error patterns
	return contains(errStr, "connection refused") ||
		contains(errStr, "no such host") ||
		contains(errStr, "connection reset") ||
		contains(errStr, "connection timeout") ||
		contains(errStr, "context canceled") ||
		contains(errStr, "dial tcp") ||
		contains(errStr, "network is unreachable")
}
