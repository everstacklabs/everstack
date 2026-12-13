package v1

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync/atomic"

	"connectrpc.com/connect"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/workflows/engine"
	"github.com/everstacklabs/everstack/internal/workflows/engine/executors"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/workflows/v1"
	"github.com/google/uuid"
	"golang.org/x/sync/errgroup"
)

type childScopeKey struct{}
type childScope struct {
	ancestors []string
	count     *atomic.Int32
}

// Install one budget at the root, shared by sibling nodes and all descendants.
func withChildScope(ctx context.Context) context.Context {
	if _, ok := ctx.Value(childScopeKey{}).(childScope); ok {
		return ctx
	}
	return context.WithValue(ctx, childScopeKey{}, childScope{count: &atomic.Int32{}})
}

type childOutput struct{ content string }

func (c *childOutput) Send(event *pb.ExecuteWorkflowEvent) error {
	if event.Type == "done" {
		c.content = event.Data["response_content"]
	}
	return nil
}

// RunChildren loads a single tenant-owned published snapshot per batch. Each
// input has its own execution context and ledger. The caller's cancellation,
// auth and test isolation propagate, its pins and metadata do not.
func (s *Server) RunChildren(ctx context.Context, call executors.ChildCall) ([]executors.ChildResult, error) {
	if call.TenantID == "" || contextkeys.GetTenantID(ctx) != call.TenantID {
		return nil, errors.New("missing workflow identity")
	}
	scope := withChildScope(ctx).Value(childScopeKey{}).(childScope)
	if call.ParentID == call.WorkflowID || slices.Contains(scope.ancestors, call.WorkflowID) {
		return nil, errors.New("recursive workflow call")
	}
	if len(scope.ancestors) >= 4 || len(call.Inputs) > 25 || scope.count.Add(int32(len(call.Inputs))) > 25 {
		return nil, errors.New("workflow limit exceeded (4 levels, 25 child runs)")
	}
	if call.Concurrency < 1 || call.Concurrency > 4 {
		return nil, errors.New("invalid child concurrency")
	}
	scope.ancestors = append(slices.Clone(scope.ancestors), call.ParentID)
	ctx = context.WithValue(ctx, childScopeKey{}, scope)
	snapshot, err := s.loadWorkflowForStart(ctx, RunWorkflowParams{TenantID: call.TenantID, WorkflowID: call.WorkflowID, UsePublished: true})
	if err != nil {
		return nil, err
	}
	graph, err := engine.BuildGraph(snapshot.Nodes, snapshot.Edges)
	if err != nil {
		return nil, err
	}
	if call.Concurrency > 1 {
		for _, node := range graph.Nodes {
			if node.Type == "state" || node.Type == "subWorkflow" || (node.Type == "agentTool" && node.GetConfigString("kind") == "subWorkflow") {
				return nil, errors.New("stateful or nested workflows require sequential runs")
			}
		}
	}
	results := make([]executors.ChildResult, len(call.Inputs))
	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(call.Concurrency)
	var size atomic.Int64
	for i, input := range call.Inputs {
		if groupCtx.Err() != nil {
			break
		}
		group.Go(func() (err error) {
			// As with detached runs, a panic in an extension must not bring
			// down the gateway. Mark that child failed without logging inputs.
			id := uuid.NewString()
			defer func() {
				if recover() != nil {
					err = fmt.Errorf("child %d failed unexpectedly", i+1)
					if call.Test == nil {
						s.markWorkflowRunFailed(id, call.TenantID, err.Error())
					}
				}
			}()
			if err := groupCtx.Err(); err != nil {
				return err
			}
			spec := &workflowRunContext{
				executionID: id, correlationID: "wfx_" + uuid.NewString(), preparedWorkflow: snapshot, synchronousFinalize: true,
				triggerMetadata: map[string]string{"parent_execution_id": call.ParentExecutionID, "parent_workflow_id": call.ParentID, "node_id": call.NodeID, "index": strconv.Itoa(i)},
			}
			childCtx := context.WithValue(groupCtx, workflowRunContextKey{}, spec)
			var test *engine.TestOptions
			if call.Test != nil {
				test = &engine.TestOptions{AllowExternalCalls: call.Test.AllowExternalCalls}
			}
			output := &childOutput{}
			err = s.runGraph(childCtx, connect.NewRequest(&pb.ExecuteWorkflowRequest{
				WorkflowId: call.WorkflowID, Messages: []*pb.ChatMessage{{Role: "user", Content: input}},
			}), output, "subworkflow", test)
			if err != nil {
				return fmt.Errorf("child %d (%s): %w", i+1, id, err)
			}
			if size.Add(int64(len(output.content))) > 1<<20 {
				return errors.New("combined child output exceeds 1 MiB")
			}
			results[i] = executors.ChildResult{ID: id, Content: output.content, Version: snapshot.Version}
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		return nil, err
	}
	return results, ctx.Err()
}
