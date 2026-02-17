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

	// Workflows projections
	if err := pm.bus.Subscribe(
		"workflow-created-projection",
		"workflow.created",
		"workflows",
		pm.handleWorkflowCreated,
	); err != nil {
		return err
	}
	if err := pm.bus.Subscribe(
		"workflow-updated-projection",
		"workflow.updated",
		"workflows",
		pm.handleWorkflowUpdated,
	); err != nil {
		return err
	}
	if err := pm.bus.Subscribe(
		"workflow-deleted-projection",
		"workflow.deleted",
		"workflows",
		pm.handleWorkflowDeleted,
	); err != nil {
		return err
	}

	// Agent definitions projections
	if err := pm.bus.Subscribe(
		"agent-created-projection",
		"agent.created",
		"agents",
		pm.handleAgentCreated,
	); err != nil {
		return err
	}
	if err := pm.bus.Subscribe(
		"agent-updated-projection",
		"agent.updated",
		"agents",
		pm.handleAgentUpdated,
	); err != nil {
		return err
	}
	if err := pm.bus.Subscribe(
		"agent-deleted-projection",
		"agent.deleted",
		"agents",
		pm.handleAgentDeleted,
	); err != nil {
		return err
	}

	// Agent session projections
	if err := pm.bus.Subscribe(
		"agent-session-created-projection",
		"agent.session.created",
		"agent-sessions",
		pm.handleAgentSessionCreated,
	); err != nil {
		return err
	}
	if err := pm.bus.Subscribe(
		"agent-session-completed-projection",
		"agent.session.completed",
		"agent-sessions",
		pm.handleAgentSessionCompleted,
	); err != nil {
		return err
	}
	if err := pm.bus.Subscribe(
		"agent-session-cancelled-projection",
		"agent.session.cancelled",
		"agent-sessions",
		pm.handleAgentSessionCancelled,
	); err != nil {
		return err
	}
	if err := pm.bus.Subscribe(
		"agent-turn-completed-projection",
		"agent.turn.completed",
		"agent-sessions",
		pm.handleAgentTurnCompleted,
	); err != nil {
		return err
	}

	// Agent approval review projection
	if err := pm.bus.Subscribe(
		"agent-approval-requested-projection",
		"agent.approval.requested",
		"agent-sessions",
		pm.handleAgentApprovalRequested,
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

	var dockerHost *string
	if isolated, ok := payload["isolated"].(map[string]interface{}); ok {
		if dh, ok := isolated["docker_host"].(string); ok && dh != "" {
			dockerHost = &dh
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
			timeout_ms, memory_mb, max_retries, enabled, created_at, updated_at, docker_host
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, $8, $9, $10,
			$11, $12, $13, $14, $15, $16, $17,
			$18, $19, $20,
			$21, $22, $23, $24, $25::timestamptz, $26::timestamptz, $27
		)
		ON CONFLICT (id) DO UPDATE SET
			name=EXCLUDED.name, description=EXCLUDED.description, mode=EXCLUDED.mode, parameters=EXCLUDED.parameters,
			webhook_url=EXCLUDED.webhook_url, webhook_method=EXCLUDED.webhook_method, webhook_headers=EXCLUDED.webhook_headers, webhook_timeout_ms=EXCLUDED.webhook_timeout_ms,
			proxy_base_url=EXCLUDED.proxy_base_url, proxy_path=EXCLUDED.proxy_path, proxy_method=EXCLUDED.proxy_method,
			proxy_query_mapping=EXCLUDED.proxy_query_mapping, proxy_header_mapping=EXCLUDED.proxy_header_mapping, proxy_body_mapping=EXCLUDED.proxy_body_mapping, proxy_response_mapping=EXCLUDED.proxy_response_mapping,
			runtime=EXCLUDED.runtime, code=EXCLUDED.code, packages=EXCLUDED.packages,
			timeout_ms=EXCLUDED.timeout_ms, memory_mb=EXCLUDED.memory_mb, max_retries=EXCLUDED.max_retries, enabled=EXCLUDED.enabled, updated_at=EXCLUDED.updated_at, docker_host=EXCLUDED.docker_host
	`,
		payload["id"], payload["tenant_id"], payload["name"], payload["description"], payload["mode"], parametersJSON,
		webhookURL, webhookMethod, webhookHeaders, webhookTimeoutMs,
		proxyBaseURL, proxyPath, proxyMethod, proxyQueryMapping, proxyHeaderMapping, proxyBodyMapping, proxyResponseMapping,
		runtime, code, packages,
		payload["timeout_ms"], payload["memory_mb"], payload["max_retries"], payload["enabled"], payload["created_at"], payload["updated_at"],
		dockerHost,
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
	if mode, ok := payload["mode"]; ok {
		setClauses = append(setClauses, fmt.Sprintf("mode = $%d", argIndex))
		args = append(args, mode)
		argIndex++
	}
	if maxSteps, ok := payload["max_steps"]; ok {
		setClauses = append(setClauses, fmt.Sprintf("max_steps = $%d", argIndex))
		args = append(args, maxSteps)
		argIndex++
	}
	if taskPermissionMode, ok := payload["task_permission_mode"]; ok {
		setClauses = append(setClauses, fmt.Sprintf("task_permission_mode = $%d", argIndex))
		args = append(args, taskPermissionMode)
		argIndex++
	}
	if hidden, ok := payload["hidden"]; ok {
		setClauses = append(setClauses, fmt.Sprintf("hidden = $%d", argIndex))
		args = append(args, hidden)
		argIndex++
	}
	if color, ok := payload["color"]; ok {
		setClauses = append(setClauses, fmt.Sprintf("color = $%d", argIndex))
		args = append(args, color)
		argIndex++
	}
	if workingDirectory, ok := payload["working_directory"]; ok {
		setClauses = append(setClauses, fmt.Sprintf("working_directory = $%d", argIndex))
		args = append(args, workingDirectory)
		argIndex++
	}
	if mentionAlias, ok := payload["mention_alias"]; ok {
		setClauses = append(setClauses, fmt.Sprintf("mention_alias = $%d", argIndex))
		args = append(args, mentionAlias)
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

	// Handle docker_host from isolated config
	if isolated, ok := payload["isolated"].(map[string]interface{}); ok {
		if dh, ok := isolated["docker_host"].(string); ok {
			setClauses = append(setClauses, fmt.Sprintf("docker_host = $%d", argIndex))
			args = append(args, dh)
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

// handleWorkflowCreated inserts a new workflow row.
func (pm *ProjectionManager) handleWorkflowCreated(ctx context.Context, event Event) error {
	var payload map[string]interface{}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("failed to unmarshal workflow created: %w", err)
	}
	if pm.db == nil {
		return nil
	}

	// Marshal JSONB fields
	nodesJSON, _ := json.Marshal(payload["nodes"])
	edgesJSON, _ := json.Marshal(payload["edges"])
	viewportJSON, _ := json.Marshal(payload["viewport"])

	_, err := pm.db.ExecContext(ctx, `
		INSERT INTO everstack.workflows (id, tenant_id, name, description, nodes, edges, viewport, enabled, version, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10::timestamptz, $11::timestamptz)
		ON CONFLICT (id) DO UPDATE SET
			name=EXCLUDED.name, description=EXCLUDED.description, nodes=EXCLUDED.nodes, edges=EXCLUDED.edges,
			viewport=EXCLUDED.viewport, enabled=EXCLUDED.enabled, version=EXCLUDED.version, updated_at=EXCLUDED.updated_at
	`,
		payload["id"], payload["tenant_id"], payload["name"], payload["description"],
		nodesJSON, edgesJSON, viewportJSON,
		payload["enabled"], payload["version"],
		payload["created_at"], payload["updated_at"],
	)
	return err
}

// handleWorkflowUpdated updates an existing workflow row.
func (pm *ProjectionManager) handleWorkflowUpdated(ctx context.Context, event Event) error {
	var payload map[string]interface{}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("failed to unmarshal workflow updated: %w", err)
	}
	if pm.db == nil {
		return nil
	}

	setClauses := []string{"updated_at = $2::timestamptz", "version = version + 1"}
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
	if nodes, ok := payload["nodes"]; ok {
		nodesJSON, _ := json.Marshal(nodes)
		setClauses = append(setClauses, fmt.Sprintf("nodes = $%d", argIndex))
		args = append(args, nodesJSON)
		argIndex++
	}
	if edges, ok := payload["edges"]; ok {
		edgesJSON, _ := json.Marshal(edges)
		setClauses = append(setClauses, fmt.Sprintf("edges = $%d", argIndex))
		args = append(args, edgesJSON)
		argIndex++
	}
	if viewport, ok := payload["viewport"]; ok {
		viewportJSON, _ := json.Marshal(viewport)
		setClauses = append(setClauses, fmt.Sprintf("viewport = $%d", argIndex))
		args = append(args, viewportJSON)
		argIndex++
	}
	if enabled, ok := payload["enabled"]; ok {
		setClauses = append(setClauses, fmt.Sprintf("enabled = $%d", argIndex))
		args = append(args, enabled)
		argIndex++
	}

	query := fmt.Sprintf("UPDATE everstack.workflows SET %s WHERE id = $1 AND tenant_id = $%d",
		joinStrings(setClauses, ", "), argIndex)
	args = append(args, payload["tenant_id"])

	_, err := pm.db.ExecContext(ctx, query, args...)
	return err
}

// handleWorkflowDeleted removes a workflow row.
func (pm *ProjectionManager) handleWorkflowDeleted(ctx context.Context, event Event) error {
	var payload map[string]interface{}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("failed to unmarshal workflow deleted: %w", err)
	}
	if pm.db == nil {
		return nil
	}

	_, err := pm.db.ExecContext(ctx, `
		DELETE FROM everstack.workflows WHERE id = $1 AND tenant_id = $2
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

// ============================================================================
// Agent Projections
// ============================================================================

// handleAgentCreated inserts a new agent definition row.
func (pm *ProjectionManager) handleAgentCreated(ctx context.Context, event Event) error {
	var payload map[string]interface{}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("failed to unmarshal agent.created: %w", err)
	}
	if pm.db == nil {
		return nil
	}

	// Marshal config JSONB
	var configJSON []byte
	if cfg, ok := payload["config"]; ok {
		configJSON, _ = json.Marshal(cfg)
	} else {
		configJSON = []byte("{}")
	}

	// Extract tools array
	var tools []string
	if toolsRaw, ok := payload["tools"].([]interface{}); ok {
		for _, t := range toolsRaw {
			if ts, ok := t.(string); ok {
				tools = append(tools, ts)
			}
		}
	}

	_, err := pm.db.ExecContext(ctx, `
		INSERT INTO everstack.agent_definitions (
			id, tenant_id, name, description, model, system_prompt, tools, config,
			max_turns, max_tool_calls_per_turn, mode, max_steps, task_permission_mode,
			hidden, color, working_directory, mention_alias, enabled, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19::timestamptz, $20::timestamptz)
		ON CONFLICT (id) DO UPDATE SET
			name=EXCLUDED.name, description=EXCLUDED.description, model=EXCLUDED.model,
			system_prompt=EXCLUDED.system_prompt, tools=EXCLUDED.tools, config=EXCLUDED.config,
			max_turns=EXCLUDED.max_turns, max_tool_calls_per_turn=EXCLUDED.max_tool_calls_per_turn,
			mode=EXCLUDED.mode, max_steps=EXCLUDED.max_steps,
			task_permission_mode=EXCLUDED.task_permission_mode, hidden=EXCLUDED.hidden,
			color=EXCLUDED.color, working_directory=EXCLUDED.working_directory,
			mention_alias=EXCLUDED.mention_alias,
			enabled=EXCLUDED.enabled, updated_at=EXCLUDED.updated_at
	`,
		payload["id"], payload["tenant_id"], payload["name"], payload["description"],
		payload["model"], payload["system_prompt"], tools, configJSON,
		payload["max_turns"], payload["max_tool_calls_per_turn"], payload["mode"], payload["max_steps"],
		payload["task_permission_mode"], payload["hidden"], payload["color"], payload["working_directory"],
		payload["mention_alias"], payload["enabled"], payload["created_at"], payload["updated_at"],
	)
	return err
}

// handleAgentUpdated updates an existing agent definition row.
func (pm *ProjectionManager) handleAgentUpdated(ctx context.Context, event Event) error {
	var payload map[string]interface{}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("failed to unmarshal agent.updated: %w", err)
	}
	if pm.db == nil {
		logger.Warn("handleAgentUpdated: db is nil, skipping projection")
		return nil
	}
	logger.WithFields(
		"agent_id", payload["id"],
		"has_config", payload["config"] != nil,
		"has_name", payload["name"] != nil,
	).Info("handleAgentUpdated: projecting agent update")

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
	if model, ok := payload["model"]; ok {
		setClauses = append(setClauses, fmt.Sprintf("model = $%d", argIndex))
		args = append(args, model)
		argIndex++
	}
	if sp, ok := payload["system_prompt"]; ok {
		setClauses = append(setClauses, fmt.Sprintf("system_prompt = $%d", argIndex))
		args = append(args, sp)
		argIndex++
	}
	if toolsRaw, ok := payload["tools"].([]interface{}); ok {
		var tools []string
		for _, t := range toolsRaw {
			if ts, ok := t.(string); ok {
				tools = append(tools, ts)
			}
		}
		setClauses = append(setClauses, fmt.Sprintf("tools = $%d", argIndex))
		args = append(args, tools)
		argIndex++
	}
	if cfg, ok := payload["config"]; ok {
		cfgJSON, _ := json.Marshal(cfg)
		setClauses = append(setClauses, fmt.Sprintf("config = $%d", argIndex))
		args = append(args, cfgJSON)
		argIndex++
	}
	if mt, ok := payload["max_turns"]; ok {
		setClauses = append(setClauses, fmt.Sprintf("max_turns = $%d", argIndex))
		args = append(args, mt)
		argIndex++
	}
	if mtc, ok := payload["max_tool_calls_per_turn"]; ok {
		setClauses = append(setClauses, fmt.Sprintf("max_tool_calls_per_turn = $%d", argIndex))
		args = append(args, mtc)
		argIndex++
	}
	if enabled, ok := payload["enabled"]; ok {
		setClauses = append(setClauses, fmt.Sprintf("enabled = $%d", argIndex))
		args = append(args, enabled)
		argIndex++
	}

	query := fmt.Sprintf("UPDATE everstack.agent_definitions SET %s WHERE id = $1 AND tenant_id = $%d",
		joinStrings(setClauses, ", "), argIndex)
	args = append(args, payload["tenant_id"])

	result, err := pm.db.ExecContext(ctx, query, args...)
	if err != nil {
		logger.WithFields(
			"agent_id", payload["id"],
			"error", err.Error(),
		).Error("handleAgentUpdated: SQL exec failed")
		return err
	}
	rowsAffected, _ := result.RowsAffected()
	logger.WithFields(
		"agent_id", payload["id"],
		"rows_affected", rowsAffected,
		"set_clauses", len(setClauses),
	).Info("handleAgentUpdated: projection complete")
	return nil
}

// handleAgentDeleted soft-deletes an agent definition by setting deleted_at.
// Sessions and turns are preserved for audit trail and history.
func (pm *ProjectionManager) handleAgentDeleted(ctx context.Context, event Event) error {
	var payload map[string]interface{}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("failed to unmarshal agent.deleted: %w", err)
	}
	if pm.db == nil {
		return nil
	}

	_, err := pm.db.ExecContext(ctx, `
		UPDATE everstack.agent_definitions
		SET deleted_at = $3::timestamptz, enabled = FALSE, updated_at = $3::timestamptz
		WHERE id = $1 AND tenant_id = $2 AND deleted_at IS NULL
	`, payload["id"], payload["tenant_id"], payload["deleted_at"])
	return err
}

// handleAgentSessionCreated inserts a new agent session row.
func (pm *ProjectionManager) handleAgentSessionCreated(ctx context.Context, event Event) error {
	var payload map[string]interface{}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("failed to unmarshal agent.session.created: %w", err)
	}
	if pm.db == nil {
		return nil
	}

	var metadataJSON []byte
	if md, ok := payload["metadata"]; ok {
		metadataJSON, _ = json.Marshal(md)
	} else {
		metadataJSON = []byte("{}")
	}

	_, err := pm.db.ExecContext(ctx, `
		INSERT INTO everstack.agent_sessions (
			id, tenant_id, agent_id, status, turn_count, total_tokens, metadata, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8::timestamptz, $9::timestamptz)
		ON CONFLICT (id) DO UPDATE SET
			status=EXCLUDED.status, updated_at=EXCLUDED.updated_at
	`,
		payload["id"], payload["tenant_id"], payload["agent_id"], payload["status"],
		payload["turn_count"], payload["total_tokens"], metadataJSON,
		payload["created_at"], payload["updated_at"],
	)
	return err
}

// handleAgentSessionCompleted updates session status to completed/failed.
func (pm *ProjectionManager) handleAgentSessionCompleted(ctx context.Context, event Event) error {
	var payload map[string]interface{}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("failed to unmarshal agent.session.completed: %w", err)
	}
	if pm.db == nil {
		return nil
	}

	_, err := pm.db.ExecContext(ctx, `
		UPDATE everstack.agent_sessions
		SET status = $2, updated_at = $3::timestamptz, completed_at = $4::timestamptz
		WHERE id = $1
	`, payload["session_id"], payload["status"], payload["updated_at"], payload["completed_at"])
	return err
}

// handleAgentSessionCancelled updates session status to cancelled.
func (pm *ProjectionManager) handleAgentSessionCancelled(ctx context.Context, event Event) error {
	var payload map[string]interface{}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("failed to unmarshal agent.session.cancelled: %w", err)
	}
	if pm.db == nil {
		return nil
	}

	_, err := pm.db.ExecContext(ctx, `
		UPDATE everstack.agent_sessions
		SET status = $2, updated_at = $3::timestamptz, completed_at = $4::timestamptz
		WHERE id = $1
	`, payload["session_id"], payload["status"], payload["updated_at"], payload["completed_at"])
	return err
}

// handleAgentApprovalRequested inserts an approval review row.
func (pm *ProjectionManager) handleAgentApprovalRequested(ctx context.Context, event Event) error {
	var payload map[string]interface{}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("failed to unmarshal agent.approval.requested: %w", err)
	}
	if pm.db == nil {
		return nil
	}

	var toolCallsJSON []byte
	if tc, ok := payload["tool_calls"]; ok {
		toolCallsJSON, _ = json.Marshal(tc)
	} else {
		toolCallsJSON = []byte("[]")
	}

	defaultAction := "deny"
	if da, ok := payload["default_action"].(string); ok && da != "" {
		defaultAction = da
	}

	_, err := pm.db.ExecContext(ctx, `
		INSERT INTO everstack.agent_approval_reviews (
			id, session_id, tenant_id, agent_id, turn_number, iteration,
			status, tool_calls, default_action, requested_at, expires_at, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, 'pending', $7, $8, $9::timestamptz, $10::timestamptz, NOW())
		ON CONFLICT (id) DO NOTHING
	`,
		payload["review_id"], payload["session_id"], payload["tenant_id"], payload["agent_id"],
		payload["turn_number"], payload["iteration"],
		toolCallsJSON, defaultAction,
		payload["requested_at"], payload["expires_at"],
	)
	return err
}

// handleAgentTurnCompleted inserts a turn row and updates session metrics.
func (pm *ProjectionManager) handleAgentTurnCompleted(ctx context.Context, event Event) error {
	var payload map[string]interface{}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("failed to unmarshal agent.turn.completed: %w", err)
	}
	if pm.db == nil {
		return nil
	}

	var toolCallsJSON []byte
	if tc, ok := payload["tool_calls"]; ok {
		toolCallsJSON, _ = json.Marshal(tc)
	} else {
		toolCallsJSON = []byte("[]")
	}

	// Insert turn
	_, err := pm.db.ExecContext(ctx, `
		INSERT INTO everstack.agent_session_turns (
			id, session_id, turn_number, status, user_input, assistant_output, tool_calls,
			prompt_tokens, completion_tokens, total_tokens, latency_ms, error, created_at, completed_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13::timestamptz, $14::timestamptz)
		ON CONFLICT (session_id, turn_number) DO UPDATE SET
			status=EXCLUDED.status, assistant_output=EXCLUDED.assistant_output, tool_calls=EXCLUDED.tool_calls,
			prompt_tokens=EXCLUDED.prompt_tokens, completion_tokens=EXCLUDED.completion_tokens,
			total_tokens=EXCLUDED.total_tokens, latency_ms=EXCLUDED.latency_ms, error=EXCLUDED.error,
			completed_at=EXCLUDED.completed_at
	`,
		payload["id"], payload["session_id"], payload["turn_number"], payload["status"],
		payload["user_input"], payload["assistant_output"], toolCallsJSON,
		payload["prompt_tokens"], payload["completion_tokens"], payload["total_tokens"],
		payload["latency_ms"], payload["error"],
		payload["created_at"], payload["completed_at"],
	)
	if err != nil {
		return err
	}

	// Update session metrics with optimistic concurrency guard.
	// Only increment turn_count if it matches the expected value to prevent
	// double-increments on event replay and reject concurrent duplicate turns.
	totalTokens := float64(0)
	if tt, ok := payload["total_tokens"].(float64); ok {
		totalTokens = tt
	}
	expectedTurnCount := float64(0)
	if etc, ok := payload["expected_turn_count"].(float64); ok {
		expectedTurnCount = etc
	}
	result, err := pm.db.ExecContext(ctx, `
		UPDATE everstack.agent_sessions
		SET turn_count = turn_count + 1,
		    total_tokens = total_tokens + $2,
		    updated_at = NOW()
		WHERE id = $1 AND turn_count = $3
	`, payload["session_id"], int32(totalTokens), int32(expectedTurnCount))
	if err != nil {
		return err
	}
	rowsAffected, _ := result.RowsAffected()
	if rowsAffected == 0 {
		logger.WithFields(
			"session_id", payload["session_id"],
			"expected_turn_count", int32(expectedTurnCount),
		).Warn("agent turn completed: session metric update skipped (concurrent turn or replay)")
	}
	return nil
}
