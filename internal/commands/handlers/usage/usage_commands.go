// Package usage provides command handlers for usage metering events.
package usage

import (
	"time"

	"github.com/google/uuid"
	"github.com/everstacklabs/everstack/internal/commands"
)

// UsageMeteringCommand represents a request to record usage metrics
type UsageMeteringCommand struct {
	commands.BaseCommand

	// Request identification
	RequestID     string `json:"request_id"`
	CorrelationID string `json:"correlation_id"`
	APIKeyHash    string `json:"api_key_hash"`
	UserID        string `json:"user_id,omitempty"`

	// Model and provider info
	Provider string `json:"provider"`
	Model    string `json:"model"`

	// Token metrics
	InputTokens  int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`
	TotalTokens  int64 `json:"total_tokens"`

	// Cost metrics
	EstimatedCostUSD float64 `json:"estimated_cost_usd"`
	CacheSavingsUSD  float64 `json:"cache_savings_usd"`

	// Cache info
	CacheHit  bool   `json:"cache_hit"`
	CacheType string `json:"cache_type,omitempty"` // "exact", "semantic", ""

	// Timing
	LatencyMs int64  `json:"latency_ms"`
	Success   bool   `json:"success"`
	ErrorCode string `json:"error_code,omitempty"`
}

func (c *UsageMeteringCommand) CommandType() string { return "usage.metering" }
func (c *UsageMeteringCommand) AggregateID() string { return c.RequestID }
func (c *UsageMeteringCommand) Validate() error     { return nil }

// NewUsageMeteringCommand creates a new usage metering command
func NewUsageMeteringCommand(
	requestID, correlationID, apiKeyHash, userID string,
	provider, model string,
	inputTokens, outputTokens int64,
	estimatedCost, cacheSavings float64,
	cacheHit bool, cacheType string,
	latencyMs int64, success bool, errorCode string,
) *UsageMeteringCommand {
	return &UsageMeteringCommand{
		BaseCommand: commands.BaseCommand{
			ID:        uuid.New().String(),
			Timestamp: time.Now(),
			UserID:    userID,
		},
		RequestID:        requestID,
		CorrelationID:    correlationID,
		APIKeyHash:       apiKeyHash,
		UserID:           userID,
		Provider:         provider,
		Model:            model,
		InputTokens:      inputTokens,
		OutputTokens:     outputTokens,
		TotalTokens:      inputTokens + outputTokens,
		EstimatedCostUSD: estimatedCost,
		CacheSavingsUSD:  cacheSavings,
		CacheHit:         cacheHit,
		CacheType:        cacheType,
		LatencyMs:        latencyMs,
		Success:          success,
		ErrorCode:        errorCode,
	}
}

// UsageLimitWarningCommand is emitted when usage approaches limits
type UsageLimitWarningCommand struct {
	commands.BaseCommand

	InstanceID   string  `json:"instance_id"`
	LimitType    string  `json:"limit_type"` // "RPM", "REQUESTS", "TOKENS"
	CurrentUsage int64   `json:"current_usage"`
	Limit        int64   `json:"limit"`
	Percentage   float64 `json:"percentage"` // e.g., 80.5
	Message      string  `json:"message"`
}

func (c *UsageLimitWarningCommand) CommandType() string { return "usage.limit.warning" }
func (c *UsageLimitWarningCommand) AggregateID() string { return c.InstanceID }
func (c *UsageLimitWarningCommand) Validate() error     { return nil }

// NewUsageLimitWarningCommand creates a new limit warning command
func NewUsageLimitWarningCommand(instanceID, limitType string, currentUsage, limit int64) *UsageLimitWarningCommand {
	pct := float64(currentUsage) / float64(limit) * 100
	return &UsageLimitWarningCommand{
		BaseCommand: commands.BaseCommand{
			ID:        uuid.New().String(),
			Timestamp: time.Now(),
		},
		InstanceID:   instanceID,
		LimitType:    limitType,
		CurrentUsage: currentUsage,
		Limit:        limit,
		Percentage:   pct,
		Message:      "Usage approaching limit",
	}
}

// UsageLimitExceededCommand is emitted when a usage limit is exceeded
type UsageLimitExceededCommand struct {
	commands.BaseCommand

	InstanceID   string `json:"instance_id"`
	LimitType    string `json:"limit_type"`
	CurrentUsage int64  `json:"current_usage"`
	Limit        int64  `json:"limit"`
	Message      string `json:"message"`
}

func (c *UsageLimitExceededCommand) CommandType() string { return "usage.limit.exceeded" }
func (c *UsageLimitExceededCommand) AggregateID() string { return c.InstanceID }
func (c *UsageLimitExceededCommand) Validate() error     { return nil }

// NewUsageLimitExceededCommand creates a new limit exceeded command
func NewUsageLimitExceededCommand(instanceID, limitType string, currentUsage, limit int64) *UsageLimitExceededCommand {
	return &UsageLimitExceededCommand{
		BaseCommand: commands.BaseCommand{
			ID:        uuid.New().String(),
			Timestamp: time.Now(),
		},
		InstanceID:   instanceID,
		LimitType:    limitType,
		CurrentUsage: currentUsage,
		Limit:        limit,
		Message:      "Usage limit exceeded",
	}
}
