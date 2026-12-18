package v1

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"connectrpc.com/connect"
	"github.com/jmoiron/sqlx"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	datasetscmd "github.com/everstacklabs/everstack/internal/commands/handlers/datasets"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	datasetsquery "github.com/everstacklabs/everstack/internal/query/handlers/datasets"
	eval "github.com/everstacklabs/everstack/internal/services/eval_runner"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/datasets/v1"
)

func evaluationError(err error) error {
	var state interface{ SQLState() string }
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return connect.NewError(connect.CodeNotFound, errors.New("evaluation not found"))
	case errors.Is(err, eval.ErrInvalidEvaluation):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, eval.ErrEvaluationChanged):
		return connect.NewError(connect.CodeAborted, err)
	case errors.As(err, &state) && state.SQLState() == "23505":
		return connect.NewError(connect.CodeAlreadyExists, errors.New("an evaluation with this name already exists"))
	default:
		return connect.NewError(connect.CodeInternal, fmt.Errorf("evaluation operation failed: %w", err))
	}
}

func (s *EvalServer) evaluationDB(ctx context.Context) (*sqlx.DB, string, error) {
	tenant, err := requireTenantID(ctx, "")
	if err != nil {
		return nil, "", err
	}
	if s.db != nil {
		return s.db, tenant, nil
	}
	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, "", err
	}
	db, err := getDBFromContext(ctx, sys)
	if err != nil {
		return nil, "", evaluationError(err)
	}
	return db, tenant, nil
}

func definitionConfig(config *structpb.Struct, version string) ([]byte, error) {
	m := map[string]any{}
	if config != nil {
		m = config.AsMap()
	}
	delete(m, "dataset_version_id")
	delete(m, "playground")
	if version != "" {
		m["dataset_version_id"] = version
	}
	return json.Marshal(m)
}

func (s *EvalServer) SaveEvaluation(ctx context.Context, req *connect.Request[pb.SaveEvaluationRequest]) (*connect.Response[pb.SaveEvaluationResponse], error) {
	db, tenant, err := s.evaluationDB(ctx)
	if err != nil {
		return nil, err
	}
	e := req.Msg.Evaluation
	if e == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("evaluation is required"))
	}
	cfg, err := definitionConfig(e.EvalConfig, e.DatasetVersionId)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	gates := make([]eval.Gate, 0, len(e.Gates))
	for _, g := range e.Gates {
		gates = append(gates, eval.Gate{ScorerConfigID: g.GetScorerConfigId(), Minimum: g.GetMinimum()})
	}
	raw, err := json.Marshal(gates)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid minimum"))
	}
	rec := &eval.EvalScheduleRecord{
		ID: e.Id, Revision: e.Revision, TenantID: tenant, Name: e.Name, Description: e.Description, DatasetID: e.DatasetId,
		EvalTargetType: e.EvalTargetType, EvalTargetID: e.EvalTargetId, EvalConfig: cfg, ScorerConfigIDs: e.ScorerConfigIds,
		PassGates: raw, CronExpression: e.CronExpression, Timezone: e.Timezone, Enabled: e.Enabled,
	}
	if err := eval.SaveEvaluation(ctx, db, rec); err != nil {
		return nil, evaluationError(err)
	}
	saved, err := s.GetEvaluation(ctx, connect.NewRequest(&pb.GetEvaluationRequest{Id: rec.ID}))
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&pb.SaveEvaluationResponse{Evaluation: saved.Msg.Evaluation}), nil
}

func (s *EvalServer) GetEvaluation(ctx context.Context, req *connect.Request[pb.GetEvaluationRequest]) (*connect.Response[pb.GetEvaluationResponse], error) {
	if req.Msg.Id == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("evaluation id required"))
	}
	out, err := s.evaluations(ctx, req.Msg.Id, "", "", 1, 0)
	if err != nil {
		return nil, err
	}
	if len(out.Evaluations) == 0 {
		return nil, evaluationError(sql.ErrNoRows)
	}
	return connect.NewResponse(&pb.GetEvaluationResponse{Evaluation: out.Evaluations[0]}), nil
}

func (s *EvalServer) ListEvaluations(ctx context.Context, req *connect.Request[pb.ListEvaluationsRequest]) (*connect.Response[pb.ListEvaluationsResponse], error) {
	out, err := s.evaluations(ctx, "", req.Msg.DatasetId, req.Msg.PromptId, int(req.Msg.Limit), int(req.Msg.Offset))
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(out), nil
}

func (s *EvalServer) evaluations(ctx context.Context, id, dataset, prompt string, limit, offset int) (*pb.ListEvaluationsResponse, error) {
	db, tenant, err := s.evaluationDB(ctx)
	if err != nil {
		return nil, err
	}
	records, total, err := eval.ListEvaluations(ctx, db, tenant, id, dataset, prompt, limit, offset)
	if err != nil {
		return nil, evaluationError(err)
	}
	runs, err := datasetsquery.GetRunsByID(ctx, db, tenant, eval.LatestRunIDs(records))
	if err != nil {
		return nil, evaluationError(err)
	}
	activity, err := eval.RecentActivity(ctx, db, tenant, records)
	if err != nil {
		return nil, evaluationError(err)
	}
	latest := map[string]*pb.EvalRun{}
	for i := range runs {
		latest[runs[i].ID] = evalRunToProto(&runs[i])
	}
	out := &pb.ListEvaluationsResponse{Total: total}
	for _, row := range records {
		def := scheduleToProto(&row.EvalScheduleRecord)
		version := ""
		if def.EvalConfig != nil {
			version, _ = def.EvalConfig.AsMap()["dataset_version_id"].(string)
			delete(def.EvalConfig.Fields, "dataset_version_id")
		}
		e := &pb.Evaluation{
			Id: row.ID, Name: row.Name, Description: row.Description, DatasetId: row.DatasetID, DatasetVersionId: version,
			EvalTargetType: row.EvalTargetType, EvalTargetId: row.EvalTargetID, EvalConfig: def.EvalConfig, ScorerConfigIds: row.ScorerConfigIDs,
			CronExpression: row.CronExpression, Timezone: row.Timezone, Enabled: row.Enabled,
			NextRunAt: def.NextRunAt, UpdatedAt: def.UpdatedAt, Revision: row.Revision, LatestRun: latest[row.LatestRunID],
			BaselineRunId: row.BaselineRunID, RunCount: row.RunCount, ScheduleError: row.ScheduleError,
		}
		for _, point := range activity[row.ID] {
			e.RecentRuns = append(e.RecentRuns, &pb.EvaluationActivity{
				Id: point.ID, RunNumber: point.RunNumber, Status: point.Status, HasRegression: point.HasRegression, BelowMinimum: point.BelowMinimum, CreatedAt: timestamppb.New(point.CreatedAt),
			})
		}
		var gates []eval.Gate
		if err := json.Unmarshal(row.PassGates, &gates); err != nil {
			return nil, evaluationError(err)
		}
		for _, g := range gates {
			e.Gates = append(e.Gates, &pb.EvalGate{ScorerConfigId: g.ScorerConfigID, Minimum: g.Minimum})
		}
		out.Evaluations = append(out.Evaluations, e)
	}
	return out, nil
}

func (s *EvalServer) DeleteEvaluation(ctx context.Context, req *connect.Request[pb.DeleteEvaluationRequest]) (*connect.Response[pb.DeleteEvaluationResponse], error) {
	db, tenant, err := s.evaluationDB(ctx)
	if err != nil {
		return nil, err
	}
	if err := eval.DeleteSchedule(ctx, db, req.Msg.Id, tenant); err != nil {
		var state interface{ SQLState() string }
		if errors.As(err, &state) && state.SQLState() == "23503" {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("unlink the live traffic rules for this evaluation before deleting it"))
		}
		return nil, evaluationError(err)
	}
	return connect.NewResponse(&pb.DeleteEvaluationResponse{}), nil
}

// The scheduler reserves the same monthly slot as CreateEvalRun. Only the
// scheduler may set a deterministic occurrence ID or the schedule trigger.
func (s *EvalServer) LaunchScheduledEvaluation(ctx context.Context, tenant, id, runID string, revision int32) error {
	if tenant == "" || contextkeys.GetTenantID(ctx) != tenant {
		return errors.New("missing schedule tenant")
	}
	_, err := s.enqueue(ctx, &pb.CreateEvalRunRequest{EvaluationId: id}, "schedule", runID, revision)
	return err
}

func (s *EvalServer) enqueue(ctx context.Context, req *pb.CreateEvalRunRequest, trigger, runID string, revision int32) (*pb.EvalRun, error) {
	db, tenant, err := s.evaluationDB(ctx)
	if err != nil {
		return nil, err
	}
	sys, err := s.getSys(ctx)
	if err != nil {
		return nil, err
	}
	var rec *eval.EvalScheduleRecord
	var source *eval.PlaygroundSource
	if req.Playground != nil {
		if trigger != "manual" || req.EvaluationId != "" || req.EvaluationRevision != 0 {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("playground selections are only for one-off runs"))
		}
		if err := checkPlaygroundRead(ctx, db); err != nil {
			return nil, err
		}
		source, err = eval.ResolvePlayground(ctx, db, tenant, playgroundSelection(req.Playground))
		if err != nil {
			return nil, evaluationError(err)
		}
		if req.DatasetId != "" && req.DatasetId != source.DatasetID || req.DatasetVersionId != "" && req.DatasetVersionId != source.VersionID {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("the original dataset and version must match"))
		}
		trigger = "playground"
	}
	if req.EvaluationId != "" {
		rec, err = eval.GetSchedule(ctx, db, req.EvaluationId, tenant)
		if err != nil {
			return nil, evaluationError(err)
		}
		if req.EvaluationRevision != 0 && req.EvaluationRevision != rec.Revision {
			return nil, evaluationError(eval.ErrEvaluationChanged)
		}
		if trigger == "schedule" && (!rec.Enabled || revision != rec.Revision) {
			return nil, eval.ErrEvaluationChanged
		}
	} else {
		version := req.DatasetVersionId
		if version == "" && req.EvalConfig != nil {
			version, _ = req.EvalConfig.AsMap()["dataset_version_id"].(string)
		}
		dataset := req.DatasetId
		if source != nil {
			version = source.VersionID
			dataset = source.DatasetID
		}
		raw, err := definitionConfig(req.EvalConfig, version)
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
		rec = &eval.EvalScheduleRecord{TenantID: tenant, Name: req.Name, Description: req.GetDescription(), DatasetID: dataset,
			EvalConfig: raw, EvalTargetType: req.EvalTargetType, EvalTargetID: req.GetEvalTargetId(), ScorerConfigIDs: req.ScorerConfigIds}
	}
	if err := eval.ValidateDefinition(ctx, db, rec, source == nil); err != nil {
		return nil, evaluationError(err)
	}
	var config map[string]any
	if err := json.Unmarshal(rec.EvalConfig, &config); err != nil {
		return nil, evaluationError(err)
	}
	version, _ := config["dataset_version_id"].(string)
	cmd := datasetscmd.NewCreateEvalRunCommand(tenant, rec.DatasetID, rec.Name, rec.Description, rec.EvalTargetType, rec.EvalTargetID,
		contextkeys.GetUserID(ctx), "", config, rec.ScorerConfigIDs, version)
	if source != nil {
		config["playground"] = source.Selection
		cmd.PlaygroundItemIDs = source.ItemIDs
	}
	if req.EvaluationId != "" && strings.TrimSpace(req.Name) != "" {
		if len(req.Name) > 512 {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("run name too long"))
		}
		cmd.Name = strings.TrimSpace(req.Name)
	}
	cmd.EvaluationID, cmd.EvaluationRevision, cmd.Trigger, cmd.PassGates = rec.ID, rec.Revision, trigger, rec.PassGates
	if runID != "" {
		cmd.ID = runID
	}
	if err := sys.CommandBus.Dispatch(ctx, cmd); err != nil {
		return nil, datasetCommandError(err)
	}
	rows, err := datasetsquery.GetRunsByID(ctx, db, tenant, []string{cmd.ID})
	if err != nil {
		return nil, evaluationError(err)
	}
	if len(rows) != 1 {
		return nil, evaluationError(eval.ErrEvaluationChanged)
	}
	return evalRunToProto(&rows[0]), nil
}

func (g *EvalGrpcServer) SaveEvaluation(ctx context.Context, req *pb.SaveEvaluationRequest) (*pb.SaveEvaluationResponse, error) {
	resp, err := g.base.SaveEvaluation(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (g *EvalGrpcServer) GetEvaluation(ctx context.Context, req *pb.GetEvaluationRequest) (*pb.GetEvaluationResponse, error) {
	resp, err := g.base.GetEvaluation(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (g *EvalGrpcServer) ListEvaluations(ctx context.Context, req *pb.ListEvaluationsRequest) (*pb.ListEvaluationsResponse, error) {
	resp, err := g.base.ListEvaluations(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (g *EvalGrpcServer) DeleteEvaluation(ctx context.Context, req *pb.DeleteEvaluationRequest) (*pb.DeleteEvaluationResponse, error) {
	resp, err := g.base.DeleteEvaluation(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}
