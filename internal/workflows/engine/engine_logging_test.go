package engine

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/pkg/ctxkeys"
	"github.com/sirupsen/logrus"
	"github.com/sirupsen/logrus/hooks/test"
	"go.opentelemetry.io/otel/trace"
)

type logExecutor struct {
	err error
	ctx context.Context
}

func (*logExecutor) NodeType() string { return "test" }
func (e *logExecutor) Execute(ctx context.Context, _ *GraphNode, _ *ExecutionContext) NodeResult {
	e.ctx = ctx
	return NodeResult{Error: e.err}
}

func TestWorkflowNodeLogs(t *testing.T) {
	for _, failed := range []bool{false, true} {
		t.Run(map[bool]string{false: "completed", true: "error"}[failed], func(t *testing.T) {
			l := logrus.StandardLogger()
			prevHooks, prevOut, prevLevel := l.ReplaceHooks(make(logrus.LevelHooks)), l.Out, l.GetLevel()
			l.SetOutput(io.Discard)
			l.SetLevel(logrus.InfoLevel)
			hook := test.NewGlobal()
			t.Cleanup(func() { l.ReplaceHooks(prevHooks); l.SetOutput(prevOut); l.SetLevel(prevLevel) })
			e := NewEngine(nil)
			executor := &logExecutor{}
			if failed {
				executor.err = errors.New("node failed")
			}
			e.RegisterExecutor(executor)
			ec := NewExecutionContext()
			ec.TenantID = "tenant-a"
			node := &GraphNode{ID: "node-1", Type: "test"}
			tid, _ := trace.TraceIDFromHex("0123456789abcdef0123456789abcdef")
			sid, _ := trace.SpanIDFromHex("0123456789abcdef")
			ctx := trace.ContextWithSpanContext(context.Background(), trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: sid}))
			err := e.Execute(ctx, &Graph{StartID: node.ID, Nodes: map[string]*GraphNode{node.ID: node}}, ec)
			if failed != (err != nil) {
				t.Fatalf("unexpected execution result: %v", err)
			}
			event, level, message := logger.EventWorkflowNodeCompleted, logrus.InfoLevel, "workflow node completed"
			if failed {
				event, level, message = logger.EventWorkflowNodeError, logrus.ErrorLevel, "workflow node error"
			}
			found := false
			for _, entry := range hook.AllEntries() {
				if entry.Data["log_event"] != event {
					continue
				}
				found = true
				if entry.Level != level || entry.Message != message {
					t.Errorf("level/message = %s/%q", entry.Level, entry.Message)
				}
				if entry.Context != executor.ctx {
					t.Fatal("node log did not use executor context")
				}
				if ctxkeys.TenantIDFromContext(entry.Context) != ec.TenantID {
					t.Fatal("node log lost tenant")
				}
				if trace.SpanContextFromContext(entry.Context).TraceID() != tid {
					t.Fatal("node log lost trace context")
				}
			}
			if !found {
				t.Fatalf("missing %s log", event)
			}
		})
	}
}
