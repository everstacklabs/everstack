package executors

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/workflows/engine"
	"github.com/jmoiron/sqlx"
)

type memoryWorkflowStateStore struct {
	values map[string]json.RawMessage
	gets   []string
	puts   []string
}

func (s *memoryWorkflowStateStore) composite(tenantID, workflowID, key string) string {
	return tenantID + "/" + workflowID + "/" + key
}

func (s *memoryWorkflowStateStore) Get(_ context.Context, tenantID, workflowID, key string) (json.RawMessage, error) {
	composite := s.composite(tenantID, workflowID, key)
	s.gets = append(s.gets, composite)
	return s.values[composite], nil
}

func (s *memoryWorkflowStateStore) Put(_ context.Context, tenantID, workflowID, key string, value json.RawMessage) error {
	composite := s.composite(tenantID, workflowID, key)
	s.puts = append(s.puts, composite)
	s.values[composite] = append(json.RawMessage(nil), value...)
	return nil
}

func stateExecutionContext(tenantID string) *engine.ExecutionContext {
	ec := engine.NewExecutionContext()
	ec.TenantID = tenantID
	ec.WorkflowID = "workflow-1"
	return ec
}

func TestStateExecutorDetectChangeStagesWrites(t *testing.T) {
	store := &memoryWorkflowStateStore{values: make(map[string]json.RawMessage)}
	executor := &StateExecutor{Store: store}
	node := &engine.GraphNode{Config: map[string]interface{}{
		"operation": "detect_change", "key": "page", "value": "<style>x</style><p>Hello   world</p>",
	}}
	ec := stateExecutionContext("tenant-a")

	first := executor.Execute(context.Background(), node, ec)
	if first.Error != nil {
		t.Fatal(first.Error)
	}
	if first.NextHandle != "unchanged" || first.Output["first_run"] != true || first.Output["changed"] != false {
		t.Fatalf("first result = %#v", first)
	}
	if len(store.puts) != 0 {
		t.Fatalf("state was committed during node execution: %v", store.puts)
	}
	if got := first.Output["value"]; got != "Hello world" {
		t.Fatalf("normalized value = %q", got)
	}

	second := executor.Execute(context.Background(), node, ec)
	if second.Error != nil || second.NextHandle != "unchanged" || second.Output["first_run"] != false {
		t.Fatalf("second result = %#v", second)
	}

	node.Config["value"] = "Goodbye"
	third := executor.Execute(context.Background(), node, ec)
	if third.Error != nil || third.NextHandle != "changed" || third.Output["changed"] != true {
		t.Fatalf("third result = %#v", third)
	}
}

func TestStateExecutorScopesReadsByTenantAndWorkflow(t *testing.T) {
	store := &memoryWorkflowStateStore{values: make(map[string]json.RawMessage)}
	for _, tenantID := range []string{"tenant-a", "tenant-b"} {
		value, _ := json.Marshal(storedStateValue{Value: tenantID})
		store.values[store.composite(tenantID, "workflow-1", "key")] = value
	}
	executor := &StateExecutor{Store: store}
	node := &engine.GraphNode{Config: map[string]interface{}{"operation": "get", "key": "key"}}
	for _, tenantID := range []string{"tenant-a", "tenant-b"} {
		t.Run(tenantID, func(t *testing.T) {
			result := executor.Execute(context.Background(), node, stateExecutionContext(tenantID))
			if result.Error != nil {
				t.Fatal(result.Error)
			}
			if got := result.Output["value"]; got != tenantID {
				t.Fatalf("value = %v, want %s", got, tenantID)
			}
		})
	}
	want := []string{"tenant-a/workflow-1/key", "tenant-b/workflow-1/key"}
	if fmt.Sprint(store.gets) != fmt.Sprint(want) {
		t.Fatalf("state reads = %v, want %v", store.gets, want)
	}
}

func TestStateExecutorRejectsOversizedValue(t *testing.T) {
	store := &memoryWorkflowStateStore{values: make(map[string]json.RawMessage)}
	result := (&StateExecutor{Store: store}).Execute(context.Background(), &engine.GraphNode{Config: map[string]interface{}{
		"operation": "set", "key": "large", "value": string(make([]byte, maxWorkflowStateValueBytes+1)), "normalize": "raw",
	}}, stateExecutionContext("tenant-a"))
	if result.Error == nil {
		t.Fatal("expected oversized value error")
	}
}

func TestPostgresStateStoreAlwaysScopesByTenantAndWorkflow(t *testing.T) {
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	store := NewPostgresStateStore(sqlx.NewDb(raw, "sqlmock"))
	query := regexp.QuoteMeta(`SELECT value FROM workflow_state
		WHERE tenant_id = $1 AND workflow_id = $2 AND key = $3`)
	for _, tenantID := range []string{"tenant-a", "tenant-b"} {
		mock.ExpectQuery(query).WithArgs(tenantID, "workflow-1", "page").
			WillReturnRows(sqlmock.NewRows([]string{"value"}).AddRow([]byte(`{"value":"ok"}`)))
		if _, err := store.Get(context.Background(), tenantID, "workflow-1", "page"); err != nil {
			t.Fatalf("Get(%s): %v", tenantID, err)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
