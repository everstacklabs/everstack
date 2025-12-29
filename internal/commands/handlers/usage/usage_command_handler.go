package usage

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/everstacklabs/everstack/internal/commands"
	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/lib/correlation"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/google/uuid"
)

// UsageCommandHandler processes usage metering commands and produces events
type UsageCommandHandler struct{}

// NewUsageCommandHandler creates a new usage command handler
func NewUsageCommandHandler() *UsageCommandHandler {
	return &UsageCommandHandler{}
}

// CommandTypes returns the command types this handler can process
func (h *UsageCommandHandler) CommandTypes() []string {
	return []string{"usage.metering", "usage.limit.warning", "usage.limit.exceeded"}
}

// Handle processes a usage command and produces events
func (h *UsageCommandHandler) Handle(ctx context.Context, cmd commands.Command) ([]database.Event, error) {
	switch c := cmd.(type) {
	case *UsageMeteringCommand:
		return h.handleUsageMetering(ctx, c)
	case *UsageLimitWarningCommand:
		return h.handleLimitWarning(ctx, c)
	case *UsageLimitExceededCommand:
		return h.handleLimitExceeded(ctx, c)
	default:
		return nil, fmt.Errorf("unknown command type: %T", cmd)
	}
}

// handleUsageMetering creates events for usage metering
func (h *UsageCommandHandler) handleUsageMetering(ctx context.Context, cmd *UsageMeteringCommand) ([]database.Event, error) {
	correlationID := correlation.GetCorrelationID(ctx)
	if correlationID == "" {
		correlationID = cmd.CorrelationID
	}
	now := time.Now()

	events := []database.Event{}

	// Create the main usage request completed event
	payload := map[string]interface{}{
		"request_id":         cmd.RequestID,
		"correlation_id":     correlationID,
		"api_key_hash":       cmd.APIKeyHash,
		"user_id":            cmd.UserID,
		"provider":           cmd.Provider,
		"model":              cmd.Model,
		"input_tokens":       cmd.InputTokens,
		"output_tokens":      cmd.OutputTokens,
		"total_tokens":       cmd.TotalTokens,
		"estimated_cost_usd": cmd.EstimatedCostUSD,
		"cache_savings_usd":  cmd.CacheSavingsUSD,
		"cache_hit":          cmd.CacheHit,
		"cache_type":         cmd.CacheType,
		"latency_ms":         cmd.LatencyMs,
		"success":            cmd.Success,
		"error_code":         cmd.ErrorCode,
		"timestamp":          now.Format(time.RFC3339),
	}

	data, _ := json.Marshal(payload)
	events = append(events, database.NewEvent(
		uuid.New().String(),
		"usage.request.completed",
		"usage-metering",
		data,
		now.Unix(),
	))

	logger.WithFields(
		"command_id", cmd.ID,
		"provider", cmd.Provider,
		"model", cmd.Model,
		"tokens", cmd.TotalTokens,
		"cost_usd", cmd.EstimatedCostUSD,
		"cache_hit", cmd.CacheHit,
	).Debug("usage metering event generated")

	return events, nil
}

// handleLimitWarning creates events for limit warning
func (h *UsageCommandHandler) handleLimitWarning(ctx context.Context, cmd *UsageLimitWarningCommand) ([]database.Event, error) {
	correlationID := correlation.GetCorrelationID(ctx)
	now := time.Now()

	payload := map[string]interface{}{
		"instance_id":    cmd.InstanceID,
		"limit_type":     cmd.LimitType,
		"current_usage":  cmd.CurrentUsage,
		"limit":          cmd.Limit,
		"percentage":     cmd.Percentage,
		"message":        cmd.Message,
		"correlation_id": correlationID,
		"timestamp":      now.Format(time.RFC3339),
	}

	data, _ := json.Marshal(payload)
	event := database.NewEvent(
		uuid.New().String(),
		"usage.limit.warning",
		"usage-alerts",
		data,
		now.Unix(),
	)

	logger.WithFields(
		"instance_id", cmd.InstanceID,
		"limit_type", cmd.LimitType,
		"percentage", cmd.Percentage,
	).Warn("usage limit warning event generated")

	return []database.Event{event}, nil
}

// handleLimitExceeded creates events for limit exceeded
func (h *UsageCommandHandler) handleLimitExceeded(ctx context.Context, cmd *UsageLimitExceededCommand) ([]database.Event, error) {
	correlationID := correlation.GetCorrelationID(ctx)
	now := time.Now()

	payload := map[string]interface{}{
		"instance_id":    cmd.InstanceID,
		"limit_type":     cmd.LimitType,
		"current_usage":  cmd.CurrentUsage,
		"limit":          cmd.Limit,
		"message":        cmd.Message,
		"correlation_id": correlationID,
		"timestamp":      now.Format(time.RFC3339),
	}

	data, _ := json.Marshal(payload)
	event := database.NewEvent(
		uuid.New().String(),
		"usage.limit.exceeded",
		"usage-alerts",
		data,
		now.Unix(),
	)

	logger.WithFields(
		"instance_id", cmd.InstanceID,
		"limit_type", cmd.LimitType,
		"current_usage", cmd.CurrentUsage,
		"limit", cmd.Limit,
	).Error("usage limit exceeded event generated")

	return []database.Event{event}, nil
}
