package runtime

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// BranchRecord represents a persisted conversation branch from parallel_tasks, spawn, or fork.
type BranchRecord struct {
	ID               string          `db:"id"`
	SessionID        string          `db:"session_id"`
	BatchID          *string         `db:"batch_id"` // nil for single spawns/forks
	TenantID         string          `db:"tenant_id"`
	AgentID          string          `db:"agent_id"`
	Source           string          `db:"source"` // "parallel_task", "spawn", "fork"
	Instruction      string          `db:"instruction"`
	Conclusion       string          `db:"conclusion"`
	Status           string          `db:"status"`
	Messages         json.RawMessage `db:"messages"` // serialized []gw.Message
	ToolCallsCount   int             `db:"tool_calls_count"`
	PromptTokens     int             `db:"prompt_tokens"`
	CompletionTokens int             `db:"completion_tokens"`
	TotalTokens      int             `db:"total_tokens"`
	DurationMs       int64           `db:"duration_ms"`
	CreatedAt        time.Time       `db:"created_at"`
	CompletedAt      *time.Time      `db:"completed_at"`
}

// BranchStore persists conversation branches to the database.
type BranchStore struct {
	db *sqlx.DB
}

// NewBranchStore creates a new BranchStore.
func NewBranchStore(db *sqlx.DB) *BranchStore {
	if db == nil {
		return nil
	}
	return &BranchStore{db: db}
}

// SaveBranch persists a branch record.
func (s *BranchStore) SaveBranch(ctx context.Context, b *BranchRecord) error {
	if s == nil || s.db == nil {
		return nil
	}

	now := time.Now()
	if b.CompletedAt == nil {
		b.CompletedAt = &now
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO everstack.agent_branches
			(id, session_id, batch_id, tenant_id, agent_id, source, instruction,
			 conclusion, status, messages, tool_calls_count, prompt_tokens,
			 completion_tokens, total_tokens, duration_ms, completed_at)
		VALUES ($1, $2, $3::uuid, $4::uuid, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
	`, b.ID, b.SessionID, b.BatchID, b.TenantID, b.AgentID, b.Source,
		b.Instruction, b.Conclusion, b.Status, b.Messages,
		b.ToolCallsCount, b.PromptTokens, b.CompletionTokens, b.TotalTokens,
		b.DurationMs, b.CompletedAt)
	if err != nil {
		logger.WithFields("error", err.Error(), "branch_id", b.ID, "source", b.Source).
			Warn("branch_store: failed to save branch")
	}
	return err
}

// GetBranch retrieves a branch by ID.
func (s *BranchStore) GetBranch(ctx context.Context, id string) (*BranchRecord, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	var b BranchRecord
	err := s.db.GetContext(ctx, &b, `
		SELECT id, session_id, batch_id, tenant_id, agent_id, source, instruction,
		       conclusion, status, messages, tool_calls_count, prompt_tokens,
		       completion_tokens, total_tokens, duration_ms, created_at, completed_at
		FROM everstack.agent_branches WHERE id = $1
	`, id)
	if err != nil {
		return nil, err
	}
	return &b, nil
}

// ListBySession returns all branches for a session, ordered by creation time.
func (s *BranchStore) ListBySession(ctx context.Context, sessionID string) ([]*BranchRecord, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	var branches []*BranchRecord
	err := s.db.SelectContext(ctx, &branches, `
		SELECT id, session_id, batch_id, tenant_id, agent_id, source, instruction,
		       conclusion, status, messages, tool_calls_count, prompt_tokens,
		       completion_tokens, total_tokens, duration_ms, created_at, completed_at
		FROM everstack.agent_branches WHERE session_id = $1 ORDER BY created_at
	`, sessionID)
	return branches, err
}

// ListByBatch returns all branches for a batch (parallel_tasks invocation).
func (s *BranchStore) ListByBatch(ctx context.Context, batchID string) ([]*BranchRecord, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	var branches []*BranchRecord
	err := s.db.SelectContext(ctx, &branches, `
		SELECT id, session_id, batch_id, tenant_id, agent_id, source, instruction,
		       conclusion, status, messages, tool_calls_count, prompt_tokens,
		       completion_tokens, total_tokens, duration_ms, created_at, completed_at
		FROM everstack.agent_branches WHERE batch_id = $1::uuid ORDER BY created_at
	`, batchID)
	return branches, err
}
