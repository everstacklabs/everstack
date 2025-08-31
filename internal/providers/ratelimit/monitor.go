package ratelimit

import (
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/providers/catalog"
)

// RateLimitInfo contains rate limit information from provider responses
type RateLimitInfo struct {
	Provider  string    `json:"provider"`
	Model     string    `json:"model,omitempty"`
	Timestamp time.Time `json:"timestamp"`

	// Request limits
	RequestLimit     int `json:"request_limit"`
	RequestRemaining int `json:"request_remaining"`
	RequestReset     int `json:"request_reset_seconds"`

	// Token limits
	TokenLimit     int `json:"token_limit"`
	TokenRemaining int `json:"token_remaining"`
	TokenReset     int `json:"token_reset_seconds"`

	// Rate limited?
	IsRateLimited bool `json:"is_rate_limited"`
	RetryAfter    int  `json:"retry_after_seconds,omitempty"`
}

// Monitor tracks rate limit information across providers
type Monitor struct {
	mu              sync.RWMutex
	providers       map[string]*RateLimitInfo
	subscribers     []func(RateLimitInfo)
	providerCatalog *catalog.Catalog
}

// Global instance
var GlobalMonitor = NewMonitor()

func NewMonitor() *Monitor {
	// Try to load provider catalog, but don't fail if it's not available
	cat, _ := catalog.New()
	return &Monitor{
		providers:       make(map[string]*RateLimitInfo),
		subscribers:     make([]func(RateLimitInfo), 0),
		providerCatalog: cat,
	}
}

// SetProviderCatalog updates the provider catalog (useful for dependency injection)
func (m *Monitor) SetProviderCatalog(cat *catalog.Catalog) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.providerCatalog = cat
}

// NewCatalogFromDefaults creates a new provider catalog from default configuration
func NewCatalogFromDefaults() (*catalog.Catalog, error) {
	return catalog.New()
}

// GetKnownProviders returns a list of all known providers from the catalog
func (m *Monitor) GetKnownProviders() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if m.providerCatalog == nil {
		// Fallback to hardcoded providers if catalog not available
		return []string{"openai", "anthropic"}
	}

	return m.providerCatalog.GetAllProviderNames()
}

// Subscribe to rate limit updates
func (m *Monitor) Subscribe(callback func(RateLimitInfo)) {
	m.mu.Lock()
	defer m.mu.Unlock()
}

// Update rate limit info for a provider
func (m *Monitor) Update(info RateLimitInfo) {
	m.mu.Lock()
	m.providers[info.Provider] = &info
	subscribers := make([]func(RateLimitInfo), len(m.subscribers))
	copy(subscribers, m.subscribers)
	m.mu.Unlock()

	// Log rate limit status
	logger.WithFields(
		"provider", info.Provider,
		"model", info.Model,
		"request_remaining", info.RequestRemaining,
		"token_remaining", info.TokenRemaining,
		"is_rate_limited", info.IsRateLimited,
		"retry_after", info.RetryAfter,
	).Info("rate limit status updated")

	// Notify subscribers
	for _, callback := range subscribers {
		go callback(info) // Don't block
	}
}

// GetStatus returns current rate limit status for a provider
func (m *Monitor) GetStatus(provider string) *RateLimitInfo {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if info, exists := m.providers[provider]; exists {
		// Return a copy to avoid races
		copy := *info
		return &copy
	}
	return nil
}

// IsRateLimited checks if a provider is currently rate limited
func (m *Monitor) IsRateLimited(provider string) bool {
	info := m.GetStatus(provider)
	if info == nil {
		return false
	}

	// Check if we're still in the retry period
	if info.IsRateLimited && info.RetryAfter > 0 {
		elapsed := time.Since(info.Timestamp)
		return elapsed < time.Duration(info.RetryAfter)*time.Second
	}

	// Check if we're close to limits (less than 10 requests or 1000 tokens)
	return info.RequestRemaining < 10 || info.TokenRemaining < 1000
}

// ParseHeaders extracts rate limit info from provider response headers
// It automatically detects the provider type based on header patterns
func ParseHeaders(headers http.Header, provider, model string) RateLimitInfo {
	switch provider {
	case "openai":
		return ParseOpenAIHeaders(headers, model)
	case "anthropic":
		return ParseAnthropicHeaders(headers, model)
	case "cohere":
		return ParseCohereHeaders(headers, model)
	case "google":
		return ParseGoogleHeaders(headers, model)
	case "mistral":
		return ParseMistralHeaders(headers, model)
	default:
		// Generic parser - try common rate limit header patterns
		return ParseGenericHeaders(headers, provider, model)
	}
}

// ParseOpenAIHeaders extracts rate limit info from OpenAI response headers
func ParseOpenAIHeaders(headers http.Header, model string) RateLimitInfo {
	info := RateLimitInfo{
		Provider:  "openai",
		Model:     model,
		Timestamp: time.Now(),
	}

	// Parse request limits
	if val := headers.Get("x-ratelimit-limit-requests"); val != "" {
		info.RequestLimit, _ = strconv.Atoi(val)
	}
	if val := headers.Get("x-ratelimit-remaining-requests"); val != "" {
		info.RequestRemaining, _ = strconv.Atoi(val)
	}
	if val := headers.Get("x-ratelimit-reset-requests"); val != "" {
		info.RequestReset = parseResetDuration(val)
	}

	// Parse token limits
	if val := headers.Get("x-ratelimit-limit-tokens"); val != "" {
		info.TokenLimit, _ = strconv.Atoi(val)
	}
	if val := headers.Get("x-ratelimit-remaining-tokens"); val != "" {
		info.TokenRemaining, _ = strconv.Atoi(val)
	}
	if val := headers.Get("x-ratelimit-reset-tokens"); val != "" {
		info.TokenReset = parseResetDuration(val)
	}

	// Check if rate limited
	if val := headers.Get("retry-after"); val != "" {
		info.IsRateLimited = true
		info.RetryAfter, _ = strconv.Atoi(val)
	}

	return info
}

// ParseAnthropicHeaders extracts rate limit info from Anthropic response headers
func ParseAnthropicHeaders(headers http.Header, model string) RateLimitInfo {
	info := RateLimitInfo{
		Provider:  "anthropic",
		Model:     model,
		Timestamp: time.Now(),
	}

	// Anthropic uses different header names
	if val := headers.Get("anthropic-ratelimit-requests-limit"); val != "" {
		info.RequestLimit, _ = strconv.Atoi(val)
	}
	if val := headers.Get("anthropic-ratelimit-requests-remaining"); val != "" {
		info.RequestRemaining, _ = strconv.Atoi(val)
	}
	if val := headers.Get("anthropic-ratelimit-requests-reset"); val != "" {
		if reset, err := time.Parse(time.RFC3339, val); err == nil {
			info.RequestReset = int(time.Until(reset).Seconds())
		}
	}

	if val := headers.Get("anthropic-ratelimit-tokens-limit"); val != "" {
		info.TokenLimit, _ = strconv.Atoi(val)
	}
	if val := headers.Get("anthropic-ratelimit-tokens-remaining"); val != "" {
		info.TokenRemaining, _ = strconv.Atoi(val)
	}
	if val := headers.Get("anthropic-ratelimit-tokens-reset"); val != "" {
		if reset, err := time.Parse(time.RFC3339, val); err == nil {
			info.TokenReset = int(time.Until(reset).Seconds())
		}
	}

	if val := headers.Get("retry-after"); val != "" {
		info.IsRateLimited = true
		info.RetryAfter, _ = strconv.Atoi(val)
	}

	return info
}

// ParseCohereHeaders extracts rate limit info from Cohere response headers
func ParseCohereHeaders(headers http.Header, model string) RateLimitInfo {
	info := RateLimitInfo{
		Provider:  "cohere",
		Model:     model,
		Timestamp: time.Now(),
	}

	// Cohere typically uses standard rate limit headers
	if val := headers.Get("x-ratelimit-limit"); val != "" {
		info.RequestLimit, _ = strconv.Atoi(val)
	}
	if val := headers.Get("x-ratelimit-remaining"); val != "" {
		info.RequestRemaining, _ = strconv.Atoi(val)
	}
	if val := headers.Get("x-ratelimit-reset"); val != "" {
		info.RequestReset, _ = strconv.Atoi(val)
	}

	if val := headers.Get("retry-after"); val != "" {
		info.IsRateLimited = true
		info.RetryAfter, _ = strconv.Atoi(val)
	}

	return info
}

// ParseGoogleHeaders extracts rate limit info from Google response headers
func ParseGoogleHeaders(headers http.Header, model string) RateLimitInfo {
	info := RateLimitInfo{
		Provider:  "google",
		Model:     model,
		Timestamp: time.Now(),
	}

	// Google uses standard rate limit headers
	if val := headers.Get("x-ratelimit-limit"); val != "" {
		info.RequestLimit, _ = strconv.Atoi(val)
	}
	if val := headers.Get("x-ratelimit-remaining"); val != "" {
		info.RequestRemaining, _ = strconv.Atoi(val)
	}
	if val := headers.Get("x-ratelimit-reset"); val != "" {
		info.RequestReset, _ = strconv.Atoi(val)
	}

	if val := headers.Get("retry-after"); val != "" {
		info.IsRateLimited = true
		info.RetryAfter, _ = strconv.Atoi(val)
	}

	return info
}

// ParseMistralHeaders extracts rate limit info from Mistral AI response headers
func ParseMistralHeaders(headers http.Header, model string) RateLimitInfo {
	info := RateLimitInfo{
		Provider:  "mistral",
		Model:     model,
		Timestamp: time.Now(),
	}

	// Mistral uses standard rate limit headers
	if val := headers.Get("x-ratelimit-limit"); val != "" {
		info.RequestLimit, _ = strconv.Atoi(val)
	}
	if val := headers.Get("x-ratelimit-remaining"); val != "" {
		info.RequestRemaining, _ = strconv.Atoi(val)
	}
	if val := headers.Get("x-ratelimit-reset"); val != "" {
		info.RequestReset, _ = strconv.Atoi(val)
	}

	if val := headers.Get("retry-after"); val != "" {
		info.IsRateLimited = true
		info.RetryAfter, _ = strconv.Atoi(val)
	}

	return info
}

// ParseGenericHeaders extracts rate limit info using common header patterns
func ParseGenericHeaders(headers http.Header, provider, model string) RateLimitInfo {
	info := RateLimitInfo{
		Provider:  provider,
		Model:     model,
		Timestamp: time.Now(),
	}

	// Try common rate limit header patterns
	rateLimitHeaders := []string{
		"x-ratelimit-limit",
		"ratelimit-limit",
		"x-rate-limit-limit",
		"rate-limit-limit",
	}

	remainingHeaders := []string{
		"x-ratelimit-remaining",
		"ratelimit-remaining",
		"x-rate-limit-remaining",
		"rate-limit-remaining",
	}

	resetHeaders := []string{
		"x-ratelimit-reset",
		"ratelimit-reset",
		"x-rate-limit-reset",
		"rate-limit-reset",
	}

	// Parse request limits
	for _, header := range rateLimitHeaders {
		if val := headers.Get(header); val != "" {
			info.RequestLimit, _ = strconv.Atoi(val)
			break
		}
	}

	for _, header := range remainingHeaders {
		if val := headers.Get(header); val != "" {
			info.RequestRemaining, _ = strconv.Atoi(val)
			break
		}
	}

	for _, header := range resetHeaders {
		if val := headers.Get(header); val != "" {
			if reset, err := strconv.Atoi(val); err == nil {
				info.RequestReset = reset
			} else {
				// Try parsing as duration
				info.RequestReset = parseResetDuration(val)
			}
			break
		}
	}

	// Check for rate limiting
	if val := headers.Get("retry-after"); val != "" {
		info.IsRateLimited = true
		info.RetryAfter, _ = strconv.Atoi(val)
	}

	return info
}

// parseResetDuration converts OpenAI's reset format (e.g., "12s", "5m15s") to seconds
func parseResetDuration(val string) int {
	duration, err := time.ParseDuration(val)
	if err != nil {
		// Try parsing as plain seconds
		if seconds, err := strconv.Atoi(val); err == nil {
			return seconds
		}
		return 0
	}
	return int(duration.Seconds())
}

// ForwardHeaders adds rate limit headers to the client response
func ForwardHeaders(clientHeaders http.Header, providerHeaders http.Header) {
	// Forward rate limit headers to client - comprehensive list covering all known providers
	rateLimitHeaders := []string{
		// OpenAI format
		"x-ratelimit-limit-requests",
		"x-ratelimit-remaining-requests",
		"x-ratelimit-reset-requests",
		"x-ratelimit-limit-tokens",
		"x-ratelimit-remaining-tokens",
		"x-ratelimit-reset-tokens",

		// Anthropic format
		"anthropic-ratelimit-requests-limit",
		"anthropic-ratelimit-requests-remaining",
		"anthropic-ratelimit-requests-reset",
		"anthropic-ratelimit-tokens-limit",
		"anthropic-ratelimit-tokens-remaining",
		"anthropic-ratelimit-tokens-reset",

		// Standard formats (Cohere, Google, Mistral, etc.)
		"x-ratelimit-limit",
		"x-ratelimit-remaining",
		"x-ratelimit-reset",
		"ratelimit-limit",
		"ratelimit-remaining",
		"ratelimit-reset",
		"x-rate-limit-limit",
		"x-rate-limit-remaining",
		"x-rate-limit-reset",

		// Common headers
		"retry-after",
	}

	for _, header := range rateLimitHeaders {
		if val := providerHeaders.Get(header); val != "" {
			clientHeaders.Set(header, val)
		}
	}
}

// ShouldBackoff returns whether requests to a provider should be backed off
func (m *Monitor) ShouldBackoff(provider string) (bool, time.Duration) {
	info := m.GetStatus(provider)
	if info == nil {
		return false, 0
	}

	// If explicitly rate limited
	if info.IsRateLimited && info.RetryAfter > 0 {
		elapsed := time.Since(info.Timestamp)
		remaining := time.Duration(info.RetryAfter)*time.Second - elapsed
		if remaining > 0 {
			return true, remaining
		}
	}

	// Proactive backoff when close to limits
	if info.RequestRemaining <= 5 {
		return true, time.Duration(info.RequestReset) * time.Second
	}

	if info.TokenRemaining <= 500 {
		return true, time.Duration(info.TokenReset) * time.Second
	}

	return false, 0
}
