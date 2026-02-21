package memory

import "context"

// Store is the persistence layer for agent memories.
type Store interface {
	// Save persists a single memory entry. The ID field is set on return.
	Save(ctx context.Context, m *AgentMemory) error

	// SaveBatch persists multiple memory entries in a single transaction.
	SaveBatch(ctx context.Context, memories []*AgentMemory) error

	// Get retrieves a single memory by ID.
	Get(ctx context.Context, id string) (*AgentMemory, error)

	// List retrieves memories matching the given options.
	List(ctx context.Context, opts ListOptions) ([]*AgentMemory, error)

	// Count returns the number of memories matching the given options.
	Count(ctx context.Context, opts ListOptions) (int64, error)

	// Deactivate marks a memory as inactive (soft delete).
	Deactivate(ctx context.Context, id string) error

	// Supersede marks a memory as superseded by another (for fact updates).
	Supersede(ctx context.Context, oldID, newID string) error

	// IncrementAccess bumps access_count and sets last_accessed_at for the given IDs.
	IncrementAccess(ctx context.Context, ids []string) error

	// DeleteByAgent hard-deletes all memories for an agent. Use with care.
	DeleteByAgent(ctx context.Context, agentID, tenantID string) error

	// Update modifies the content, fact_key, and confidence of a memory entry.
	Update(ctx context.Context, id string, content string, factKey *string, confidence float64) error

	// Delete hard-deletes a single memory by ID.
	Delete(ctx context.Context, id string) error

	// FindByFactKey returns the active memory with the given fact_key for an agent.
	// Returns nil, nil if not found.
	FindByFactKey(ctx context.Context, agentID, factKey string) (*AgentMemory, error)

	// UpsertSummary inserts a session summary or updates it if one already exists
	// for the same (agent_id, source_session_id).
	UpsertSummary(ctx context.Context, m *AgentMemory) error

	// FindByContent returns an active memory matching exact content for the given agent and type.
	// Returns nil, nil if not found.
	FindByContent(ctx context.Context, agentID string, memoryType MemoryType, content string) (*AgentMemory, error)
}
