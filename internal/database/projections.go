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

	// Functions projections
	if err := pm.bus.Subscribe(
		"function-created-projection",
		"function.created",
		"functions",
		pm.handleFunctionCreated,
	); err != nil {
		return err
	}
	if err := pm.bus.Subscribe(
		"function-updated-projection",
		"function.updated",
		"functions",
		pm.handleFunctionUpdated,
	); err != nil {
		return err
	}
	if err := pm.bus.Subscribe(
		"function-deleted-projection",
		"function.deleted",
		"functions",
		pm.handleFunctionDeleted,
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

// handleFunctionCreated inserts a new function row.
func (pm *ProjectionManager) handleFunctionCreated(ctx context.Context, event Event) error {
	var payload map[string]interface{}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("failed to unmarshal function created: %w", err)
	}
	if pm.db == nil {
		return nil
	}

	// Extract webhook config if present
	var webhookURL, webhookMethod *string
	var webhookHeaders []byte
	var webhookTimeoutMs *int32
	if webhook, ok := payload["webhook"].(map[string]interface{}); ok {
		if url, ok := webhook["url"].(string); ok {
			webhookURL = &url
		}
		if method, ok := webhook["method"].(string); ok {
			webhookMethod = &method
		}
		if headers, ok := webhook["headers"].(map[string]interface{}); ok {
			webhookHeaders, _ = json.Marshal(headers)
		}
		if timeout, ok := webhook["timeout_ms"].(float64); ok {
			t := int32(timeout)
			webhookTimeoutMs = &t
		}
	}

	// Extract proxy config if present
	var proxyBaseURL, proxyPath, proxyMethod *string
	var proxyQueryMapping, proxyHeaderMapping, proxyBodyMapping, proxyResponseMapping []byte
	if proxy, ok := payload["proxy"].(map[string]interface{}); ok {
		if baseURL, ok := proxy["base_url"].(string); ok {
			proxyBaseURL = &baseURL
		}
		if path, ok := proxy["path"].(string); ok {
			proxyPath = &path
		}
		if method, ok := proxy["method"].(string); ok {
			proxyMethod = &method
		}
		if qm, ok := proxy["query_mapping"].(map[string]interface{}); ok {
			proxyQueryMapping, _ = json.Marshal(qm)
		}
		if hm, ok := proxy["header_mapping"].(map[string]interface{}); ok {
			proxyHeaderMapping, _ = json.Marshal(hm)
		}
		if bm, ok := proxy["body_mapping"].(map[string]interface{}); ok {
			proxyBodyMapping, _ = json.Marshal(bm)
		}
		if rm, ok := proxy["response_mapping"].(map[string]interface{}); ok {
			proxyResponseMapping, _ = json.Marshal(rm)
		}
	}

	// Extract isolated config if present (Phase 2)
	var runtime, code *string
	var packages []string
	if isolated, ok := payload["isolated"].(map[string]interface{}); ok {
		if r, ok := isolated["runtime"].(string); ok {
			runtime = &r
		}
		if c, ok := isolated["code"].(string); ok {
			code = &c
		}
		if pkgs, ok := isolated["packages"].([]interface{}); ok {
			for _, p := range pkgs {
				if ps, ok := p.(string); ok {
					packages = append(packages, ps)
				}
			}
		}
	}

	// Marshal parameters
	var parametersJSON []byte
	if params, ok := payload["parameters"].(map[string]interface{}); ok {
		parametersJSON, _ = json.Marshal(params)
	} else {
		parametersJSON = []byte("{}")
	}

	_, err := pm.db.ExecContext(ctx, `
		INSERT INTO everstack.functions (
			id, tenant_id, name, description, mode, parameters,
			webhook_url, webhook_method, webhook_headers, webhook_timeout_ms,
			proxy_base_url, proxy_path, proxy_method, proxy_query_mapping, proxy_header_mapping, proxy_body_mapping, proxy_response_mapping,
			runtime, code, packages,
			timeout_ms, memory_mb, max_retries, enabled, created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, $8, $9, $10,
			$11, $12, $13, $14, $15, $16, $17,
			$18, $19, $20,
			$21, $22, $23, $24, $25::timestamptz, $26::timestamptz
		)
		ON CONFLICT (id) DO UPDATE SET
			name=EXCLUDED.name, description=EXCLUDED.description, mode=EXCLUDED.mode, parameters=EXCLUDED.parameters,
			webhook_url=EXCLUDED.webhook_url, webhook_method=EXCLUDED.webhook_method, webhook_headers=EXCLUDED.webhook_headers, webhook_timeout_ms=EXCLUDED.webhook_timeout_ms,
			proxy_base_url=EXCLUDED.proxy_base_url, proxy_path=EXCLUDED.proxy_path, proxy_method=EXCLUDED.proxy_method,
			proxy_query_mapping=EXCLUDED.proxy_query_mapping, proxy_header_mapping=EXCLUDED.proxy_header_mapping, proxy_body_mapping=EXCLUDED.proxy_body_mapping, proxy_response_mapping=EXCLUDED.proxy_response_mapping,
			runtime=EXCLUDED.runtime, code=EXCLUDED.code, packages=EXCLUDED.packages,
			timeout_ms=EXCLUDED.timeout_ms, memory_mb=EXCLUDED.memory_mb, max_retries=EXCLUDED.max_retries, enabled=EXCLUDED.enabled, updated_at=EXCLUDED.updated_at
	`,
		payload["id"], payload["tenant_id"], payload["name"], payload["description"], payload["mode"], parametersJSON,
		webhookURL, webhookMethod, webhookHeaders, webhookTimeoutMs,
		proxyBaseURL, proxyPath, proxyMethod, proxyQueryMapping, proxyHeaderMapping, proxyBodyMapping, proxyResponseMapping,
		runtime, code, packages,
		payload["timeout_ms"], payload["memory_mb"], payload["max_retries"], payload["enabled"], payload["created_at"], payload["updated_at"],
	)
	return err
}

// handleFunctionUpdated updates an existing function row.
func (pm *ProjectionManager) handleFunctionUpdated(ctx context.Context, event Event) error {
	var payload map[string]interface{}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("failed to unmarshal function updated: %w", err)
	}
	if pm.db == nil {
		return nil
	}

	// Build dynamic update query based on which fields are present
	setClauses := []string{"updated_at = $2::timestamptz"}
	args := []interface{}{payload["id"], payload["updated_at"]}
	argIndex := 3

	if name, ok := payload["name"]; ok {
		setClauses = append(setClauses, fmt.Sprintf("name = $%d", argIndex))
		args = append(args, name)
		argIndex++
	}
	if desc, ok := payload["description"]; ok {
		setClauses = append(setClauses, fmt.Sprintf("description = $%d", argIndex))
		args = append(args, desc)
		argIndex++
	}
	if mode, ok := payload["mode"]; ok {
		setClauses = append(setClauses, fmt.Sprintf("mode = $%d", argIndex))
		args = append(args, mode)
		argIndex++
	}
	if params, ok := payload["parameters"].(map[string]interface{}); ok {
		paramsJSON, _ := json.Marshal(params)
		setClauses = append(setClauses, fmt.Sprintf("parameters = $%d", argIndex))
		args = append(args, paramsJSON)
		argIndex++
	}
	if enabled, ok := payload["enabled"]; ok {
		setClauses = append(setClauses, fmt.Sprintf("enabled = $%d", argIndex))
		args = append(args, enabled)
		argIndex++
	}
	if timeoutMs, ok := payload["timeout_ms"]; ok {
		setClauses = append(setClauses, fmt.Sprintf("timeout_ms = $%d", argIndex))
		args = append(args, timeoutMs)
		argIndex++
	}
	if memoryMB, ok := payload["memory_mb"]; ok {
		setClauses = append(setClauses, fmt.Sprintf("memory_mb = $%d", argIndex))
		args = append(args, memoryMB)
		argIndex++
	}
	if maxRetries, ok := payload["max_retries"]; ok {
		setClauses = append(setClauses, fmt.Sprintf("max_retries = $%d", argIndex))
		args = append(args, maxRetries)
		argIndex++
	}

	// Handle webhook config update
	if webhook, ok := payload["webhook"].(map[string]interface{}); ok {
		if url, ok := webhook["url"].(string); ok {
			setClauses = append(setClauses, fmt.Sprintf("webhook_url = $%d", argIndex))
			args = append(args, url)
			argIndex++
		}
		if method, ok := webhook["method"].(string); ok {
			setClauses = append(setClauses, fmt.Sprintf("webhook_method = $%d", argIndex))
			args = append(args, method)
			argIndex++
		}
		if headers, ok := webhook["headers"].(map[string]interface{}); ok {
			headersJSON, _ := json.Marshal(headers)
			setClauses = append(setClauses, fmt.Sprintf("webhook_headers = $%d", argIndex))
			args = append(args, headersJSON)
			argIndex++
		}
		if timeout, ok := webhook["timeout_ms"].(float64); ok {
			setClauses = append(setClauses, fmt.Sprintf("webhook_timeout_ms = $%d", argIndex))
			args = append(args, int32(timeout))
			argIndex++
		}
	}

	// Handle proxy config update
	if proxy, ok := payload["proxy"].(map[string]interface{}); ok {
		if baseURL, ok := proxy["base_url"].(string); ok {
			setClauses = append(setClauses, fmt.Sprintf("proxy_base_url = $%d", argIndex))
			args = append(args, baseURL)
			argIndex++
		}
		if path, ok := proxy["path"].(string); ok {
			setClauses = append(setClauses, fmt.Sprintf("proxy_path = $%d", argIndex))
			args = append(args, path)
			argIndex++
		}
		if method, ok := proxy["method"].(string); ok {
			setClauses = append(setClauses, fmt.Sprintf("proxy_method = $%d", argIndex))
			args = append(args, method)
			argIndex++
		}
		if qm, ok := proxy["query_mapping"].(map[string]interface{}); ok {
			qmJSON, _ := json.Marshal(qm)
			setClauses = append(setClauses, fmt.Sprintf("proxy_query_mapping = $%d", argIndex))
			args = append(args, qmJSON)
			argIndex++
		}
		if hm, ok := proxy["header_mapping"].(map[string]interface{}); ok {
			hmJSON, _ := json.Marshal(hm)
			setClauses = append(setClauses, fmt.Sprintf("proxy_header_mapping = $%d", argIndex))
			args = append(args, hmJSON)
			argIndex++
		}
		if bm, ok := proxy["body_mapping"].(map[string]interface{}); ok {
			bmJSON, _ := json.Marshal(bm)
			setClauses = append(setClauses, fmt.Sprintf("proxy_body_mapping = $%d", argIndex))
			args = append(args, bmJSON)
			argIndex++
		}
		if rm, ok := proxy["response_mapping"].(map[string]interface{}); ok {
			rmJSON, _ := json.Marshal(rm)
			setClauses = append(setClauses, fmt.Sprintf("proxy_response_mapping = $%d", argIndex))
			args = append(args, rmJSON)
			argIndex++
		}
	}

	// Handle isolated config update (Phase 2)
	if isolated, ok := payload["isolated"].(map[string]interface{}); ok {
		if runtime, ok := isolated["runtime"].(string); ok {
			setClauses = append(setClauses, fmt.Sprintf("runtime = $%d", argIndex))
			args = append(args, runtime)
			argIndex++
		}
		if code, ok := isolated["code"].(string); ok {
			setClauses = append(setClauses, fmt.Sprintf("code = $%d", argIndex))
			args = append(args, code)
			argIndex++
		}
		if pkgs, ok := isolated["packages"].([]interface{}); ok {
			var packages []string
			for _, p := range pkgs {
				if ps, ok := p.(string); ok {
					packages = append(packages, ps)
				}
			}
			setClauses = append(setClauses, fmt.Sprintf("packages = $%d", argIndex))
			args = append(args, packages)
			argIndex++
		}
	}

	query := fmt.Sprintf("UPDATE everstack.functions SET %s WHERE id = $1 AND tenant_id = $%d",
		joinStrings(setClauses, ", "), argIndex)
	args = append(args, payload["tenant_id"])

	_, err := pm.db.ExecContext(ctx, query, args...)
	return err
}

// handleFunctionDeleted removes a function row.
func (pm *ProjectionManager) handleFunctionDeleted(ctx context.Context, event Event) error {
	var payload map[string]interface{}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("failed to unmarshal function deleted: %w", err)
	}
	if pm.db == nil {
		return nil
	}

	_, err := pm.db.ExecContext(ctx, `
		DELETE FROM everstack.functions WHERE id = $1 AND tenant_id = $2
	`, payload["id"], payload["tenant_id"])
	return err
}

// joinStrings joins strings with a separator (helper function).
func joinStrings(strs []string, sep string) string {
	if len(strs) == 0 {
		return ""
	}
	result := strs[0]
	for i := 1; i < len(strs); i++ {
		result += sep + strs[i]
	}
	return result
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
