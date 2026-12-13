package v1

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"connectrpc.com/connect"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/workflows/contract"
	"github.com/everstacklabs/everstack/internal/workflows/engine"
	workflowspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/workflows/v1"
	"google.golang.org/protobuf/proto"
)

func (s *Server) TestWorkflow(ctx context.Context, req *connect.Request[workflowspb.TestWorkflowRequest], stream *connect.ServerStream[workflowspb.ExecuteWorkflowEvent]) error {
	return s.testWorkflow(ctx, req.Msg, stream)
}

func (g *GrpcServer) TestWorkflow(req *workflowspb.TestWorkflowRequest, stream workflowspb.WorkflowsService_TestWorkflowServer) error {
	return g.base.testWorkflow(stream.Context(), req, stream)
}

func (s *Server) testWorkflow(ctx context.Context, req *workflowspb.TestWorkflowRequest, stream streamSender) error {
	tenantID := contextkeys.GetTenantID(ctx)
	if tenantID == "" {
		return connect.NewError(connect.CodePermissionDenied, errors.New("tenant context missing"))
	}
	if req.GetWorkflowId() == "" || len(req.GetNodes()) > 500 || len(req.GetEdges()) > 2000 || proto.Size(req) > 4<<20 {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("tests require a workflow and support up to 500 nodes, 2000 edges and 4 MiB"))
	}
	if err := contract.ValidateTestMetadata(req.GetMetadata()); err != nil {
		return connect.NewError(connect.CodeInvalidArgument, err)
	}
	if len(req.Nodes) == 0 && len(req.Edges) > 0 {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("include the workflow nodes when testing draft edges"))
	}
	// Authorize the underlying workflow even if the editor supplies a graph.
	// Never take identity, workflow state ownership or execution options from
	// the supplied nodes or metadata.
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	draft, err := s.loadWorkflowForStart(ctx, RunWorkflowParams{TenantID: tenantID, WorkflowID: req.WorkflowId})
	if errors.Is(err, errWorkflowNotFound) {
		return connect.NewError(connect.CodeNotFound, err)
	}
	if err != nil {
		return connect.NewError(connect.CodeInternal, err)
	}
	if len(req.Nodes) > 0 {
		draft.Nodes, err = json.Marshal(nodesToMaps(req.Nodes))
		if err != nil {
			return connect.NewError(connect.CodeInvalidArgument, err)
		}
		draft.Edges, err = json.Marshal(edgesToMaps(req.Edges))
		if err != nil {
			return connect.NewError(connect.CodeInvalidArgument, err)
		}
	}
	options := &engine.TestOptions{
		AllowExternalCalls: req.AllowExternalCalls,
		Variables:          req.GetVariables().AsMap(),
		StopAfter:          req.StopAfterNodeId,
		PinnedOutputs:      make(map[string]map[string]any, len(req.PinnedOutputs)),
	}
	if req.ToolInputs != nil {
		options.ToolInputs = req.ToolInputs.AsMap()
	}
	for k, v := range req.PinnedOutputs {
		options.PinnedOutputs[k] = v.AsMap()
	}
	id, correlation := workflowRunIdentity(ctx)
	ctx = context.WithValue(ctx, workflowRunContextKey{}, &workflowRunContext{
		executionID: id, correlationID: correlation, preparedWorkflow: draft,
	})
	return s.runGraph(ctx, connect.NewRequest(&workflowspb.ExecuteWorkflowRequest{
		WorkflowId: req.WorkflowId, Messages: req.Messages, Metadata: req.Metadata,
	}), stream, "test", options)
}
