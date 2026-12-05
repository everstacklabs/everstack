package executors

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"regexp"
	"strings"

	"github.com/everstacklabs/everstack/internal/workflows/engine"
	"github.com/jmoiron/sqlx"
)

const maxWorkflowStateValueBytes = 256 << 10

var (
	scriptPattern  = regexp.MustCompile(`(?is)<script[^>]*>.*?</script\s*>`)
	stylePattern   = regexp.MustCompile(`(?is)<style[^>]*>.*?</style\s*>`)
	htmlTagPattern = regexp.MustCompile(`(?s)<[^>]*>`)
	spacePattern   = regexp.MustCompile(`\s+`)
)

// StateStore persists committed workflow state. Tenant and workflow are
// explicit arguments so implementations cannot accidentally perform a global
// key lookup.
type StateStore interface {
	Get(ctx context.Context, tenantID, workflowID, key string) (json.RawMessage, error)
	Put(ctx context.Context, tenantID, workflowID, key string, value json.RawMessage) error
}

// PostgresStateStore stores state in workflow_state.
type PostgresStateStore struct {
	db *sqlx.DB
}

func NewPostgresStateStore(db *sqlx.DB) *PostgresStateStore {
	return &PostgresStateStore{db: db}
}

func (s *PostgresStateStore) Get(ctx context.Context, tenantID, workflowID, key string) (json.RawMessage, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("workflow state database is not available")
	}
	var value []byte
	err := s.db.GetContext(ctx, &value, `SELECT value FROM workflow_state
		WHERE tenant_id = $1 AND workflow_id = $2 AND key = $3`, tenantID, workflowID, key)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("get workflow state: %w", err)
	}
	return json.RawMessage(value), nil
}

func (s *PostgresStateStore) Put(ctx context.Context, tenantID, workflowID, key string, value json.RawMessage) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("workflow state database is not available")
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO workflow_state (tenant_id, workflow_id, key, value)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (tenant_id, workflow_id, key)
		DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()`, tenantID, workflowID, key, []byte(value))
	if err != nil {
		return fmt.Errorf("put workflow state: %w", err)
	}
	return nil
}

type storedStateValue struct {
	Value string `json:"value"`
	Hash  string `json:"hash,omitempty"`
}

type StateExecutor struct {
	Store StateStore
}

func (e *StateExecutor) NodeType() string { return "state" }

func (e *StateExecutor) Execute(ctx context.Context, node *engine.GraphNode, ec *engine.ExecutionContext) engine.NodeResult {
	if e.Store == nil {
		return engine.NodeResult{Error: fmt.Errorf("state node storage is not configured")}
	}
	if ec.TenantID == "" || ec.WorkflowID == "" {
		return engine.NodeResult{Error: fmt.Errorf("state node requires tenant and workflow identity")}
	}
	key := strings.TrimSpace(node.GetConfigString("key"))
	if key == "" {
		return engine.NodeResult{Error: fmt.Errorf("state node key is required")}
	}

	operation := node.GetConfigString("operation")
	if operation == "" {
		operation = "get"
	}

	currentRaw, err := e.load(ctx, ec, key)
	if err != nil {
		return engine.NodeResult{Error: err}
	}
	var current storedStateValue
	if len(currentRaw) > 0 {
		if err := json.Unmarshal(currentRaw, &current); err != nil {
			return engine.NodeResult{Error: fmt.Errorf("decode workflow state: %w", err)}
		}
	}

	switch operation {
	case "get":
		ec.SetVariable(key, current.Value)
		ec.SetNodeData("key", key)
		return engine.NodeResult{NextHandle: "out", Output: map[string]interface{}{
			"value": current.Value,
			"hash":  current.Hash,
		}}

	case "set", "detect_change":
		value := interpolateVariables(node.GetConfigString("value"), ec)
		if node.GetConfigString("normalize") != "raw" {
			value = normalizeStateText(value)
		}
		if len([]byte(value)) > maxWorkflowStateValueBytes {
			return engine.NodeResult{Error: fmt.Errorf("state value exceeds 256 KiB")}
		}
		digest := sha256.Sum256([]byte(value))
		hash := hex.EncodeToString(digest[:])
		staged, err := json.Marshal(storedStateValue{Value: value, Hash: hash})
		if err != nil {
			return engine.NodeResult{Error: fmt.Errorf("encode workflow state: %w", err)}
		}
		ec.QueueStateWrite(key, staged)
		ec.SetVariable(key, value)
		ec.SetNodeData("key", key)
		ec.SetNodeData("hash", hash)

		if operation == "set" {
			return engine.NodeResult{NextHandle: "out", Output: map[string]interface{}{
				"value": value,
				"hash":  hash,
			}}
		}

		firstRun := len(currentRaw) == 0
		changed := !firstRun && current.Hash != hash
		handle := "unchanged"
		if changed {
			handle = "changed"
		}
		return engine.NodeResult{NextHandle: handle, Output: map[string]interface{}{
			"value":     value,
			"changed":   changed,
			"first_run": firstRun,
			"hash":      hash,
		}}

	default:
		return engine.NodeResult{Error: fmt.Errorf("unsupported state operation %q", operation)}
	}
}

func (e *StateExecutor) load(ctx context.Context, ec *engine.ExecutionContext, key string) (json.RawMessage, error) {
	if value, ok := ec.PendingStateValue(key); ok {
		return value, nil
	}
	value, err := e.Store.Get(ctx, ec.TenantID, ec.WorkflowID, key)
	if err != nil {
		return nil, fmt.Errorf("load workflow state: %w", err)
	}
	return value, nil
}

func normalizeStateText(value string) string {
	value = scriptPattern.ReplaceAllString(value, " ")
	value = stylePattern.ReplaceAllString(value, " ")
	value = htmlTagPattern.ReplaceAllString(value, " ")
	value = html.UnescapeString(value)
	return strings.TrimSpace(spacePattern.ReplaceAllString(value, " "))
}
