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
