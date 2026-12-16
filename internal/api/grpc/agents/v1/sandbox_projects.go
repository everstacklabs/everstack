package v1

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	agentrt "github.com/everstacklabs/everstack/internal/agents/runtime"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/inferenceusage"
	"github.com/everstacklabs/everstack/internal/lib/apikey"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/coding"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func codingError(err error) error {
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, coding.ErrInvalid):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, coding.ErrMissing):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, coding.ErrConflict), errors.Is(err, coding.ErrInterrupted):
		return connect.NewError(connect.CodeAborted, err)
	case errors.Is(err, coding.ErrBusy), errors.Is(err, coding.ErrQuota):
		return connect.NewError(connect.CodeResourceExhausted, err)
	default:
		return connect.NewError(connect.CodeUnavailable, errors.New("could not access the project, retry with the same request ID"))
	}
}

// A write key alone cannot read another user's existing source through an
// instruction, diff or replay. Starting and steering also spend inference.
func (s *Server) codingStore(ctx context.Context, action string, inference bool) (*coding.Store, sandbox.TenantInstanceScope, error) {
	scope, err := s.resolveSandboxTenantInstanceScope(ctx, "")
	if err != nil {
		return nil, scope, err
	}
	if scope.SandboxTenantID() == "" {
		return nil, scope, connect.NewError(connect.CodeUnauthenticated, errors.New("instance context required"))
	}
	if s.db == nil {
		return nil, scope, connect.NewError(connect.CodeUnavailable, errors.New("project storage unavailable"))
	}
	permissions := []string{"sandboxes.read"}
	if action != "read" {
		permissions = append(permissions, "sandboxes."+action)
	}
	if inference {
		permissions = append(permissions, "inference.write")
	}
	for _, permission := range permissions {
		keyScope := permission
		if permission == "sandboxes.delete" {
			keyScope = "sandboxes.write"
		}
		if !apikey.Permits(contextkeys.GetAPIKeySurfaces(ctx), keyScope) ||
			entryaccess.CheckPermission(ctx, s.entryAuthorizationDB, "sandbox_projects", permission) != nil {
			return nil, scope, connect.NewError(connect.CodePermissionDenied, errors.New("project operation requires "+permission))
		}
	}
	return coding.New(s.db.DB, scope.SandboxTenantID()), scope, nil
}

func projectMessage(p coding.Project) *pb.SandboxProject {
	out := &pb.SandboxProject{ProjectId: p.ID, Name: p.Name, Head: int32(p.Head), Version: int32(p.Version),
		Digest: p.Digest, Runner: p.Runner, TestPath: p.TestPath, SavedAt: timestamppb.New(p.SavedAt)}
	for _, f := range p.Files {
		out.Files = append(out.Files, &pb.SandboxProjectFile{Path: f.Path, Content: f.Content})
	}
	return out
}

func taskMessage(t coding.Task, after int) *pb.SandboxCodingTask {
	out := &pb.SandboxCodingTask{ProjectId: t.ProjectID, TaskId: t.ID, BaseVersion: int32(t.BaseVersion), Status: t.Status,
		Model: t.Model, TestOnly: t.TestOnly(), Prompt: t.Prompt, MaxAttempts: int32(t.MaxAttempts), CreatedAt: timestamppb.New(t.CreatedAt), Diff: t.Diff,
		ProposedDigest: t.ProposedDigest, AcceptedVersion: int32(t.AcceptedVersion), Cursor: int32(len(t.Events)), CanSteer: t.CanSteer()}
	if t.FinishedAt != nil {
		out.FinishedAt = timestamppb.New(*t.FinishedAt)
	}
	for i, e := range t.Events {
		if i >= after {
			out.Events = append(out.Events, &pb.SandboxCodingEvent{Sequence: int32(i + 1), At: timestamppb.New(e.At), Kind: e.Kind, Message: e.Message})
		}
	}
	for i, a := range t.Attempts {
		out.Attempts = append(out.Attempts, &pb.SandboxCodingAttempt{Number: int32(i + 1), Outcome: a.Outcome, SandboxId: a.SandboxID,
			FirstCommandMs: int32(a.FirstCommandMS), WorkloadReadyMs: int32(a.WorkloadReadyMS), Output: a.Output,
			InputTokens: int32(a.InputTokens), OutputTokens: int32(a.OutputTokens), ModelEstimateUsd: a.ModelEstimateUSD,
			SettledComputeUsd: a.SettledComputeUSD, ComputeStatus: a.ComputeStatus, ComputeSeconds: int32(a.ComputeSeconds), Provider: a.Provider})
	}
	return out
}

func (s *Server) ListSandboxProjects(ctx context.Context, _ *connect.Request[pb.ListSandboxProjectsRequest]) (*connect.Response[pb.ListSandboxProjectsResponse], error) {
	store, _, err := s.codingStore(ctx, "read", false)
	if err != nil {
		return nil, err
	}
	projects, err := store.Projects(ctx)
	if err != nil {
		return nil, codingError(err)
	}
	out := &pb.ListSandboxProjectsResponse{}
	for _, p := range projects {
		out.Projects = append(out.Projects, projectMessage(p))
	}
	return connect.NewResponse(out), nil
}

func (s *Server) GetSandboxProject(ctx context.Context, req *connect.Request[pb.GetSandboxProjectRequest]) (*connect.Response[pb.SandboxProject], error) {
	store, _, err := s.codingStore(ctx, "read", false)
	if err != nil {
		return nil, err
	}
	p, err := store.Project(ctx, req.Msg.ProjectId, int(req.Msg.Version))
	if err != nil {
		return nil, codingError(err)
	}
	return connect.NewResponse(projectMessage(p)), nil
}

func (s *Server) SaveSandboxProject(ctx context.Context, req *connect.Request[pb.SaveSandboxProjectRequest]) (*connect.Response[pb.SandboxProject], error) {
	store, _, err := s.codingStore(ctx, "write", false)
	if err != nil {
		return nil, err
	}
	m := req.Msg
	in := coding.Save{RequestID: m.RequestId, ProjectID: m.ProjectId, Name: m.Name, BaseVersion: int(m.BaseVersion),
		Source: coding.Source{Runner: m.Runner, TestPath: m.TestPath}}
	for _, f := range m.Files {
		in.Files = append(in.Files, coding.File{Path: f.GetPath(), Content: f.GetContent()})
	}
	p, err := store.Save(ctx, in)
	if err != nil {
		return nil, codingError(err)
	}
	return connect.NewResponse(projectMessage(p)), nil
}

func (s *Server) DeleteSandboxProject(ctx context.Context, req *connect.Request[pb.DeleteSandboxProjectRequest]) (*connect.Response[pb.DeleteSandboxProjectResponse], error) {
	store, _, err := s.codingStore(ctx, "delete", false)
	if err != nil {
		return nil, err
	}
	if err := store.Delete(ctx, req.Msg.ProjectId, int(req.Msg.Head)); err != nil {
		return nil, codingError(err)
	}
	return connect.NewResponse(&pb.DeleteSandboxProjectResponse{}), nil
}

func (s *Server) ListSandboxCodingTasks(ctx context.Context, req *connect.Request[pb.ListSandboxCodingTasksRequest]) (*connect.Response[pb.ListSandboxCodingTasksResponse], error) {
	store, _, err := s.codingStore(ctx, "read", false)
	if err != nil {
		return nil, err
	}
	tasks, more, err := store.Tasks(ctx, req.Msg.ProjectId, int(req.Msg.Offset))
	if err != nil {
		return nil, codingError(err)
	}
	out := &pb.ListSandboxCodingTasksResponse{HasMore: more}
	for _, t := range tasks {
		out.Tasks = append(out.Tasks, taskMessage(t, 0))
	}
	return connect.NewResponse(out), nil
}

func readCodingTask(ctx context.Context, store *coding.Store, project, id string, after int) (*connect.Response[pb.SandboxCodingTask], error) {
	t, err := store.Task(ctx, project, id)
	if err != nil {
		return nil, codingError(err)
	}
	if after < 0 || after > len(t.Events) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("event cursor outside task history"))
	}
	return connect.NewResponse(taskMessage(t, after)), nil
}

func (s *Server) GetSandboxCodingTask(ctx context.Context, req *connect.Request[pb.GetSandboxCodingTaskRequest]) (*connect.Response[pb.SandboxCodingTask], error) {
	store, _, err := s.codingStore(ctx, "read", false)
	if err != nil {
		return nil, err
	}
	return readCodingTask(ctx, store, req.Msg.ProjectId, req.Msg.TaskId, int(req.Msg.AfterSequence))
}

func (s *Server) ControlSandboxCodingTask(ctx context.Context, req *connect.Request[pb.ControlSandboxCodingTaskRequest]) (*connect.Response[pb.SandboxCodingTask], error) {
	m := req.Msg
	store, _, err := s.codingStore(ctx, "write", m.Action == "steer")
	if err != nil {
		return nil, err
	}
	if err := store.Control(ctx, coding.Control{ProjectID: m.ProjectId, TaskID: m.TaskId, Action: m.Action, RequestID: m.RequestId, ProposedDigest: m.ProposedDigest, Message: m.Message}); err != nil {
		return nil, codingError(err)
	}
	return readCodingTask(ctx, store, m.ProjectId, m.TaskId, 0)
}

func (s *Server) StartSandboxCodingTask(ctx context.Context, req *connect.Request[pb.StartSandboxCodingTaskRequest]) (*connect.Response[pb.SandboxCodingTask], error) {
	store, scope, err := s.codingStore(ctx, "write", !req.Msg.TestOnly)
	if err != nil {
		return nil, err
	}
	if s.sandboxMgr == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("enable a sandbox runner first"))
	}
	if !req.Msg.TestOnly && s.engine == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("enable a sandbox runner and a model provider first"))
	}
	m := req.Msg
	t, fresh, err := store.Start(ctx, coding.Start{ProjectID: m.ProjectId, TestOnly: m.TestOnly, RequestID: m.RequestId, Prompt: m.Prompt, Model: m.Model, MaxAttempts: int(m.MaxAttempts), BaseVersion: int(m.BaseVersion)})
	if err != nil {
		return nil, codingError(err)
	}
	if !fresh {
		return readCodingTask(ctx, store, t.ProjectID, t.ID, 0)
	}
	owner := scope.SandboxTenantID()
	ctx = contextkeys.WithTenantID(ctx, owner)
	plan := func(ctx context.Context, model, system, input string) (coding.Reply, error) {
		if err := coding.CheckRunner(ctx, s.sandboxMgr, owner); err != nil {
			return coding.Reply{}, coding.ErrAdmission
		}
		return s.planCodingEdit(ctx, t.ID, model, system, input)
	}
	if err := store.Launch(ctx, t, plan, coding.OfflineRunner(s.sandboxMgr, owner, scope.InstanceID)); err != nil {
		return nil, codingError(err)
	}
	return connect.NewResponse(taskMessage(t, 0)), nil
}

func (s *Server) planCodingEdit(ctx context.Context, id, model, system, input string) (coding.Reply, error) {
	ctx, cancel := context.WithTimeout(ctx, 80*time.Second)
	defer cancel()
	result, err := s.engine.ExecuteTurn(ctx, &agentrt.TurnInput{
		SessionID: id, Model: model, SystemPrompt: system, UserInput: input, Config: map[string]any{"max_tokens": float64(4096)},
	})
	if err != nil || result == nil {
		return coding.Reply{}, errors.New("coding model unavailable")
	}
	reply := coding.Reply{Text: result.AssistantOutput, Provider: result.ResolvedProvider,
		InputTokens: int(result.PromptTokens), OutputTokens: int(result.CompletionTokens)}
	if receipt := inferenceusage.Receipt(result.ModelCalls); receipt != nil {
		reply.EstimateUSD = receipt.EstimatedUsd
	}
	err = s.recordModelCalls(result.ModelCalls)
	if result.Error != "" {
		return reply, errors.New("coding model unavailable")
	}
	return reply, err
}

func (g *GrpcServer) ListSandboxProjects(ctx context.Context, req *pb.ListSandboxProjectsRequest) (*pb.ListSandboxProjectsResponse, error) {
	resp, err := g.base.ListSandboxProjects(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, connectToGRPCStatus(err)
	}
	return resp.Msg, nil
}

func (g *GrpcServer) SaveSandboxProject(ctx context.Context, req *pb.SaveSandboxProjectRequest) (*pb.SandboxProject, error) {
	resp, err := g.base.SaveSandboxProject(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, connectToGRPCStatus(err)
	}
	return resp.Msg, nil
}

func (g *GrpcServer) GetSandboxProject(ctx context.Context, req *pb.GetSandboxProjectRequest) (*pb.SandboxProject, error) {
	resp, err := g.base.GetSandboxProject(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, connectToGRPCStatus(err)
	}
	return resp.Msg, nil
}

func (g *GrpcServer) DeleteSandboxProject(ctx context.Context, req *pb.DeleteSandboxProjectRequest) (*pb.DeleteSandboxProjectResponse, error) {
	resp, err := g.base.DeleteSandboxProject(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, connectToGRPCStatus(err)
	}
	return resp.Msg, nil
}

func (g *GrpcServer) ListSandboxCodingTasks(ctx context.Context, req *pb.ListSandboxCodingTasksRequest) (*pb.ListSandboxCodingTasksResponse, error) {
	resp, err := g.base.ListSandboxCodingTasks(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, connectToGRPCStatus(err)
	}
	return resp.Msg, nil
}

func (g *GrpcServer) StartSandboxCodingTask(ctx context.Context, req *pb.StartSandboxCodingTaskRequest) (*pb.SandboxCodingTask, error) {
	if err := g.base.checkSandboxOwnership(ctx, req); err != nil {
		return nil, connectToGRPCStatus(err)
	}
	resp, err := g.base.StartSandboxCodingTask(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, connectToGRPCStatus(err)
	}
	return resp.Msg, nil
}

func (g *GrpcServer) GetSandboxCodingTask(ctx context.Context, req *pb.GetSandboxCodingTaskRequest) (*pb.SandboxCodingTask, error) {
	resp, err := g.base.GetSandboxCodingTask(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, connectToGRPCStatus(err)
	}
	return resp.Msg, nil
}

func (g *GrpcServer) ControlSandboxCodingTask(ctx context.Context, req *pb.ControlSandboxCodingTaskRequest) (*pb.SandboxCodingTask, error) {
	if err := g.base.checkSandboxOwnership(ctx, req); err != nil {
		return nil, connectToGRPCStatus(err)
	}
	resp, err := g.base.ControlSandboxCodingTask(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, connectToGRPCStatus(err)
	}
	return resp.Msg, nil
}
