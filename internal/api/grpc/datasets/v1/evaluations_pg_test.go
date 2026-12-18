package v1

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/everstacklabs/everstack/internal/commands"
	cmd "github.com/everstacklabs/everstack/internal/commands/handlers/datasets"
	"github.com/everstacklabs/everstack/internal/cqrs"
	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/database/migrations/migratedpg"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/query"
	queries "github.com/everstacklabs/everstack/internal/query/handlers/datasets"
	"github.com/everstacklabs/everstack/internal/sandbox"
	eval "github.com/everstacklabs/everstack/internal/services/eval_runner"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/datasets/v1"
)

// Exercise the same record, command, projection, worker and read paths as
// the UI and CI. Only the model gateway is replaced.
func TestPGSavedEvaluationLifecycle(t *testing.T) {
	db := migratedpg.New(t, "saved_evaluation")
	const tenant = "org-a"
	ctx, cancel := context.WithTimeout(contextkeys.WithTenantID(context.Background(), tenant), 45*time.Second)
	defer cancel()
	ctx = contextkeys.WithUserID(ctx, "user-a")
	events := database.NewInMemoryEventBus()
	projections := database.NewProjectionManager(db, events)
	if err := projections.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	cb := commands.NewCommandBus(nil, events)
	cb.RegisterHandler(cmd.NewDatasetsCommandHandler(db))
	cb.RegisterHandler(cmd.NewEvalCommandHandler(db))
	qb := query.NewQueryBus()
	qb.RegisterHandler(queries.NewListDatasetItemsQueryHandler(db))
	qb.RegisterHandler(queries.NewListScoreConfigsQueryHandler(db))
	qb.RegisterHandler(queries.NewGetEvalRunQueryHandler(db))
	qb.RegisterHandler(queries.NewListEvalRunsQueryHandler(db))
	qb.RegisterHandler(queries.NewListEvalRunItemsQueryHandler(db))
	ctx = cqrs.WithSystem(ctx, &cqrs.System{CommandBus: cb, QueryBus: qb, ProjectionManager: projections})
	s := &EvalServer{db: db, ctx: ctx}
	foreign := contextkeys.WithTenantID(ctx, "org-b")
	ds := cmd.NewCreateDatasetCommand(tenant, "Capital cities", "", "user-a", "", nil)
	example := cmd.NewCreateDatasetItemCommand(tenant, ds.ID, "user-a", "", map[string]any{"content": "Capital of France?"}, map[string]any{"content": "Paris"}, nil, "", "")
	scorer := cmd.NewCreateScoreConfigCommand(tenant, "Accuracy", "BUILTIN_EXACT_MATCH", "", "user-a", "", nil, nil, nil, "", "", "", "", false, "accuracy", "builtin", "boolean", nil, nil, nil, false, nil, nil)
	for _, c := range []commands.Command{ds, example, scorer} {
		if err := cb.Dispatch(ctx, c); err != nil {
			t.Fatalf("%s: %v", c.CommandType(), err)
		}
	}
	datasets := &DatasetServer{db: db, ctx: ctx}
	version, err := datasets.CreateDatasetVersion(ctx, connect.NewRequest(&pb.CreateDatasetVersionRequest{DatasetId: ds.ID, Label: "Original"}))
	if err != nil {
		t.Fatal(err)
	}
	vID := version.Msg.Version.Id
	config, _ := structpb.NewStruct(map[string]any{"prompt_id": "prompt-fixture", "prompt_messages": []any{map[string]any{"role": "user", "content": "Answer this: {{input}}"}}})
	def := &pb.Evaluation{Name: "Geography", DatasetId: ds.ID, DatasetVersionId: vID, EvalTargetType: "model", EvalTargetId: "sample", EvalConfig: config, ScorerConfigIds: []string{scorer.ID}, Gates: []*pb.EvalGate{{ScorerConfigId: scorer.ID, Minimum: .95}}}
	save := func(ctx context.Context, e *pb.Evaluation) (*pb.Evaluation, error) {
		res, err := s.SaveEvaluation(ctx, connect.NewRequest(&pb.SaveEvaluationRequest{Evaluation: e}))
		if err != nil {
			return nil, err
		}
		return res.Msg.Evaluation, nil
	}
	if _, err := save(foreign, def); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("cross-tenant dataset accepted: %v", err)
	}
	saved, err := save(ctx, def)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		ctx    context.Context
		prompt string
		want   int32
	}{
		{ctx, "prompt-fixture", 1}, {foreign, "prompt-fixture", 0}, {ctx, "another-prompt", 0},
	} {
		list, err := s.ListEvaluations(tc.ctx, connect.NewRequest(&pb.ListEvaluationsRequest{PromptId: tc.prompt}))
		if err != nil || list.Msg.Total != tc.want || len(list.Msg.Evaluations) != int(tc.want) {
			t.Fatalf("prompt filter: %v %v", list, err)
		}
	}
	if saved.Revision != 1 || saved.RunCount != 0 || saved.Enabled || saved.NextRunAt != nil || len(saved.Gates) != 1 {
		t.Fatalf("new evaluation: %v", saved)
	}
	get := connect.NewRequest(&pb.GetEvaluationRequest{Id: saved.Id})
	if _, err := s.GetEvaluation(foreign, get); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("foreign read: %v", err)
	}
	edit := proto.Clone(saved).(*pb.Evaluation)
	edit.Enabled = true
	edit.CronExpression = "0 6 * * 1-5"
	edit.Timezone = "Asia/Kolkata"
	edited, err := save(ctx, edit)
	if err != nil || edited.Revision != 2 || edited.NextRunAt == nil {
		t.Fatalf("schedule: %v (%v)", edited, err)
	}
	if _, err := save(ctx, saved); connect.CodeOf(err) != connect.CodeAborted {
		t.Fatalf("stale update: %v", err)
	}
	launch := connect.NewRequest(&pb.CreateEvalRunRequest{EvaluationId: saved.Id, EvaluationRevision: saved.Revision, TenantId: tenant, Ci: true})
	if _, err := s.CreateEvalRun(foreign, launch); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("foreign launch: %v", err)
	}
	if _, err := s.CreateEvalRun(ctx, launch); connect.CodeOf(err) != connect.CodeAborted {
		t.Fatalf("stale launch: %v", err)
	}
	launch.Msg.EvaluationRevision = edited.Revision
	launched, err := s.CreateEvalRun(ctx, launch)
	if err != nil {
		t.Fatal(err)
	}
	run := launched.Msg.EvalRun
	if run.Trigger != "ci" || run.EvaluationRevision != 2 || run.EvaluationId != saved.Id || len(run.GateResults) != 1 || run.GateResults[0].Actual != nil {
		t.Fatalf("new CI run: %v", run)
	}
	if _, err := db.ExecContext(ctx, "UPDATE score_configs SET name='Changed' WHERE id=$1", scorer.ID); err != nil {
		t.Fatal(err)
	}
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var body struct {
			Model    string
			Messages []struct{ Content string }
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.Model != "sample" || len(body.Messages) != 1 || req.Header.Get("x-tenant-id") != tenant || req.URL.Path != "/v1/chat/completions" {
			t.Errorf("gateway payload: %+v (%v)", body, err)
		}
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"Paris"}}],"usage":{"total_tokens":12}}`)
	}))
	defer model.Close()
	t.Setenv("MF_EVAL_RUNNER_GATEWAY_URL", model.URL)
	eval.Start(ctx, eval.RunnerOpts{DB: db})
	read := connect.NewRequest(&pb.GetEvalRunRequest{Id: run.Id, TenantId: tenant})
	for run.Status == "pending" || run.Status == "running" {
		if ctx.Err() != nil {
			t.Fatalf("worker timed out: %v", run)
		}
		time.Sleep(50 * time.Millisecond)
		res, err := s.GetEvalRun(ctx, read)
		if err != nil {
			t.Fatal(err)
		}
		run = res.Msg.EvalRun
	}
	if run.Status != "completed" || run.CompletedItems != 1 || len(run.GateResults) != 1 || !run.GateResults[0].Passed || run.GateResults[0].ScorerName != "Accuracy" || run.GateResults[0].GetActual() != 1 {
		t.Fatalf("worker result: %v", run)
	}
	history := connect.NewRequest(&pb.ListScoreEvidenceRequest{ScorerId: scorer.ID, Limit: 1})
	if rows, err := s.ListRunScores(ctx, history); err != nil || len(rows.Msg.Scores) != 1 || !rows.Msg.Scores[0].Value.GetBoolValue() || rows.Msg.Scores[0].ScorerName != "Accuracy" || rows.Msg.Scores[0].ParentId != run.Id {
		t.Fatalf("frozen scorer history %v %v", rows, err)
	}
	if rows, err := s.ListRunScores(foreign, history); err != nil || len(rows.Msg.Scores) != 0 {
		t.Fatalf("foreign scores %v %v", rows, err)
	}
	if _, err := s.SetBaseline(ctx, connect.NewRequest(&pb.SetBaselineRequest{EvalRunId: run.Id})); err != nil {
		t.Fatal(err)
	}
	overview, err := s.GetEvaluation(ctx, get)
	if err != nil {
		t.Fatal(err)
	}
	e := overview.Msg.Evaluation
	if run.RunNumber != 1 || e.RunCount != 1 || len(e.RecentRuns) != 1 || e.RecentRuns[0].RunNumber != 1 || e.RecentRuns[0].Id != run.Id || e.RecentRuns[0].BelowMinimum || e.BaselineRunId != run.Id || e.GetLatestRun().GetId() != run.Id {
		t.Fatalf("overview: %v", e)
	}
	library, err := datasets.ListScoreConfigs(ctx, connect.NewRequest(&pb.ListScoreConfigsRequest{IncludeUses: true}))
	if err != nil || library.Msg.Total != 1 || len(library.Msg.ScoreConfigs[0].Uses) != 1 || library.Msg.ScoreConfigs[0].Uses[0].Id != e.Id {
		t.Fatalf("dependencies: %v (%v)", library, err)
	}
	if _, err := datasets.DeleteScoreConfig(ctx, connect.NewRequest(&pb.DeleteScoreConfigRequest{Id: scorer.ID})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("deleted active scorer: %v", err)
	}
	// Force a database-level failure after the first row would have
	// succeeded. No partial write and no change to the existing example.
	first := cmd.NewCreateDatasetItemCommand(tenant, ds.ID, "user-a", "", map[string]any{"x": "test"}, nil, nil, "", "")
	batch := cmd.NewCreateDatasetItemBatchCommand(tenant, ds.ID, "user-a", "", []cmd.CreateDatasetItemCommand{*first, *example})
	if err := cb.Dispatch(ctx, batch); err == nil {
		t.Fatal("expected duplicate id failure")
	}
	var rows int
	if err := db.Get(&rows, "SELECT count(*) FROM dataset_items WHERE dataset_id=$1", ds.ID); err != nil || rows != 1 {
		t.Fatalf("partial import %d %v", rows, err)
	}
	del := connect.NewRequest(&pb.DeleteDatasetItemRequest{Id: example.ID})
	for i := 0; i < 2; i++ {
		if _, err := datasets.DeleteDatasetItem(ctx, del); err != nil {
			t.Fatal(err)
		}
	}
	page := connect.NewRequest(&pb.ListDatasetItemsRequest{DatasetId: ds.ID, DatasetVersionId: vID, Search: "franCE", Limit: proto.Int32(1)})
	frozen, err := datasets.ListDatasetItems(ctx, page)
	if err != nil || frozen.Msg.Total != 1 || len(frozen.Msg.Items) != 1 || frozen.Msg.Items[0].ExpectedOutput.AsMap()["content"] != "Paris" {
		t.Fatalf("version search: %v %v", frozen, err)
	}
	if foreignPage, err := datasets.ListDatasetItems(foreign, page); err != nil || foreignPage.Msg.Total != 0 {
		t.Fatalf("foreign snapshot: %v %v", foreignPage, err)
	}
	page.Msg.DatasetVersionId = ""
	if live, err := datasets.ListDatasetItems(ctx, page); err != nil || live.Msg.Total != 0 {
		t.Fatalf("deleted dataset item still present: %v %v", live, err)
	}
	results, err := s.GetEvalRunItems(ctx, connect.NewRequest(&pb.GetEvalRunItemsRequest{EvalRunId: run.Id, Search: "Paris", Limit: proto.Int32(1)}))
	if err != nil || results.Msg.Total != 1 || len(results.Msg.Items) != 1 || results.Msg.Items[0].ExpectedOutput.AsMap()["content"] != "Paris" {
		t.Fatalf("lost history: %v %v", results, err)
	}
	checkReq := connect.NewRequest(&pb.StartEvaluationCheckRequest{EvaluationId: saved.Id})
	if _, err := s.StartEvaluationCheck(foreign, checkReq); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("foreign check launch: %v", err)
	}
	again, err := s.StartEvaluationCheck(ctx, checkReq)
	if err != nil {
		t.Fatal(err)
	}
	if again.Msg.BaselineRunId != run.Id || again.Msg.EvaluationRevision != edited.Revision || len(again.Msg.Gates) != 1 {
		t.Fatalf("CI launch did not capture the saved definition and baseline: %v", again.Msg)
	}
	// A promotion or removal after launch must not change the CI gate.
	if _, err := db.ExecContext(ctx, "UPDATE eval_runs SET is_baseline=false WHERE tenant_id=$1 AND id=$2", tenant, run.Id); err != nil {
		t.Fatal(err)
	}
	checkPoll := connect.NewRequest(&pb.GetEvaluationCheckRequest{EvaluationId: saved.Id, RunId: again.Msg.RunId})
	if _, err := s.GetEvaluationCheck(foreign, checkPoll); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("foreign check read: %v", err)
	}
	if _, err := s.GetEvaluationCheck(ctx, connect.NewRequest(&pb.GetEvaluationCheckRequest{EvaluationId: "another", RunId: again.Msg.RunId})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("another evaluation read: %v", err)
	}
	replay := &pb.EvalRun{Id: again.Msg.RunId, Status: "pending"}
	for replay.Status == "pending" || replay.Status == "running" {
		time.Sleep(50 * time.Millisecond)
		res, err := s.GetEvalRun(ctx, connect.NewRequest(&pb.GetEvalRunRequest{Id: replay.Id}))
		if err != nil {
			t.Fatal(err)
		}
		replay = res.Msg.EvalRun
	}
	result, err := s.GetEvaluationCheck(ctx, checkPoll)
	if err != nil {
		t.Fatal(err)
	}
	if c := result.Msg; c.BaselineRunId != run.Id || c.GetOverall().GetPaired() != 1 || len(c.GateResults) != 1 || !c.GateResults[0].Passed || len(c.Scores) != 1 || c.Scores[0].GetAverage() != 1 || c.Scores[0].Count != 1 {
		t.Fatalf("invalid aggregate check result: %v", c)
	}
	if err := eval.SetBaseline(ctx, db, tenant, run.Id); err != nil {
		t.Fatal(err)
	}
	if replay.RunNumber != 2 || replay.Status != "completed" || replay.CompletedItems != 1 || !replay.GateResults[0].Passed || replay.GateResults[0].ScorerName != "Changed" {
		t.Fatalf("rerun from deleted example: %v", replay)
	}
	datasetHealth, err := eval.DatasetQuality(ctx, db, tenant, e.Id)
	if err != nil || len(datasetHealth) != 1 || datasetHealth[0].RunNumber != 2 || datasetHealth[0].Mean == nil || *datasetHealth[0].Mean != 1 || datasetHealth[0].Minimum == nil || *datasetHealth[0].Minimum != .95 {
		t.Fatalf("quality snapshot %+v, %v", datasetHealth, err)
	}
	if data, err := s.GetDatasetQuality(foreign, connect.NewRequest(&pb.GetDatasetQualityRequest{EvaluationId: e.Id})); err != nil || len(data.Msg.Measures) != 0 {
		t.Fatalf("foreign quality %v %v", data, err)
	}
	if _, err := s.GetTrafficQuality(ctx, connect.NewRequest(&pb.GetTrafficQualityRequest{Days: 90})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("unbounded traffic history %v", err)
	}
	comparison, err := s.CompareEvalRuns(ctx, connect.NewRequest(&pb.CompareEvalRunsRequest{EvalRunIds: []string{run.Id, replay.Id}, Persist: true}))
	if err != nil {
		t.Fatal(err)
	}
	report := comparison.Msg
	if report.ComparisonId == "" || report.Overall.Paired != 1 || report.Overall.CostPairs != 0 || len(report.ScorerResults) != 1 ||
		report.ScorerResults[0].ScorerId != scorer.ID || report.ScorerResults[0].Name != "Changed" || report.ScorerResults[0].Unchanged != 1 || !report.ScorerResults[0].IsBoolean {
		t.Fatalf("compared renamed scorer: %+v", report)
	}
	next := &pb.ListComparisonRowsRequest{ComparisonId: report.ComparisonId, Search: "pARis", Change: "unchanged", Scorer: "Changed", Sort: "drop"}
	detail, err := s.ListComparisonRows(ctx, connect.NewRequest(next))
	if err != nil || detail.Msg.Total != 1 || detail.Msg.Unchanged != 1 || len(detail.Msg.Rows) != 1 {
		t.Fatalf("page = %+v, %v", detail, err)
	}
	pair := detail.Msg.Rows[0]
	if pair.RowNumber != 1 || pair.ExpectedOutput.AsMap()["content"] != "Paris" || pair.Input.AsMap()["content"] != "Capital of France?" ||
		pair.BaselineItemId != results.Msg.Items[0].Id || pair.CandidateItemId == "" || !pair.ScorerDeltas[0].IsBoolean {
		t.Fatalf("lost comparison evidence %+v", pair)
	}
	if _, err := s.ListComparisonRows(foreign, connect.NewRequest(next)); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("other tenant comparison: %v", err)
	}
	next.Change = "worse"
	if detail, err := s.ListComparisonRows(ctx, connect.NewRequest(next)); err != nil || detail.Msg.Total != 0 || detail.Msg.Unchanged != 1 {
		t.Fatalf("wrong change totals %+v, %v", detail, err)
	}
	next.Change = "unknown"
	if _, err := s.ListComparisonRows(ctx, connect.NewRequest(next)); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("unknown change %v", err)
	}
	// An intentionally worse pair lets the review queue and Playground
	// resolve their rows independently against the same comparison.
	if _, err := db.ExecContext(ctx, `UPDATE eval_run_items SET scores='{"Changed":false}' WHERE id=$1 AND tenant_id=$2`, pair.CandidateItemId, tenant); err != nil {
		t.Fatal(err)
	}
	selection := &pb.PlaygroundSelection{RunId: replay.Id, ComparisonId: report.ComparisonId, ScorerId: scorer.ID, Subset: "worse"}
	preview := connect.NewRequest(&pb.GetPlaygroundPageRequest{Selection: selection})
	if _, err := s.GetPlaygroundPage(foreign, preview); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("foreign selection: %v", err)
	}
	for _, subset := range []string{"worse", "all", "random"} {
		selection.Subset = subset
		r, err := s.GetPlaygroundPage(ctx, preview)
		if err != nil || r.Msg.Total != 1 || len(r.Msg.Rows) != 1 || r.Msg.Rows[0].BaselineItemId != pair.CandidateItemId ||
			r.Msg.Rows[0].Input.AsMap()["content"] != "Capital of France?" || r.Msg.Rows[0].CandidateItemId != "" || len(r.Msg.Metrics) != 1 ||
			r.Msg.Metrics[0].Original == nil || r.Msg.Metrics[0].GetOriginal() != 0 || r.Msg.Metrics[0].Draft != nil {
			t.Fatalf("%s preview: %+v %v", subset, r, err)
		}
	}
	selection.Subset = "worse"
	selection.ScorerId = "other"
	if r, err := s.GetPlaygroundPage(ctx, preview); err != nil || r.Msg.Total != 0 {
		t.Fatalf("wrong scorer matched: %v %v", r, err)
	}
	selection.ScorerId = scorer.ID
	selection.RunId = run.Id
	if _, err := s.GetPlaygroundPage(ctx, preview); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("reversed pair: %v", err)
	}
	selection.RunId = replay.Id
	rerun := connect.NewRequest(&pb.CreateEvalRunRequest{Playground: selection, EvalTargetType: "model", EvalTargetId: proto.String("sample"), Name: "Draft", ScorerConfigIds: []string{scorer.ID}, EvalConfig: config})
	if _, err := s.CreateEvalRun(foreign, rerun); err == nil {
		t.Fatal("foreign launch accepted")
	}
	rerun.Msg.Ci = true
	if _, err := s.CreateEvalRun(ctx, rerun); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("CI with selected failures: %v", err)
	}
	rerun.Msg.Ci = false
	started, err := s.CreateEvalRun(ctx, rerun)
	if err != nil {
		t.Fatal(err)
	}
	draft := started.Msg.EvalRun
	if draft.TotalItems != 1 || draft.Trigger != "playground" || draft.DatasetVersionId != vID || draft.EvaluationId != "" {
		t.Fatalf("draft %+v", draft)
	}
	for draft.Status == "pending" || draft.Status == "running" {
		time.Sleep(50 * time.Millisecond)
		r, err := s.GetEvalRun(ctx, connect.NewRequest(&pb.GetEvalRunRequest{Id: draft.Id}))
		if err != nil {
			t.Fatal(err)
		}
		draft = r.Msg.EvalRun
	}
	if draft.Status != "completed" || draft.CompletedItems != 1 {
		t.Fatalf("draft did not run %+v", draft)
	}
	for _, tc := range []struct {
		ctx  context.Context
		want int32
	}{{ctx, 1}, {foreign, 0}} {
		page, err := s.ListEvalRuns(tc.ctx, connect.NewRequest(&pb.ListEvalRunsRequest{RunTrigger: proto.String("playground")}))
		if err != nil || page.Msg.Total != tc.want || len(page.Msg.EvalRuns) != int(tc.want) || tc.want == 1 && page.Msg.EvalRuns[0].Id != draft.Id {
			t.Fatalf("draft filter: %v %v", page, err)
		}
	}
	draftRequest := connect.NewRequest(&pb.GetPlaygroundPageRequest{DraftRunId: draft.Id})
	if _, err := s.CancelEvalRun(ctx, connect.NewRequest(&pb.CancelEvalRunRequest{Id: run.Id})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("late stop could change a completed baseline: %v", err)
	}
	if _, err := s.RetryEvalRun(ctx, connect.NewRequest(&pb.RetryEvalRunRequest{Id: replay.Id})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("a no-op retry could discard a comparison: %v", err)
	}
	if _, err := s.GetPlaygroundPage(foreign, draftRequest); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("foreign draft: %v", err)
	}
	draftPage, err := s.GetPlaygroundPage(ctx, draftRequest)
	if err != nil || draftPage.Msg.Total != 1 || len(draftPage.Msg.Rows) != 1 || draftPage.Msg.Rows[0].CandidateItemId == "" ||
		draftPage.Msg.Rows[0].CandidateItemId == pair.CandidateItemId || draftPage.Msg.Rows[0].BaselineItemId != pair.CandidateItemId ||
		draftPage.Msg.AgainstRunId != run.Id || len(draftPage.Msg.Metrics) != 2 || draftPage.Msg.Metrics[0].Better != 1 ||
		draftPage.Msg.Metrics[0].GetDraft() != 1 || draftPage.Msg.Metrics[1].Kind != "words" || draftPage.Msg.Metrics[1].GetDraft() != 1 {
		t.Fatalf("draft draftPage %+v %v", draftPage, err)
	}
	if _, err := s.GetEvaluationCheck(ctx, connect.NewRequest(&pb.GetEvaluationCheckRequest{EvaluationId: saved.Id, RunId: draft.Id})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("draft returned to a CI key: %v", err)
	}
	if err := eval.SetBaseline(ctx, db, tenant, draft.Id); err == nil {
		t.Fatal("draft can overwrite a baseline")
	}
	if q, err := eval.DatasetQuality(ctx, db, tenant, ""); err != nil || len(q) != 1 || q[0].RunID != replay.Id {
		t.Fatalf("draft displaced real results: %v %v", q, err)
	}
	if _, err := s.RetryEvalRun(ctx, connect.NewRequest(&pb.RetryEvalRunRequest{Id: replay.Id, RetryAll: true})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("source can be changed: %v", err)
	}
	db.MustExec(`UPDATE eval_schedules SET scorer_config_ids='{}' WHERE id=$1`, e.Id)
	if q, err := eval.DatasetQuality(ctx, db, tenant, ""); err != nil || len(q) != 0 {
		t.Fatalf("removed scorer still in current quality: %v %v", q, err)
	}
	db.MustExec(`UPDATE eval_schedules SET scorer_config_ids=ARRAY[$2::text] WHERE id=$1`, e.Id, scorer.ID)
	if _, err := s.DeleteEvaluation(ctx, connect.NewRequest(&pb.DeleteEvaluationRequest{Id: e.Id})); err != nil {
		t.Fatal(err)
	}
	if q, err := eval.DatasetQuality(ctx, db, tenant, ""); err != nil || len(q) != 0 {
		t.Fatalf("deleted definition still in current quality: %v %v", q, err)
	}
	if _, err := s.GetEvaluation(ctx, get); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("deleted evaluation: %v", err)
	}
	if _, err := s.GetEvalRun(ctx, read); err != nil {
		t.Fatalf("deletion removed history: %v", err)
	}
}

type previewSandboxBackend struct {
	sandbox.Backend
	lists atomic.Int32
}

func (*previewSandboxBackend) Name() string { return "preview-test" }
func (b *previewSandboxBackend) List(context.Context) ([]*sandbox.Instance, error) {
	b.lists.Add(1)
	return nil, nil
}

func TestPGScorerDraftAndReplacement(t *testing.T) {
	db := migratedpg.New(t, "scorer_draft")
	ctx, cancel := context.WithTimeout(contextkeys.WithTenantID(context.Background(), "test-team"), 30*time.Second)
	defer cancel()
	ctx = contextkeys.WithUserID(ctx, "author")
	bus := database.NewInMemoryEventBus()
	pm := database.NewProjectionManager(db, bus)
	if err := pm.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	cb := commands.NewCommandBus(nil, bus)
	cb.RegisterHandler(cmd.NewDatasetsCommandHandler(db))
	qb := query.NewQueryBus()
	qb.RegisterHandler(queries.NewGetScoreConfigQueryHandler(db))
	ctx = cqrs.WithSystem(ctx, &cqrs.System{CommandBus: cb, QueryBus: qb, ProjectionManager: pm})
	s := &DatasetServer{db: db, ctx: ctx}
	// Isolate calls made by previews from the periodic sandbox reaper.
	t.Setenv("EVS_SANDBOX_RECONCILER_ENABLED", "true")
	backend := &previewSandboxBackend{}
	manager := sandbox.NewManager(backend, sandbox.GlobalSandboxConfig{MaxSandboxes: 1})
	t.Cleanup(func() { _ = manager.DestroyAll(context.Background()) })
	initialLists := backend.lists.Load()
	e := &EvalServer{db: db, ctx: ctx, samplingRunner: eval.Start(ctx, eval.RunnerOpts{DB: db, SandboxMgr: manager})}
	judge := &pb.CreateScoreConfigRequest{
		Name: "Resolution", DataType: "LLM_JUDGE", ScorerType: proto.String("llm_judge"), OutputType: proto.String("choice"),
		Slug: proto.String("resolution"), EvalModel: proto.String("judge/model"), PassThreshold: proto.Float64(.6),
		Messages:     []*pb.ScoreConfigMessage{{Role: "user", Content: "Grade {{output}}"}},
		ChoiceScores: []*pb.ChoiceScore{{Choice: "yes", Score: 1}, {Choice: "no", Score: 0}},
		UseCot:       proto.Bool(true), ModelParams: &pb.ModelParams{Temperature: proto.Float64(0), MaxTokens: proto.Int32(200)},
	}
	res, err := s.CreateScoreConfig(ctx, connect.NewRequest(judge))
	if err != nil {
		t.Fatal(err)
	}
	assertJudge := func(c *pb.ScoreConfig) {
		t.Helper()
		if c.Slug != "resolution" || c.ScorerType != "llm_judge" || c.OutputType != "choice" || c.EvalModel != "judge/model" || c.GetPassThreshold() != .6 || !c.UseCot ||
			len(c.Messages) != 1 || c.Messages[0].Content != "Grade {{output}}" || len(c.ChoiceScores) != 2 || c.ChoiceScores[0].Score != 1 ||
			c.ModelParams.GetMaxTokens() != 200 || c.ModelParams.Temperature == nil {
			t.Fatalf("lost definition: %v", c)
		}
	}
	assertJudge(res.Msg.ScoreConfig)
	id := res.Msg.ScoreConfig.Id
	patch, err := s.UpdateScoreConfig(ctx, connect.NewRequest(&pb.UpdateScoreConfigRequest{Id: id, Description: proto.String("For support")}))
	if err != nil {
		t.Fatal(err)
	}
	assertJudge(patch.Msg.ScoreConfig)
	draft := &pb.CreateScoreConfigRequest{Name: judge.Name, DataType: "BUILTIN_CONTAINS", ScorerType: proto.String("builtin"), OutputType: proto.String("boolean"), EvalPrompt: proto.String(`{"needle":"Canberra"}`)}
	input := &pb.ScoreOutputRequest{Draft: draft, Output: structpb.NewStringValue("The capital is Canberra.")}
	score := func() {
		t.Helper()
		result, err := e.ScoreOutput(ctx, connect.NewRequest(input))
		if err != nil || result.Msg.Scores.AsMap()["Resolution"] != true {
			t.Fatalf("score: %v %v", result, err)
		}
	}
	score()
	original, err := s.GetScoreConfig(ctx, connect.NewRequest(&pb.GetScoreConfigRequest{Id: id}))
	if err != nil {
		t.Fatal(err)
	}
	assertJudge(original.Msg.ScoreConfig)
	full := &pb.UpdateScoreConfigRequest{Id: id, ReplaceDefinition: true, Name: &draft.Name, DataType: &draft.DataType, ScorerType: draft.ScorerType, OutputType: draft.OutputType, EvalPrompt: draft.EvalPrompt}
	updated, err := s.UpdateScoreConfig(ctx, connect.NewRequest(full))
	if err != nil {
		t.Fatal(err)
	}
	c := updated.Msg.ScoreConfig
	if c.DataType != draft.DataType || c.EvalModel != "" || c.UseCot || c.PassThreshold != nil || c.ModelParams.GetMaxTokens() != 0 || len(c.ChoiceScores) != 0 || len(c.Messages) != 0 || c.Description != "" {
		t.Fatalf("stale definition: %v", c)
	}
	input.Draft = nil
	input.ScorerConfigIds = []string{id}
	score()
	if backend.lists.Load() != initialLists {
		t.Error("built-in previews should not enumerate the gateway's sandboxes")
	}
	for _, ids := range [][]string{{"unavailable"}, {id, id}} {
		_, err := e.ScoreOutput(ctx, connect.NewRequest(&pb.ScoreOutputRequest{ScorerConfigIds: ids, Output: input.Output}))
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("invalid scorer selection returned %v", err)
		}
	}
	full.EvalPrompt = nil
	if _, err := s.UpdateScoreConfig(ctx, connect.NewRequest(full)); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("accepted missing needle: %v", err)
	}
	score()
	if _, err := s.CreateScoreConfig(ctx, connect.NewRequest(draft)); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("duplicate name: %v", err)
	}
}
