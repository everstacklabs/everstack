package memory

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
)

// PostgresStore implements Store using Postgres.
type PostgresStore struct {
	db *sqlx.DB
}

// NewPostgresStore creates a new Postgres-backed memory store.
func NewPostgresStore(db *sqlx.DB) *PostgresStore {
	return &PostgresStore{db: db}
}

func (s *PostgresStore) Save(ctx context.Context, m *AgentMemory) error {
	const q = `
		INSERT INTO everstack.agent_memories (
			tenant_id, agent_id, scope, user_id, memory_type, content,
			fact_key, confidence, source, source_session_id, source_turn_number,
			metadata, embedding_collection_id, is_active
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, $8, $9, $10, $11,
			$12, $13, $14
		) RETURNING id, created_at, updated_at`

	metadata := m.Metadata
	if metadata == nil {
		metadata = []byte("{}")
	}

	return s.db.QueryRowContext(ctx, q,
		m.TenantID, m.AgentID, m.Scope, m.UserID, m.MemoryType, m.Content,
		m.FactKey, m.Confidence, m.Source, m.SourceSessionID, m.SourceTurnNumber,
		metadata, m.EmbeddingCollectionID, m.IsActive,
	).Scan(&m.ID, &m.CreatedAt, &m.UpdatedAt)
}

func (s *PostgresStore) SaveBatch(ctx context.Context, memories []*AgentMemory) error {
	if len(memories) == 0 {
		return nil
	}

	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck

	const q = `
		INSERT INTO everstack.agent_memories (
			tenant_id, agent_id, scope, user_id, memory_type, content,
			fact_key, confidence, source, source_session_id, source_turn_number,
			metadata, embedding_collection_id, is_active
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, $8, $9, $10, $11,
			$12, $13, $14
		) RETURNING id, created_at, updated_at`

	for _, m := range memories {
		metadata := m.Metadata
		if metadata == nil {
			metadata = []byte("{}")
		}
		if err := tx.QueryRowContext(ctx, q,
			m.TenantID, m.AgentID, m.Scope, m.UserID, m.MemoryType, m.Content,
			m.FactKey, m.Confidence, m.Source, m.SourceSessionID, m.SourceTurnNumber,
			metadata, m.EmbeddingCollectionID, m.IsActive,
		).Scan(&m.ID, &m.CreatedAt, &m.UpdatedAt); err != nil {
			return fmt.Errorf("insert memory: %w", err)
		}
	}

	return tx.Commit()
}

func (s *PostgresStore) Get(ctx context.Context, id string) (*AgentMemory, error) {
	var m AgentMemory
	err := s.db.GetContext(ctx, &m,
		`SELECT * FROM everstack.agent_memories WHERE id = $1`, id)
	if err != nil {
		return nil, fmt.Errorf("get memory %s: %w", id, err)
	}
	return &m, nil
}

func (s *PostgresStore) List(ctx context.Context, opts ListOptions) ([]*AgentMemory, error) {
	where, args := buildWhereClause(opts)
	q := fmt.Sprintf(
		`SELECT * FROM everstack.agent_memories %s ORDER BY created_at DESC LIMIT $%d OFFSET $%d`,
		where, len(args)+1, len(args)+2,
	)
	limit := opts.Limit
	if limit <= 0 {
		limit = 50
	}
	args = append(args, limit, opts.Offset)

	var memories []*AgentMemory
	if err := s.db.SelectContext(ctx, &memories, q, args...); err != nil {
		return nil, fmt.Errorf("list memories: %w", err)
	}
	return memories, nil
}

func (s *PostgresStore) Count(ctx context.Context, opts ListOptions) (int64, error) {
	where, args := buildWhereClause(opts)
	q := fmt.Sprintf(`SELECT COUNT(*) FROM everstack.agent_memories %s`, where)

	var count int64
	if err := s.db.GetContext(ctx, &count, q, args...); err != nil {
		return 0, fmt.Errorf("count memories: %w", err)
	}
	return count, nil
}

func (s *PostgresStore) Deactivate(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE everstack.agent_memories SET is_active = FALSE, updated_at = NOW() WHERE id = $1`, id)
	return err
}

func (s *PostgresStore) Supersede(ctx context.Context, oldID, newID string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE everstack.agent_memories SET is_active = FALSE, superseded_by = $2, updated_at = NOW() WHERE id = $1`,
		oldID, newID)
	return err
}

func (s *PostgresStore) IncrementAccess(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	q, args, err := sqlx.In(
		`UPDATE everstack.agent_memories SET access_count = access_count + 1, last_accessed_at = $1, updated_at = $1 WHERE id IN (?)`,
		time.Now(),
	)
	if err != nil {
		return fmt.Errorf("build IN query: %w", err)
	}

	// sqlx.In uses ? placeholders; we need to rebind to $ for postgres.
	// But we need to handle this carefully since we have a $1 already.
	// Use a different approach: build manually.
	now := time.Now()
	placeholders := make([]string, len(ids))
	qArgs := []interface{}{now, now}
	for i, id := range ids {
		placeholders[i] = fmt.Sprintf("$%d", i+3)
		qArgs = append(qArgs, id)
	}
	_ = q
	_ = args

	query := fmt.Sprintf(
		`UPDATE everstack.agent_memories SET access_count = access_count + 1, last_accessed_at = $1, updated_at = $2 WHERE id IN (%s)`,
		strings.Join(placeholders, ","),
	)
	_, err = s.db.ExecContext(ctx, query, qArgs...)
	return err
}

func (s *PostgresStore) DeleteByAgent(ctx context.Context, agentID, tenantID string) error {
	_, err := s.db.ExecContext(ctx,
		`DELETE FROM everstack.agent_memories WHERE agent_id = $1 AND tenant_id = $2`,
		agentID, tenantID)
	return err
}

func (s *PostgresStore) Update(ctx context.Context, id string, content string, factKey *string, confidence float64) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE everstack.agent_memories SET content = $2, fact_key = $3, confidence = $4, updated_at = NOW() WHERE id = $1`,
		id, content, factKey, confidence)
	return err
}

func (s *PostgresStore) Delete(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx,
		`DELETE FROM everstack.agent_memories WHERE id = $1`, id)
	return err
}

func (s *PostgresStore) FindByFactKey(ctx context.Context, agentID, factKey string) (*AgentMemory, error) {
	var m AgentMemory
	err := s.db.GetContext(ctx, &m,
		`SELECT * FROM everstack.agent_memories WHERE agent_id = $1 AND fact_key = $2 AND is_active = TRUE LIMIT 1`,
		agentID, factKey)
	if err != nil {
		if err.Error() == "sql: no rows in result set" {
			return nil, nil
		}
		return nil, fmt.Errorf("find by fact key: %w", err)
	}
	return &m, nil
}

func (s *PostgresStore) UpsertSummary(ctx context.Context, m *AgentMemory) error {
	const q = `
		INSERT INTO everstack.agent_memories (
			tenant_id, agent_id, scope, user_id, memory_type, content,
			fact_key, confidence, source, source_session_id, source_turn_number,
			metadata, embedding_collection_id, is_active
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, $8, $9, $10, $11,
			$12, $13, $14
		)
		ON CONFLICT (agent_id, source_session_id) WHERE memory_type = 'session_summary' AND is_active = TRUE
		DO UPDATE SET content = EXCLUDED.content, updated_at = NOW()
		RETURNING id, created_at, updated_at`

	metadata := m.Metadata
	if metadata == nil {
		metadata = []byte("{}")
	}

	return s.db.QueryRowContext(ctx, q,
		m.TenantID, m.AgentID, m.Scope, m.UserID, m.MemoryType, m.Content,
		m.FactKey, m.Confidence, m.Source, m.SourceSessionID, m.SourceTurnNumber,
		metadata, m.EmbeddingCollectionID, m.IsActive,
	).Scan(&m.ID, &m.CreatedAt, &m.UpdatedAt)
}

func (s *PostgresStore) FindByContent(ctx context.Context, agentID string, memoryType MemoryType, content string) (*AgentMemory, error) {
	var m AgentMemory
	err := s.db.GetContext(ctx, &m,
		`SELECT * FROM everstack.agent_memories WHERE agent_id = $1 AND memory_type = $2 AND content = $3 AND is_active = TRUE LIMIT 1`,
		agentID, memoryType, content)
	if err != nil {
		if err.Error() == "sql: no rows in result set" {
			return nil, nil
		}
		return nil, fmt.Errorf("find by content: %w", err)
	}
	return &m, nil
}

// buildWhereClause constructs a WHERE clause from ListOptions.
func buildWhereClause(opts ListOptions) (string, []interface{}) {
	var conditions []string
	var args []interface{}
	argIdx := 1

	if opts.AgentID != "" {
		conditions = append(conditions, fmt.Sprintf("agent_id = $%d", argIdx))
		args = append(args, opts.AgentID)
		argIdx++
	}
	if opts.TenantID != "" {
		conditions = append(conditions, fmt.Sprintf("tenant_id = $%d", argIdx))
		args = append(args, opts.TenantID)
		argIdx++
	}
	if opts.MemoryType != nil {
		conditions = append(conditions, fmt.Sprintf("memory_type = $%d", argIdx))
		args = append(args, *opts.MemoryType)
		argIdx++
	}
	if opts.Scope != nil {
		conditions = append(conditions, fmt.Sprintf("scope = $%d", argIdx))
		args = append(args, *opts.Scope)
		argIdx++
	}
	if opts.UserID != nil {
		conditions = append(conditions, fmt.Sprintf("user_id = $%d", argIdx))
		args = append(args, *opts.UserID)
		argIdx++
	}
	if opts.ActiveOnly {
		conditions = append(conditions, "is_active = TRUE")
	}

	if len(conditions) == 0 {
		return "", nil
	}
	return "WHERE " + strings.Join(conditions, " AND "), args
}
