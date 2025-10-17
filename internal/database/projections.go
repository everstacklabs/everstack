package database

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jmoiron/sqlx"
	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// ProjectionManager manages read model projections from events.
type ProjectionManager struct {
	db  *sqlx.DB
	bus *InMemoryEventBus
}

// NewProjectionManager creates a new projection manager.
func NewProjectionManager(db *sqlx.DB, bus *InMemoryEventBus) *ProjectionManager {
	return &ProjectionManager{
		db:  db,
		bus: bus,
	}
}

// Initialize sets up the projection handlers.
func (pm *ProjectionManager) Initialize(ctx context.Context) error {
	// Views are now managed by migrations (Postgres/ClickHouse). Skip runtime DDL.
	if err := pm.registerEventHandlers(); err != nil {
		return fmt.Errorf("failed to register event handlers: %w", err)
	}
	logger.Info("projection manager initialized successfully")
	return nil
}

// createViews is deprecated; views are installed via migrations.
func (pm *ProjectionManager) createViews(ctx context.Context) error {
	logger.Info("skipping runtime view creation; views are managed by migrations")
	return nil
}

// registerEventHandlers registers event handlers for maintaining projections.
func (pm *ProjectionManager) registerEventHandlers() error {
	// Chat session projection handler
	if err := pm.bus.Subscribe(
		"chat-session-projection",
		"chat.session.started",
		"chat-sessions",
		pm.handleChatSessionEvent,
	); err != nil {
		return err
	}

	// Chat completion handler
	if err := pm.bus.Subscribe(
		"chat-completion-projection",
		"chat.session.completed",
		"chat-sessions",
		pm.handleChatCompletionEvent,
	); err != nil {
		return err
	}

	// Chat session error handler
	if err := pm.bus.Subscribe(
		"chat-session-error-projection",
		"chat.session.error",
		"chat-sessions",
		pm.handleChatSessionErrorEvent,
	); err != nil {
		return err
	}

	// Model usage projection handler
	if err := pm.bus.Subscribe(
		"model-usage-projection",
		"model.selection.requested",
		"model-selections",
		pm.handleModelUsageEvent,
	); err != nil {
		return err
	}

	// Load balancer projection handler
	if err := pm.bus.Subscribe(
		"load-balancer-projection",
		"load_balancer.request.completed",
		"load-balancer",
		pm.handleLoadBalancerEvent,
	); err != nil {
		return err
	}

	// API key projections
	if err := pm.bus.Subscribe(
		"api-key-created-projection",
		"api.key.created",
		"api-keys",
		pm.handleApiKeyCreated,
	); err != nil {
		return err
	}
	if err := pm.bus.Subscribe(
		"api-key-revoked-projection",
		"api.key.revoked",
		"api-keys",
		pm.handleApiKeyRevoked,
	); err != nil {
		return err
	}

	// Fallback routing event handlers
	if err := pm.bus.Subscribe(
		"model-not-found-projection",
		"model.not_found",
		"model-errors",
		pm.handleModelNotFoundEvent,
	); err != nil {
		return err
	}

	if err := pm.bus.Subscribe(
		"fallback-triggered-projection",
		"fallback.triggered",
		"fallback-routing",
		pm.handleFallbackTriggeredEvent,
	); err != nil {
		return err
	}

	if err := pm.bus.Subscribe(
		"fallback-succeeded-projection",
		"fallback.succeeded",
		"fallback-routing",
		pm.handleFallbackSucceededEvent,
	); err != nil {
		return err
	}

	if err := pm.bus.Subscribe(
		"fallback-failed-projection",
		"fallback.failed",
		"fallback-routing",
		pm.handleFallbackFailedEvent,
	); err != nil {
		return err
	}

	logger.Info("projection event handlers registered")
	return nil
}

// handleChatSessionEvent processes chat session events for projections.
func (pm *ProjectionManager) handleChatSessionEvent(ctx context.Context, event Event) error {
	var payload map[string]interface{}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("failed to unmarshal chat session event: %w", err)
	}

	logger.WithFields(
		"event_id", event.ID,
		"event_type", event.Type,
		"session_id", payload["session_id"],
	).Debug("processing chat session event for projection")

	// For now, the view handles this automatically
	// In a more complex system, you might update materialized tables here

	return nil
}

// handleChatCompletionEvent processes chat completion events.
func (pm *ProjectionManager) handleChatCompletionEvent(ctx context.Context, event Event) error {
	var payload map[string]interface{}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("failed to unmarshal chat completion event: %w", err)
	}

	logger.WithFields(
		"event_id", event.ID,
		"event_type", event.Type,
		"session_id", payload["session_id"],
	).Debug("processing chat completion event for projection")

	// Update completion status, duration, token usage, etc.
	// This could involve updating a materialized table for better performance

	return nil
}

// handleChatSessionErrorEvent processes chat session error events.
// These events track failed requests before processing starts.
func (pm *ProjectionManager) handleChatSessionErrorEvent(ctx context.Context, event Event) error {
	var payload map[string]interface{}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("failed to unmarshal chat.session.error event: %w", err)
	}

	logger.WithFields(
		"event_id", event.ID,
		"event_type", event.Type,
		"session_id", payload["session_id"],
		"requested_model", payload["requested_model"],
		"error_type", payload["error_type"],
		"error_message", payload["error_message"],
		"user_id", payload["user_id"],
		"api_key_hash", payload["api_key_hash"],
		"correlation_id", payload["correlation_id"],
	).Warn("chat session failed before processing")

	// TODO: Track session failure patterns for analytics:
	// - Count failures by error type
	// - Identify problematic models/configurations
	// - Alert on spike in error rates

	return nil
}

// handleModelUsageEvent processes model usage events.
func (pm *ProjectionManager) handleModelUsageEvent(ctx context.Context, event Event) error {
	var payload map[string]interface{}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("failed to unmarshal model usage event: %w", err)
	}

	logger.WithFields(
		"event_id", event.ID,
		"event_type", event.Type,
		"model", payload["requested_model"],
	).Debug("processing model usage event for projection")

	// Track model selection patterns for load balancer analytics

	return nil
}

// handleLoadBalancerEvent processes load balancer events.
func (pm *ProjectionManager) handleLoadBalancerEvent(ctx context.Context, event Event) error {
	var payload map[string]interface{}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("failed to unmarshal load balancer event: %w", err)
	}

	logger.WithFields(
		"event_id", event.ID,
		"event_type", event.Type,
		"strategy", payload["strategy"],
	).Debug("processing load balancer event for projection")

	// Track load balancer performance metrics

	return nil
}

// handleApiKeyCreated upserts API key rows.
func (pm *ProjectionManager) handleApiKeyCreated(ctx context.Context, event Event) error {
	var payload map[string]interface{}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("failed to unmarshal api key created: %w", err)
	}
	if pm.db == nil {
		return nil
	}
	_, err := pm.db.ExecContext(ctx, `
		INSERT INTO everstack.api_keys (id, name, hash, type, sensitive_id, user_id, org_id, created_at, updated_at, revoked)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8::timestamptz,$9::timestamptz,FALSE)
		ON CONFLICT (id) DO UPDATE SET name=EXCLUDED.name, hash=EXCLUDED.hash, type=EXCLUDED.type, sensitive_id=EXCLUDED.sensitive_id, user_id=EXCLUDED.user_id, org_id=EXCLUDED.org_id, updated_at=EXCLUDED.updated_at, revoked=FALSE, revoked_at=NULL
	`, payload["id"], payload["name"], payload["hash"], payload["type"], payload["sensitive_id"], payload["user_id"], payload["org_id"], payload["created_at"], payload["updated_at"])
	return err
}

// handleApiKeyRevoked marks API key as revoked.
func (pm *ProjectionManager) handleApiKeyRevoked(ctx context.Context, event Event) error {
	var payload map[string]interface{}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("failed to unmarshal api key revoked: %w", err)
	}
	if pm.db == nil {
		return nil
	}
	_, err := pm.db.ExecContext(ctx, `
		UPDATE everstack.api_keys SET revoked=TRUE, revoked_at=$2::timestamptz, updated_at=$2::timestamptz WHERE id=$1
	`, payload["id"], payload["revoked_at"])
	return err
}

// handleModelNotFoundEvent processes model.not_found events.
// This tracks configuration issues where requested models are not activated.
// Events are automatically persisted to ClickHouse/Postgres via Writer.
func (pm *ProjectionManager) handleModelNotFoundEvent(ctx context.Context, event Event) error {
	var payload map[string]interface{}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("failed to unmarshal model.not_found event: %w", err)
	}

	logger.WithFields(
		"event_id", event.ID,
		"event_type", event.Type,
		"requested_model", payload["requested_model"],
		"user_id", payload["user_id"],
		"api_key_hash", payload["api_key_hash"],
		"correlation_id", payload["correlation_id"],
		"error_type", payload["error_type"],
	).Warn("model not found - configuration issue detected")

	// TODO: Create analytics views/queries to:
	// - Identify frequently requested but unavailable models
	// - Alert on repeated configuration issues
	// - Track by user/API key to identify patterns

	return nil
}

// handleFallbackTriggeredEvent processes fallback.triggered events.
// This tracks when fallback routing is initiated.
// Events are automatically persisted to ClickHouse/Postgres via Writer.
func (pm *ProjectionManager) handleFallbackTriggeredEvent(ctx context.Context, event Event) error {
	var payload map[string]interface{}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("failed to unmarshal fallback.triggered event: %w", err)
	}

	logger.WithFields(
		"event_id", event.ID,
		"event_type", event.Type,
		"requested_model", payload["requested_model"],
		"fallback_reason", payload["fallback_reason"],
		"user_id", payload["user_id"],
		"api_key_hash", payload["api_key_hash"],
		"correlation_id", payload["correlation_id"],
	).Info("fallback routing triggered")

	// TODO: Create analytics views/queries to:
	// - Monitor fallback frequency by model and reason
	// - Alert when fallback rate exceeds threshold
	// - Track patterns to identify provider issues

	return nil
}

// handleFallbackSucceededEvent processes fallback.succeeded events.
// This tracks successful fallback operations and their performance.
// Events are automatically persisted to ClickHouse/Postgres via Writer.
func (pm *ProjectionManager) handleFallbackSucceededEvent(ctx context.Context, event Event) error {
	var payload map[string]interface{}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("failed to unmarshal fallback.succeeded event: %w", err)
	}

	logger.WithFields(
		"event_id", event.ID,
		"event_type", event.Type,
		"requested_model", payload["requested_model"],
		"actual_model", payload["actual_model"],
		"fallback_reason", payload["fallback_reason"],
		"fallback_attempts", payload["fallback_attempts"],
		"duration_ms", payload["duration_ms"],
		"user_id", payload["user_id"],
		"api_key_hash", payload["api_key_hash"],
		"correlation_id", payload["correlation_id"],
		"success", payload["success"],
	).Info("fallback routing succeeded")

	// TODO: Create analytics views/queries to:
	// - Calculate cost differences between requested and actual models
	// - Track fallback performance (attempts, duration)
	// - Identify most effective fallback paths
	// - Monitor SLA impact of fallback routing

	return nil
}

// handleFallbackFailedEvent processes fallback.failed events.
// This tracks when all fallback attempts are exhausted.
// Events are automatically persisted to ClickHouse/Postgres via Writer.
func (pm *ProjectionManager) handleFallbackFailedEvent(ctx context.Context, event Event) error {
	var payload map[string]interface{}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("failed to unmarshal fallback.failed event: %w", err)
	}

	logger.WithFields(
		"event_id", event.ID,
		"event_type", event.Type,
		"requested_model", payload["requested_model"],
		"fallback_reason", payload["fallback_reason"],
		"fallback_attempts", payload["fallback_attempts"],
		"last_error", payload["last_error"],
		"user_id", payload["user_id"],
		"api_key_hash", payload["api_key_hash"],
		"correlation_id", payload["correlation_id"],
		"success", payload["success"],
	).Error("fallback routing failed - all attempts exhausted")

	// TODO: Build alerting/monitoring on top of persisted events:
	// - Alert immediately on fallback failures (high priority)
	// - Track failure patterns to identify systemic issues
	// - Monitor impact on user experience
	// - Trigger automatic incident creation for repeated failures

	return nil
}
