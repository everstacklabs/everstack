package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/everstacklabs/everstack/internal/inferenceusage"
	"github.com/everstacklabs/everstack/internal/usage"
	"github.com/jmoiron/sqlx"
)

// AgentTurnCompleted is the durable turn event. ModelCalls is absent on
// pre-migration events. Never reconstruct its prices from mutable settings.
type AgentTurnCompleted struct {
	TenantID              string                `json:"tenant_id,omitempty"`
	ID                    string                `json:"id"`
	SessionID             string                `json:"session_id"`
	TurnNumber            int32                 `json:"turn_number"`
	ExpectedTurnCount     int32                 `json:"expected_turn_count"`
	Status                string                `json:"status"`
	UserInput             string                `json:"user_input"`
	AssistantOutput       string                `json:"assistant_output"`
	ToolCalls             json.RawMessage       `json:"tool_calls"`
	Timeline              json.RawMessage       `json:"timeline,omitempty"`
	PromptTokens          int                   `json:"prompt_tokens"`
	CompletionTokens      int                   `json:"completion_tokens"`
	TotalTokens           int                   `json:"total_tokens"`
	CacheReadInputTokens  int                   `json:"cache_read_input_tokens"`
	CacheWriteInputTokens int                   `json:"cache_write_input_tokens"`
	ModelCalls            []inferenceusage.Call `json:"model_calls,omitempty"`
	LatencyMs             int64                 `json:"latency_ms"`
	Error                 string                `json:"error"`
	CreatedAt             time.Time             `json:"created_at"`
	CompletedAt           time.Time             `json:"completed_at"`
}

func (t *AgentTurnCompleted) normalizeUsage() (inferenceusage.Total, error) {
	if len(t.ModelCalls) == 0 {
		total := inferenceusage.Total{Input: t.PromptTokens, Output: t.CompletionTokens, CacheRead: t.CacheReadInputTokens, CacheWrite: t.CacheWriteInputTokens}
		if t.TotalTokens == 0 {
			t.TotalTokens = total.Input + total.Output
		}
		if t.TotalTokens > 0 || total.Input+total.Output > 0 {
			total.Unpriced = 1
		}
		return total, nil
	}
	var recorder inferenceusage.Recorder
	for _, c := range t.ModelCalls {
		if c.ID == "" {
			return inferenceusage.Total{}, fmt.Errorf("agent turn call missing attempt ID")
		}
	}
	recorder.Add(t.ModelCalls...)
	t.ModelCalls = recorder.Calls()
	total := inferenceusage.Sum(t.ModelCalls)
	t.PromptTokens, t.CompletionTokens = total.Input, total.Output
	t.CacheReadInputTokens, t.CacheWriteInputTokens = total.CacheRead, total.CacheWrite
	t.TotalTokens = total.Input + total.Output
	return total, nil
}

func (pm *ProjectionManager) handleAgentTurnCompleted(ctx context.Context, event Event) error {
	var t AgentTurnCompleted
	if err := json.Unmarshal(event.Payload, &t); err != nil {
		return fmt.Errorf("decode agent.turn.completed: %w", err)
	}
	if pm.db == nil {
		return nil
	}
	if len(t.ToolCalls) == 0 || string(t.ToolCalls) == "null" {
		t.ToolCalls = json.RawMessage("[]")
	}
	if string(t.Timeline) == "null" {
		t.Timeline = nil
	}
	if t.CompletedAt.IsZero() {
		t.CompletedAt = time.Unix(event.CreatedAt, 0).UTC()
	}
	if t.CreatedAt.IsZero() {
		t.CreatedAt = t.CompletedAt
	}
	total, err := t.normalizeUsage()
	if err != nil {
		return err
	}
	var calls []byte
	if len(t.ModelCalls) > 0 {
		if calls, err = json.Marshal(t.ModelCalls); err != nil {
			return err
		}
	}

	tx, err := pm.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Lock before inserting any turn. The later recount gets a fresh snapshot
	// including every turn committed by the preceding holder of this lock.
	var tenant string
	if err := tx.GetContext(ctx, &tenant, `SELECT tenant_id::text FROM agent_sessions WHERE id=$1 AND ($2='' OR tenant_id::text=$2) FOR UPDATE`, t.SessionID, t.TenantID); err != nil {
		return fmt.Errorf("lock agent session: %w", err)
	}
	err = tx.QueryRowContext(ctx, `
		INSERT INTO agent_session_turns (
			id, session_id, turn_number, status, user_input, assistant_output, tool_calls,
			prompt_tokens, completion_tokens, total_tokens, cache_read_input_tokens, cache_write_input_tokens,
			latency_ms, error, created_at, completed_at, timeline, model_calls
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18)
		ON CONFLICT (session_id, turn_number) DO UPDATE SET
			status=EXCLUDED.status, user_input=EXCLUDED.user_input, assistant_output=EXCLUDED.assistant_output,
			tool_calls=EXCLUDED.tool_calls, prompt_tokens=EXCLUDED.prompt_tokens, completion_tokens=EXCLUDED.completion_tokens,
			total_tokens=EXCLUDED.total_tokens, cache_read_input_tokens=EXCLUDED.cache_read_input_tokens,
			cache_write_input_tokens=EXCLUDED.cache_write_input_tokens, latency_ms=EXCLUDED.latency_ms, error=EXCLUDED.error,
			completed_at=EXCLUDED.completed_at, timeline=COALESCE(EXCLUDED.timeline, agent_session_turns.timeline),
			model_calls=EXCLUDED.model_calls
		WHERE agent_session_turns.completed_at IS NULL
		   OR EXCLUDED.completed_at > agent_session_turns.completed_at
		   OR (EXCLUDED.completed_at=agent_session_turns.completed_at
		       AND agent_session_turns.model_calls IS NULL AND EXCLUDED.model_calls IS NOT NULL)
		RETURNING id::text, created_at`,
		t.ID, t.SessionID, t.TurnNumber, t.Status, t.UserInput, t.AssistantOutput, []byte(t.ToolCalls),
		t.PromptTokens, t.CompletionTokens, t.TotalTokens, t.CacheReadInputTokens, t.CacheWriteInputTokens,
		t.LatencyMs, t.Error, t.CreatedAt, t.CompletedAt, []byte(t.Timeline), calls).Scan(&t.ID, &t.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // Stale or replayed checkpoint.
	}
	if err != nil {
		return fmt.Errorf("upsert agent turn: %w", err)
	}
	if err := RecountSessionTx(ctx, tx, t.SessionID); err != nil {
		return err
	}
	provider, model := inferenceusage.Identity(t.ModelCalls)
	ref := fmt.Sprintf("%s:%d", t.SessionID, t.TurnNumber)
	err = usage.ProjectAgentTurnTx(ctx, tx, usage.BillingUsageRecord{
		IdempotencyKey: "agent-turn:" + ref, TenantID: tenant, ResourceType: "agent_session", ResourceID: t.SessionID,
		SourceType: "agent.turn.completed", SourceRef: ref, MetricType: "agent.tokens",
		Quantity: float64(t.TotalTokens), Unit: "tokens", CostUSD: total.USD,
		PeriodStart: &t.CreatedAt, PeriodEnd: &t.CompletedAt,
		Metadata: map[string]any{
			"turn_id": t.ID, "turn_number": t.TurnNumber, "status": t.Status, "latency_ms": t.LatencyMs,
			"provider": provider, "model": model, "model_calls": t.ModelCalls,
			"pricing_status": total.PricingStatus(), "unpriced_calls": total.Unpriced,
			"prompt_tokens": total.Input, "completion_tokens": total.Output, "total_tokens": t.TotalTokens,
			"cache_read_input_tokens": total.CacheRead, "cache_write_input_tokens": total.CacheWrite,
			"cache_write_1h_input_tokens": total.CacheWrite1h,
		},
	})
	if err != nil {
		return fmt.Errorf("project agent usage: %w", err)
	}
	return tx.Commit()
}

// RecountSessionTx is called after changing a turn with its parent session
// locked. Gaps and corrections must not inflate the count or drop tokens.
func RecountSessionTx(ctx context.Context, tx *sqlx.Tx, sessionID string) error {
	_, err := tx.ExecContext(ctx, `UPDATE agent_sessions SET (turn_count,total_tokens)=(
		SELECT count(*), COALESCE(sum(total_tokens), 0) FROM agent_session_turns WHERE session_id=$1
	), updated_at=NOW() WHERE id=$1`, sessionID)
	return err
}
