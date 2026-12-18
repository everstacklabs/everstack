package v1

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/workflows/engine"
	"github.com/everstacklabs/everstack/internal/workflows/engine/executors"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/workflows/v1"
	"google.golang.org/protobuf/encoding/protojson"
)

func childTest(t *testing.T) (*Server, sqlmock.Sqlmock, context.Context, executors.ChildCall) {
	t.Helper()
	test, mock := newRunnerTestServer(t)
	ctx := withChildScope(contextkeys.WithTenantID(context.Background(), "tenant-a"))
	t.Cleanup(func() {
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Error(err)
		}
	})
	return CreateServerWithDeps(ctx, nil, nil, test.db), mock, ctx, executors.ChildCall{
		TenantID: "tenant-a", ParentID: "root", WorkflowID: "workflow-1", Inputs: []string{"1", "2", "3", "4"},
		Test:        &engine.TestOptions{Variables: map[string]any{"key": "parent"}, StopAfter: "parent_step", PinnedOutputs: map[string]map[string]any{"action": {"value": "from the parent"}}},
		Concurrency: 3,
	}
}

func expectChildSnapshot(mock sqlmock.Sqlmock, node, template string) {
	mock.ExpectQuery("SELECT .* FROM workflows WHERE id").WithArgs("workflow-1", "tenant-a").WillReturnRows(workflowRows(true))
	// The draft returned above is empty. All children must run this exact version.
	mock.ExpectQuery("SELECT version, name, description, nodes, edges, viewport FROM workflow_versions WHERE workflow_id").
		WithArgs("workflow-1", "tenant-a").WillReturnRows(sqlmock.NewRows([]string{"version", "name", "nodes", "edges"}).
		AddRow(8, "Child", []byte(fmt.Sprintf(`[{"id":"s","type":"start","config":{"variables":{"key":"child"}}}, %s, {"id":"r","type":"response","config":{"template":%q}}]`, node, template)),
			[]byte(`[{"source":"s","target":"action"},{"source":"action","target":"r"}]`)))
}

func TestChildrenShareSnapshotButNotContextOrPins(t *testing.T) {
	s, mock, ctx, call := childTest(t)
	expectChildSnapshot(mock, `{"id":"action","type":"setFields","config":{"fields":{"value":"{{$input}}"}}}`, "{{$var.key}}-{{$prev.value}}")
	results, err := s.RunChildren(ctx, call)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 4 {
		t.Fatalf("unexpected results: %v", results)
	}
	seen := map[string]bool{}
	for i, result := range results {
		if result.Version != 8 || result.Content != "child-"+call.Inputs[i] || result.ID == "" || seen[result.ID] {
			t.Fatalf("child %d: %+v", i, result)
		}
		seen[result.ID] = true
	}
}

func TestChildRunRefusals(t *testing.T) {
	for _, tt := range []struct{ name, kind, expected string }{
		{"no live calls", "httpRequest", "pin a sample"},
		{"stateful concurrency", "state", "sequential"},
		{"nested concurrency", "subWorkflow", "sequential"},
		{"missing branch", "setFields", "fields"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, mock, ctx, call := childTest(t)
			expectChildSnapshot(mock, fmt.Sprintf(`{"id":"action","type":%q}`, tt.kind), "{{$prev.value}}")
			if _, err := s.RunChildren(ctx, call); err == nil || !strings.Contains(err.Error(), tt.expected) {
				t.Fatalf("expected %q, got %v", tt.expected, err)
			}
		})
	}
	t.Run("tenant scope", func(t *testing.T) {
		s, _, ctx, call := childTest(t)
		call.TenantID = "tenant-b"
		if _, err := s.RunChildren(ctx, call); err == nil || !strings.Contains(err.Error(), "identity") {
			t.Fatalf("cross-tenant call: %v", err)
		}
	})
	t.Run("disabled", func(t *testing.T) {
		s, mock, ctx, call := childTest(t)
		mock.ExpectQuery("SELECT .* FROM workflows WHERE id").WithArgs("workflow-1", "tenant-a").WillReturnRows(workflowRows(false))
		if _, err := s.RunChildren(ctx, call); err == nil || !strings.Contains(err.Error(), "disabled") {
			t.Fatalf("disabled call: %v", err)
		}
	})
	t.Run("recursion", func(t *testing.T) {
		s, _, ctx, call := childTest(t)
		scope := ctx.Value(childScopeKey{}).(childScope)
		scope.ancestors = []string{call.WorkflowID, "other"}
		if _, err := s.RunChildren(context.WithValue(ctx, childScopeKey{}, scope), call); err == nil || !strings.Contains(err.Error(), "recursive") {
			t.Fatalf("recursive call: %v", err)
		}
	})
	t.Run("shared budget", func(t *testing.T) {
		s, _, ctx, call := childTest(t)
		ctx.Value(childScopeKey{}).(childScope).count.Store(22)
		if _, err := s.RunChildren(ctx, call); err == nil || !strings.Contains(err.Error(), "limit") {
			t.Fatalf("budget: %v", err)
		}
	})
	t.Run("canceled", func(t *testing.T) {
		s, _, ctx, call := childTest(t)
		ctx, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := s.RunChildren(ctx, call); err == nil || !strings.Contains(err.Error(), "canceled") {
			t.Fatalf("cancellation: %v", err)
		}
	})
}

func TestIsolatedChildCannotTakeParentErrorRoute(t *testing.T) {
	for _, tt := range []struct {
		kind    string
		blocked bool
	}{{"httpRequest", true}, {"setFields", false}} {
		t.Run(tt.kind, func(t *testing.T) {
			s, mock, ctx, _ := childTest(t)
			mock.ExpectQuery("SELECT .* FROM workflows WHERE id").WithArgs("parent", "tenant-a").WillReturnRows(workflowRows(true))
			expectChildSnapshot(mock, fmt.Sprintf(`{"id":"action","type":%q}`, tt.kind), "{{$prev.value}}")
			test := &pb.TestWorkflowRequest{}
			if err := protojson.Unmarshal([]byte(`{
                "workflowId":"parent","messages":[{"role":"user","content":"first"}],
                "nodes":[{"id":"s","type":"start"},
                    {"id":"child","type":"subWorkflow","config":{"workflowId":"workflow-1","onError":"branch"}},
                    {"id":"r","type":"response","config":{"template":"completed"}},
                    {"id":"caught","type":"response","config":{"template":"recovered"}}],
                "edges":[{"source":"s","target":"child"},{"source":"child","target":"r"},
                        {"source":"child","sourceHandle":"error","target":"caught"}]
            }`), test); err != nil {
				t.Fatal(err)
			}
			var events connectedEvents
			err := s.testWorkflow(ctx, test, &events)
			if tt.blocked {
				if err == nil || !strings.Contains(err.Error(), "pin a sample") || events.find("node.started", "caught") != nil {
					t.Fatalf("isolated child failure was bypassed: err=%v events=%v", err, events)
				}
			} else if err != nil || events.find("node.completed", "caught") == nil {
				t.Fatalf("child mapping failure did not route: err=%v events=%v", err, events)
			}
		})
	}
}
