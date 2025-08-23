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

// Initialize sets up the projection handlers and database views.
func (pm *ProjectionManager) Initialize(ctx context.Context) error {
	// Create database views for read models
	if err := pm.createViews(ctx); err != nil {
		return fmt.Errorf("failed to create database views: %w", err)
	}

	// Register event handlers for projections
	if err := pm.registerEventHandlers(); err != nil {
		return fmt.Errorf("failed to register event handlers: %w", err)
	}

	logger.Info("projection manager initialized successfully")
	return nil
}

// createViews creates database views for read models.
func (pm *ProjectionManager) createViews(ctx context.Context) error {
	// ClickHouse uses different SQL for JSON and date functions; skip for now
	// until views are ported to dialect-specific migrations.
	if pm.db != nil && pm.db.DriverName() == "clickhouse" {
		logger.Warn("skipping view creation for ClickHouse; views will be added via dialect-specific migrations")
		return nil
	}
	views := []string{
		// Chat sessions view
		`CREATE OR REPLACE VIEW everstack.chat_sessions_view AS
		SELECT 
			CAST(payload->>'session_id' AS TEXT) as id,
			CAST(payload->>'user_id' AS TEXT) as user_id,
			CAST(payload->>'api_key' AS TEXT) as api_key,
			CAST(payload->>'model' AS TEXT) as model,
			CAST(payload->>'provider' AS TEXT) as provider,
			CAST(payload->>'message_count' AS INT) as message_count,
			CAST(payload->>'tokens_used' AS INT) as tokens_used,
			TO_TIMESTAMP(CAST(payload->>'started_at' AS TEXT), 'YYYY-MM-DD"T"HH24:MI:SS"Z"') as started_at,
			CASE 
				WHEN payload->>'completed_at' IS NOT NULL 
				THEN TO_TIMESTAMP(CAST(payload->>'completed_at' AS TEXT), 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
				ELSE NULL 
			END as completed_at,
			CAST(payload->>'duration_ms' AS BIGINT) as duration,
			CAST(payload->>'success' AS BOOLEAN) as success,
			CAST(payload->>'error_code' AS TEXT) as error_code,
			CAST(payload->>'error_message' AS TEXT) as error_message,
			payload->'metadata' as metadata,
			CAST(payload->>'correlation_id' AS TEXT) as correlation_id
		FROM everstack.events 
		WHERE type = 'chat.session.started'`,
		// Model usage stats view
		`CREATE OR REPLACE VIEW everstack.model_usage_stats_view AS
		SELECT 
			CAST(payload->>'provider' AS TEXT) as provider,
			CAST(payload->>'model' AS TEXT) as model,
			DATE_TRUNC('hour', TO_TIMESTAMP(created_at)) as period,
			COUNT(*) as request_count,
			COUNT(CASE WHEN payload->>'success' = 'true' THEN 1 END) as success_count,
			COUNT(CASE WHEN payload->>'success' = 'false' THEN 1 END) as error_count,
			AVG(CAST(payload->>'latency_ms' AS NUMERIC)) as avg_latency_ms,
			MIN(CAST(payload->>'latency_ms' AS NUMERIC)) as min_latency_ms,
			MAX(CAST(payload->>'latency_ms' AS NUMERIC)) as max_latency_ms,
			SUM(CAST(payload->>'tokens_used' AS BIGINT)) as total_tokens_used,
			SUM(CAST(payload->>'cost' AS NUMERIC)) as total_cost,
			MAX(TO_TIMESTAMP(created_at)) as updated_at
		FROM everstack.events 
		WHERE type IN ('chat.session.started', 'embedding.request.completed')
		GROUP BY 
			CAST(payload->>'provider' AS TEXT),
			CAST(payload->>'model' AS TEXT),
			DATE_TRUNC('hour', TO_TIMESTAMP(created_at))`,
		// Load balancer stats view
		`CREATE OR REPLACE VIEW everstack.load_balancer_stats_view AS
		SELECT 
			DATE_TRUNC('hour', TO_TIMESTAMP(created_at)) as period,
			CAST(payload->>'strategy' AS TEXT) as strategy,
			CAST(payload->>'key_source' AS TEXT) as key_source,
			COUNT(*) as request_count,
			COUNT(CASE WHEN payload->>'fallback_used' = 'true' THEN 1 END) as fallback_count,
			ROUND(
				COUNT(CASE WHEN payload->>'fallback_used' = 'true' THEN 1 END)::NUMERIC / 
				COUNT(*)::NUMERIC * 100, 2
			) as fallback_rate,
			AVG(CAST(payload->>'latency_ms' AS NUMERIC)) as avg_latency_ms,
			COUNT(CASE WHEN payload->>'primary_success' = 'true' THEN 1 END) as primary_success,
			COUNT(CASE WHEN payload->>'fallback_success' = 'true' THEN 1 END) as fallback_success,
			COUNT(CASE WHEN payload->>'success' = 'false' THEN 1 END) as total_failures,
			MAX(TO_TIMESTAMP(created_at)) as updated_at
		FROM everstack.events 
		WHERE type = 'load_balancer.request.completed'
		GROUP BY 
			DATE_TRUNC('hour', TO_TIMESTAMP(created_at)),
			CAST(payload->>'strategy' AS TEXT),
			CAST(payload->>'key_source' AS TEXT)`,
		// Error rates view
		`CREATE OR REPLACE VIEW everstack.error_rates_view AS
		SELECT 
			CAST(payload->>'provider' AS TEXT) as provider,
			CAST(payload->>'model' AS TEXT) as model,
			CAST(payload->>'error_type' AS TEXT) as error_type,
			CAST(payload->>'error_code' AS TEXT) as error_code,
			DATE_TRUNC('hour', TO_TIMESTAMP(created_at)) as period,
			COUNT(*) as error_count,
			-- Total count needs to be calculated separately
			0 as total_count,
			0.0 as error_rate,
			MAX(TO_TIMESTAMP(created_at)) as updated_at
		FROM everstack.events 
		WHERE type IN ('chat.session.error', 'embedding.request.error')
		GROUP BY 
			CAST(payload->>'provider' AS TEXT),
			CAST(payload->>'model' AS TEXT),
			CAST(payload->>'error_type' AS TEXT),
			CAST(payload->>'error_code' AS TEXT),
			DATE_TRUNC('hour', TO_TIMESTAMP(created_at))`,
		// Model configurations view
		`CREATE OR REPLACE VIEW everstack.model_configs_view AS
		SELECT DISTINCT ON (provider, model_id)
			CAST(payload->>'provider' AS TEXT) as provider,
			CAST(payload->>'model_id' AS TEXT) as model_id,
			CAST(payload->>'alias' AS TEXT) as alias,
			payload->'config' as config,
			CAST(payload->>'enabled' AS BOOLEAN) as enabled,
			CAST(payload->>'is_default' AS BOOLEAN) as is_default,
			TO_TIMESTAMP(created_at) as created_at,
			TO_TIMESTAMP(created_at) as updated_at,
			CAST(payload->>'version' AS INT) as version
		FROM everstack.events 
		WHERE type = 'model.config.changed'
		ORDER BY provider, model_id, created_at DESC`,
		// API key usage view
		`CREATE OR REPLACE VIEW everstack.api_key_usage_view AS
		SELECT 
			CAST(payload->>'api_key_hash' AS TEXT) as api_key_hash,
			CAST(payload->>'user_id' AS TEXT) as user_id,
			DATE_TRUNC('hour', TO_TIMESTAMP(created_at)) as period,
			COUNT(*) as request_count,
			SUM(CAST(payload->>'tokens_used' AS BIGINT)) as tokens_used,
			COUNT(DISTINCT CAST(payload->>'session_id' AS TEXT)) as unique_sessions,
			AVG(CAST(payload->>'latency_ms' AS NUMERIC)) as avg_latency_ms,
			COUNT(CASE WHEN payload->>'success' = 'false' THEN 1 END)::FLOAT / COUNT(*)::FLOAT * 100 as error_rate,
			MAX(TO_TIMESTAMP(created_at)) as last_activity_at,
			MAX(TO_TIMESTAMP(created_at)) as updated_at
		FROM everstack.events 
		WHERE type IN ('chat.session.started', 'embedding.request.started')
		AND payload->>'api_key_hash' IS NOT NULL
		GROUP BY 
			CAST(payload->>'api_key_hash' AS TEXT),
			CAST(payload->>'user_id' AS TEXT),
			DATE_TRUNC('hour', TO_TIMESTAMP(created_at))`,
	}

	for i, viewSQL := range views {
		if _, err := pm.db.ExecContext(ctx, viewSQL); err != nil {
			return fmt.Errorf("failed to create view %d: %w", i+1, err)
		}
	}

	logger.Info("database views created successfully")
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
		INSERT INTO everstack.api_keys (id, name, hash, type, user_id, org_id, created_at, updated_at, revoked)
		VALUES ($1,$2,$3,$4,$5,$6,$7::timestamptz,$8::timestamptz,FALSE)
		ON CONFLICT (id) DO UPDATE SET name=EXCLUDED.name, hash=EXCLUDED.hash, type=EXCLUDED.type, user_id=EXCLUDED.user_id, org_id=EXCLUDED.org_id, updated_at=EXCLUDED.updated_at, revoked=FALSE, revoked_at=NULL
	`, payload["id"], payload["name"], payload["hash"], payload["type"], payload["user_id"], payload["org_id"], payload["created_at"], payload["updated_at"])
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
