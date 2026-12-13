package v1

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/structpb"

	eval_runner "github.com/everstacklabs/everstack/internal/services/eval_runner"
	datasetspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/datasets/v1"
)

// ScoreOutput scores a single output synchronously against the requested
// scorer configs and returns the scores immediately. It is the interactive
// counterpart to the background eval-run scorer loop — the playground calls it
// to fill in per-cell scores live.
//
// Tenant is resolved from the authenticated context (never the request body),
// and score configs are loaded scoped to that tenant, so a caller can never
// score against another tenant's configs. Unlike the eval runner's internal
// gateway calls, this user-facing RPC does not bypass auth.
func (s *EvalServer) ScoreOutput(
	ctx context.Context,
	req *connect.Request[datasetspb.ScoreOutputRequest],
) (*connect.Response[datasetspb.ScoreOutputResponse], error) {
	tenantID := getTenantID(ctx, req.Msg.GetTenantId())
	if tenantID == "" {
		return nil, connect.NewError(connect.CodeUnauthenticated, fmt.Errorf("tenant not resolved"))
	}

	if s.samplingRunner == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition,
			errors.New("the evaluation runner is unavailable"))
	}

	configIDs := req.Msg.GetScorerConfigIds()
	if len(configIDs) == 0 && req.Msg.Draft == nil {
		// No scorers requested: return an empty scores struct rather than error.
		empty, _ := structpb.NewStruct(map[string]interface{}{})
		return connect.NewResponse(&datasetspb.ScoreOutputResponse{Scores: empty}), nil
	}

	// NB: do NOT switch the search_path to a per-tenant schema here. This DB
	// pool enforces tenancy via `WHERE tenant_id` (see internal/database/
	// shared_pool.go), and loadScoreConfigs already filters by tenant_id.
	// Setting a per-tenant schema instead points the runner's query at a
	// non-existent/empty schema and silently returns zero configs.

	in := eval_runner.ScoreInput{
		Input:            valueToInterface(req.Msg.GetInput()),
		Output:           valueToInterface(req.Msg.GetOutput()),
		ExpectedOutput:   valueToInterface(req.Msg.GetExpectedOutput()),
		Metadata:         structToInterface(req.Msg.GetMetadata()),
		RetrievedContext: "", // interactive scoring does not run RAG retrieval
	}

	// Synthetic namespace scopes any sandbox execution for this one-off score.
	namespace := "playground-" + uuid.NewString()

	var scores map[string]any
	var err error
	if draft := req.Msg.Draft; draft != nil {
		if len(configIDs) != 0 {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("provide either a draft or saved scorers"))
		}
		cfg := draftScorer(draft)
		if err := eval_runner.ValidateAutomatedScorer(cfg); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
		scores = s.samplingRunner.ScorePreview(ctx, tenantID, namespace, in, []eval_runner.ScoreConfig{cfg})
	} else {
		scores, err = s.samplingRunner.ScoreOutputByConfigIDs(ctx, tenantID, namespace, in, configIDs)
	}
	if err != nil {
		if errors.Is(err, eval_runner.ErrInvalidEvaluation) {
			return nil, evaluationError(err)
		}
		return nil, connect.NewError(connect.CodeInternal, errors.New("could not load the selected scorers"))
	}

	scoresStruct, err := structpb.NewStruct(sanitizeScores(scores))
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to encode scores: %w", err))
	}

	return connect.NewResponse(&datasetspb.ScoreOutputResponse{Scores: scoresStruct}), nil
}

// valueToInterface converts a protobuf Value to a plain Go value, tolerating nil.
func valueToInterface(v *structpb.Value) interface{} {
	if v == nil {
		return nil
	}
	return v.AsInterface()
}

// structToInterface converts a protobuf Struct to a map, tolerating nil.
func structToInterface(s *structpb.Struct) interface{} {
	if s == nil {
		return nil
	}
	return s.AsMap()
}

// sanitizeScores coerces scorer values into forms structpb.NewStruct accepts.
// The dispatch returns float64/bool/string values plus string reasons/errors,
// all of which are already valid; any unexpected type is stringified so the
// response never fails to encode.
func sanitizeScores(scores map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(scores))
	for k, v := range scores {
		switch v.(type) {
		case nil, bool, string, float64, float32, int, int32, int64:
			out[k] = v
		default:
			out[k] = fmt.Sprintf("%v", v)
		}
	}
	return out
}

func draftScorer(d *datasetspb.CreateScoreConfigRequest) eval_runner.ScoreConfig {
	cfg := eval_runner.ScoreConfig{
		ID: uuid.NewString(), Name: firstNonEmpty(d.Name, "Draft"), DataType: d.DataType, ScorerType: d.GetScorerType(),
		OutputType: d.GetOutputType(), EvalPrompt: d.GetEvalPrompt(), EvalModel: d.GetEvalModel(),
		ScorerCode: d.GetScorerCode(), ScorerLanguage: d.GetScorerLanguage(), UseSandbox: d.GetUseSandbox(),
		UseCot: d.GetUseCot(), MinValue: d.MinValue, MaxValue: d.MaxValue, PassThreshold: d.PassThreshold, DagDefinition: d.DagDefinition,
	}
	for _, msg := range d.Messages {
		cfg.Messages = append(cfg.Messages, eval_runner.ScoreConfigMessage{Role: msg.GetRole(), Content: msg.GetContent()})
	}
	for _, c := range d.ChoiceScores {
		cfg.ChoiceScores = append(cfg.ChoiceScores, eval_runner.ScoreConfigChoice{Choice: c.GetChoice(), Score: c.GetScore()})
	}
	if p := d.ModelParams; p != nil {
		cfg.ModelParams = eval_runner.ScoreConfigModelParams{Temperature: p.Temperature, TopP: p.TopP, MaxTokens: p.MaxTokens, Stop: p.Stop, ToolChoice: p.ToolChoice}
	}
	return cfg
}

// Older integrations use only data_type. Preserve their inference path while
// checking the entire shape supplied by the editor before writing the event.
func validateScorerDefinition(d *datasetspb.CreateScoreConfigRequest) error {
	name := strings.TrimSpace(d.Name)
	if name == "" || strings.HasSuffix(name, "_reason") || strings.HasSuffix(name, "_error") {
		return fmt.Errorf("provide a scorer name without a reserved suffix")
	}
	for _, v := range []*float64{d.MinValue, d.MaxValue, d.PassThreshold} {
		if v != nil && (math.IsNaN(*v) || math.IsInf(*v, 0)) {
			return fmt.Errorf("provide finite score bounds")
		}
	}
	if d.MinValue != nil && d.MaxValue != nil && *d.MinValue > *d.MaxValue {
		return fmt.Errorf("minimum must not exceed maximum")
	}
	if d.PassThreshold != nil && (*d.PassThreshold < 0 || *d.PassThreshold > 1) {
		return fmt.Errorf("pass threshold must be between 0 and 1")
	}
	if d.GetScorerType() == "manual" {
		switch strings.ToUpper(d.DataType) {
		case "BOOLEAN", "NUMERIC", "CATEGORICAL":
			return nil
		default:
			return fmt.Errorf("select a human review grade type")
		}
	}
	if d.GetScorerType() == "" && !eval_runner.IsBuiltinScorer(d.DataType) {
		return nil
	}
	if d.DataType == "" {
		return fmt.Errorf("provide a scorer data type")
	}
	return eval_runner.ValidateAutomatedScorer(draftScorer(d))
}

// Resolve references in one read regardless of library size. The scorer
// library and these two resources have the same evals.read permission.
// Review queues are authorized separately and never included here.
func (s *DatasetServer) loadScorerUses(ctx context.Context, tenantID string, configs []*datasetspb.ScoreConfig) error {
	byID := make(map[string]*datasetspb.ScoreConfig, len(configs))
	for _, c := range configs {
		byID[c.Id] = c
	}
	rows, err := s.db.QueryxContext(ctx, `
		SELECT id, name, 'evaluation' AS kind, unnest(scorer_config_ids) AS scorer FROM eval_schedules WHERE tenant_id=$1
		UNION ALL
		SELECT id, name, 'live', unnest(scorer_config_ids) FROM sampling_eval_rules WHERE tenant_id=$1
		ORDER BY kind, name, id`, tenantID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		u := new(datasetspb.ScorerUse)
		var key string
		if err := rows.Scan(&u.Id, &u.Name, &u.Kind, &key); err != nil {
			return err
		}
		if c := byID[key]; c != nil {
			c.Uses = append(c.Uses, u)
		}
	}
	return rows.Err()
}
