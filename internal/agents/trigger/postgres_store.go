package trigger

import (
	"context"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"
)

// PostgresStore implements Store using PostgreSQL.
type PostgresStore struct {
	db *sqlx.DB
}

// NewPostgresStore creates a new Postgres-backed trigger store.
func NewPostgresStore(db *sqlx.DB) *PostgresStore {
	return &PostgresStore{db: db}
}

// ─── CRUD ─────────────────────────────────────────────────────────────

func (s *PostgresStore) CreateTrigger(ctx context.Context, t *Trigger) error {
	q := `
		INSERT INTO everstack.agent_triggers (
			tenant_id, agent_id, name, trigger_type, enabled,
			cron_expression, cron_timezone,
			webhook_secret_hash, webhook_path,
			event_source_agent_id, event_type, event_filter,
			input_template, max_retries, retry_delay_seconds, timeout_seconds, max_concurrent
		) VALUES (
			$1, $2, $3, $4, $5,
			NULLIF($6, ''), NULLIF($7, ''),
			NULLIF($8, ''), NULLIF($9, ''),
			NULLIF($10, '')::UUID, NULLIF($11, ''), $12,
			$13, $14, $15, $16, $17
		) RETURNING id, created_at, updated_at`

	return s.db.QueryRowxContext(ctx, q,
		t.TenantID, t.AgentID, t.Name, t.Type, t.Enabled,
		t.CronExpression, t.CronTimezone,
		t.WebhookSecretHash, t.WebhookPath,
		t.EventSourceAgentID, t.EventType, t.EventFilter,
		t.InputTemplate, t.MaxRetries, t.RetryDelaySeconds, t.TimeoutSeconds, t.MaxConcurrent,
	).Scan(&t.ID, &t.CreatedAt, &t.UpdatedAt)
}

func (s *PostgresStore) GetTrigger(ctx context.Context, id string) (*Trigger, error) {
	var t Trigger
	q := `SELECT * FROM everstack.agent_triggers WHERE id = $1`
	if err := s.db.GetContext(ctx, &t, q, id); err != nil {
		return nil, fmt.Errorf("get trigger: %w", err)
	}
	return &t, nil
}

func (s *PostgresStore) ListTriggers(ctx context.Context, agentID, tenantID string) ([]*Trigger, error) {
	var triggers []*Trigger
	q := `SELECT * FROM everstack.agent_triggers WHERE agent_id = $1 AND tenant_id = $2 ORDER BY created_at DESC`
	if err := s.db.SelectContext(ctx, &triggers, q, agentID, tenantID); err != nil {
		return nil, fmt.Errorf("list triggers: %w", err)
	}
	return triggers, nil
}

func (s *PostgresStore) UpdateTrigger(ctx context.Context, t *Trigger) error {
	q := `
		UPDATE everstack.agent_triggers SET
			name = $2,
			enabled = $3,
			cron_expression = NULLIF($4, ''),
			cron_timezone = NULLIF($5, ''),
			webhook_path = NULLIF($6, ''),
			event_source_agent_id = NULLIF($7, '')::UUID,
			event_type = NULLIF($8, ''),
			event_filter = $9,
			input_template = $10,
			max_retries = $11,
			retry_delay_seconds = $12,
			timeout_seconds = $13,
			max_concurrent = $14,
			updated_at = NOW()
		WHERE id = $1
		RETURNING updated_at`
	return s.db.QueryRowxContext(ctx, q,
		t.ID, t.Name, t.Enabled,
		t.CronExpression, t.CronTimezone,
		t.WebhookPath,
		t.EventSourceAgentID, t.EventType, t.EventFilter,
		t.InputTemplate, t.MaxRetries, t.RetryDelaySeconds, t.TimeoutSeconds, t.MaxConcurrent,
	).Scan(&t.UpdatedAt)
}

func (s *PostgresStore) DeleteTrigger(ctx context.Context, id string) error {
	q := `DELETE FROM everstack.agent_triggers WHERE id = $1`
	_, err := s.db.ExecContext(ctx, q, id)
	return err
}

// ─── Cron Queries ─────────────────────────────────────────────────────

func (s *PostgresStore) ListEnabledCronTriggers(ctx context.Context) ([]*Trigger, error) {
	var triggers []*Trigger
	q := `SELECT * FROM everstack.agent_triggers WHERE trigger_type = 'cron' AND enabled = TRUE AND circuit_state != 'open'`
	if err := s.db.SelectContext(ctx, &triggers, q); err != nil {
		return nil, fmt.Errorf("list cron triggers: %w", err)
	}
	return triggers, nil
}

// ─── Webhook Queries ──────────────────────────────────────────────────

func (s *PostgresStore) GetTriggerByWebhookPath(ctx context.Context, path string) (*Trigger, error) {
	var t Trigger
	q := `SELECT * FROM everstack.agent_triggers WHERE webhook_path = $1 AND trigger_type = 'webhook' AND enabled = TRUE`
	if err := s.db.GetContext(ctx, &t, q, path); err != nil {
		return nil, fmt.Errorf("get trigger by webhook path: %w", err)
	}
	return &t, nil
}

// ─── Event Queries ────────────────────────────────────────────────────

func (s *PostgresStore) ListEventTriggers(ctx context.Context, sourceAgentID, eventType string) ([]*Trigger, error) {
	var triggers []*Trigger
	q := `SELECT * FROM everstack.agent_triggers
		WHERE trigger_type = 'event' AND enabled = TRUE AND circuit_state != 'open'
		AND event_source_agent_id = $1::UUID AND event_type = $2`
	if err := s.db.SelectContext(ctx, &triggers, q, sourceAgentID, eventType); err != nil {
		return nil, fmt.Errorf("list event triggers: %w", err)
	}
	return triggers, nil
}

// ─── Circuit Breaker ──────────────────────────────────────────────────

func (s *PostgresStore) IncrementFailures(ctx context.Context, id string) (int, error) {
	var count int
	q := `UPDATE everstack.agent_triggers SET consecutive_failures = consecutive_failures + 1, updated_at = NOW()
		WHERE id = $1 RETURNING consecutive_failures`
	if err := s.db.QueryRowxContext(ctx, q, id).Scan(&count); err != nil {
		return 0, fmt.Errorf("increment failures: %w", err)
	}
	return count, nil
}

func (s *PostgresStore) ResetFailures(ctx context.Context, id string) error {
	q := `UPDATE everstack.agent_triggers SET consecutive_failures = 0, updated_at = NOW() WHERE id = $1`
	_, err := s.db.ExecContext(ctx, q, id)
	return err
}

func (s *PostgresStore) OpenCircuit(ctx context.Context, id string) error {
	q := `UPDATE everstack.agent_triggers SET circuit_state = 'open', circuit_opened_at = NOW(), updated_at = NOW() WHERE id = $1`
	_, err := s.db.ExecContext(ctx, q, id)
	return err
}

func (s *PostgresStore) HalfOpenCircuit(ctx context.Context, id string) error {
	q := `UPDATE everstack.agent_triggers SET circuit_state = 'half_open', updated_at = NOW() WHERE id = $1`
	_, err := s.db.ExecContext(ctx, q, id)
	return err
}

func (s *PostgresStore) CloseCircuit(ctx context.Context, id string) error {
	q := `UPDATE everstack.agent_triggers SET circuit_state = 'closed', consecutive_failures = 0, circuit_opened_at = NULL, updated_at = NOW() WHERE id = $1`
	_, err := s.db.ExecContext(ctx, q, id)
	return err
}

// ─── Executions ───────────────────────────────────────────────────────

func (s *PostgresStore) RecordExecution(ctx context.Context, e *Execution) error {
	q := `
		INSERT INTO everstack.agent_trigger_executions (
			tenant_id, trigger_id, session_id, status, trigger_payload,
			input_rendered, attempt
		) VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, started_at`
	return s.db.QueryRowxContext(ctx, q,
		e.TenantID, e.TriggerID, e.SessionID, e.Status, e.TriggerPayload,
		e.InputRendered, e.Attempt,
	).Scan(&e.ID, &e.StartedAt)
}

func (s *PostgresStore) CompleteExecution(ctx context.Context, id string, status ExecutionStatus, output, errorMsg string, durationMs int) error {
	now := time.Now()
	q := `
		UPDATE everstack.agent_trigger_executions SET
			status = $2,
			output_preview = $3,
			error_message = NULLIF($4, ''),
			duration_ms = $5,
			completed_at = $6
		WHERE id = $1`
	_, err := s.db.ExecContext(ctx, q, id, status, output, errorMsg, durationMs, now)
	return err
}

func (s *PostgresStore) ListExecutions(ctx context.Context, triggerID string, limit, offset int) ([]*Execution, int, error) {
	if limit <= 0 {
		limit = 50
	}

	var total int
	countQ := `SELECT COUNT(*) FROM everstack.agent_trigger_executions WHERE trigger_id = $1`
	if err := s.db.GetContext(ctx, &total, countQ, triggerID); err != nil {
		return nil, 0, fmt.Errorf("count executions: %w", err)
	}

	var executions []*Execution
	q := `SELECT * FROM everstack.agent_trigger_executions WHERE trigger_id = $1 ORDER BY started_at DESC LIMIT $2 OFFSET $3`
	if err := s.db.SelectContext(ctx, &executions, q, triggerID, limit, offset); err != nil {
		return nil, 0, fmt.Errorf("list executions: %w", err)
	}
	return executions, total, nil
}

func (s *PostgresStore) CountRunningExecutions(ctx context.Context, triggerID string) (int, error) {
	var count int
	q := `SELECT COUNT(*) FROM everstack.agent_trigger_executions WHERE trigger_id = $1 AND status IN ('pending', 'running')`
	if err := s.db.GetContext(ctx, &count, q, triggerID); err != nil {
		return 0, fmt.Errorf("count running executions: %w", err)
	}
	return count, nil
}
