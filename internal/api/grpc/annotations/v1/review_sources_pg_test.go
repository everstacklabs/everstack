package v1

import (
	"context"
	"errors"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/everstacklabs/everstack/internal/commands"
	ann "github.com/everstacklabs/everstack/internal/commands/handlers/annotations"
	cmd "github.com/everstacklabs/everstack/internal/commands/handlers/datasets"
	"github.com/everstacklabs/everstack/internal/cqrs"
	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/database/migrations/migratedpg"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/query"
	aq "github.com/everstacklabs/everstack/internal/query/handlers/annotations"
	eval "github.com/everstacklabs/everstack/internal/services/eval_runner"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/annotations/v1"
)

func TestPGReviewSources(t *testing.T) {
	db := migratedpg.New(t, "review_sources")
	const tenant = "org-a"
	ctx := contextkeys.WithUserID(contextkeys.WithTenantID(context.Background(), tenant), "a")
	events := database.NewInMemoryEventBus()
	projections := database.NewProjectionManager(db, events)
	if err := projections.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	cb := commands.NewCommandBus(nil, events)
	cb.RegisterHandler(cmd.NewDatasetsCommandHandler(db))
	cb.RegisterHandler(cmd.NewEvalCommandHandler(db))
	cb.RegisterHandler(ann.NewAnnotationsCommandHandler(db))
	qb := query.NewQueryBus()
	qb.RegisterHandler(aq.NewGetQueueByIDHandler(db))
	ctx = cqrs.WithSystem(ctx, &cqrs.System{CommandBus: cb, QueryBus: qb, ProjectionManager: projections})
	s := &Server{db: db, ctx: ctx}
	dispatch := func(c commands.Command) {
		t.Helper()
		if err := cb.Dispatch(ctx, c); err != nil {
			t.Fatalf("%s: %v", c.CommandType(), err)
		}
	}
	ds := cmd.NewCreateDatasetCommand(tenant, "Questions", "", "a", "", nil)
	dispatch(ds)
	q := ann.NewCreateQueueCommand(tenant, "Review", "", "active", "manual", nil, []string{"a"}, "", "a", "")
	dispatch(q)
	run := cmd.NewCreateEvalRunCommand(tenant, ds.ID, "answers", "", "model", "sample", "a", "", nil, nil, "")
	dispatch(run)
	for i, scores := range []string{`{"grade":false}`, `{"grade":0}`, `{"grade":"0"}`, `{"grade":1}`, `{"grade":false}`} {
		trace := ""
		if i < 2 {
			trace = "linked"
		}
		item := cmd.NewCreateDatasetItemCommand(tenant, ds.ID, "a", "", map[string]any{"content": i}, nil, nil, trace, "")
		dispatch(item)
		status := "completed"
		if i == 4 {
			status = "failed"
		}
		if _, err := db.Exec(`INSERT INTO eval_run_items (id,eval_run_id,dataset_item_id,tenant_id,status,scores)
        VALUES($1,$2,$3,$4,$5,$6)`, "item"+string(rune('a'+i)), run.ID, item.ID, tenant, status, scores); err != nil {
			t.Fatal(err)
		}
	}
	del := func() error { return cb.Dispatch(ctx, cmd.NewDeleteEvalRunCommand(run.ID, tenant, "a", "")) }
	if err := del(); !errors.Is(err, database.ErrProtectedRun) {
		t.Fatalf("pending delete = %v", err)
	}
	if _, err := db.Exec(`UPDATE eval_runs SET status='completed',is_baseline=true WHERE id=$1`, run.ID); err != nil {
		t.Fatal(err)
	}
	if err := del(); !errors.Is(err, database.ErrProtectedRun) {
		t.Fatalf("baseline delete = %v", err)
	}
	if _, err := db.Exec(`UPDATE eval_runs SET is_baseline=false WHERE id=$1`, run.ID); err != nil {
		t.Fatal(err)
	}
	req := &pb.AddItemsToQueueBatchRequest{TenantId: "org-b", QueueId: q.ID, EvalRunId: run.ID, ZeroScores: true, MaxItems: 1}
	if _, err := s.AddItemsToQueueBatch(contextkeys.WithUserID(ctx, "b"), connect.NewRequest(req)); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("other reviewer %v", err)
	}
	if rows, err := s.reviewBatch(ctx, "org-b", req); err != nil {
		t.Fatal(err)
	} else if len(rows) > 0 {
		t.Fatal("foreign responses")
	}
	add := func(n int32) []*pb.AnnotationQueueItem {
		t.Helper()
		res, err := s.AddItemsToQueueBatch(ctx, connect.NewRequest(req))
		if err != nil {
			t.Fatal(err)
		}
		if res.Msg.AddedCount != n || int32(len(res.Msg.Items)) != n {
			t.Fatalf("added %d, want %d", res.Msg.AddedCount, n)
		}
		return res.Msg.Items
	}
	first, second := add(1)[0], add(1)[0]
	if first.EvalRunItemId == second.EvalRunItemId || first.EvalRunItemId != "itema" || second.EvalRunItemId != "itemb" {
		t.Fatalf("unexpected zeroes %q %q", first.EvalRunItemId, second.EvalRunItemId)
	}
	add(0)
	if err := del(); !errors.Is(err, database.ErrReviewedRun) {
		t.Fatalf("delete in review = %v", err)
	}
	req.ZeroScores = false
	req.MaxItems = 100
	add(2)
	req.DatasetId = ds.ID
	if _, err := s.AddItemsToQueueBatch(ctx, connect.NewRequest(req)); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("mixed sources %v", err)
	}
	req.EvalRunId = ""
	if got := add(1)[0].TraceId; got != "linked" {
		t.Fatalf("trace = %q", got)
	}
	add(0)
	fresh, err := s.newTraceIDs(ctx, tenant, q.ID, []string{"linked", "new", "new", ""})
	if err != nil || len(fresh) != 1 || fresh[0].TraceID != "new" {
		t.Fatalf("new traces = %+v, %v", fresh, err)
	}

	// Compare, Playground and review must identify the same candidate,
	// even when only one scorer is selected.
	cfg := cmd.NewCreateScoreConfigCommand(tenant, "Match", "BUILTIN_EXACT_MATCH", "", "a", "", nil, nil, nil, "", "", "", "", false, "match", "builtin", "boolean", nil, nil, nil, false, nil, nil)
	dispatch(cfg)
	origin := cmd.NewCreateEvalRunCommand(tenant, ds.ID, "original", "", "model", "sample", "a", "", nil, []string{cfg.ID}, "")
	candidate := cmd.NewCreateEvalRunCommand(tenant, ds.ID, "shorter", "", "model", "sample", "a", "", nil, []string{cfg.ID}, "")
	dispatch(origin)
	dispatch(candidate)
	if _, err := db.Exec(`UPDATE eval_runs SET status='completed',total_items=2,completed_items=2 WHERE id IN ($1,$2)`, origin.ID, candidate.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO eval_run_items (id,eval_run_id,dataset_item_id,tenant_id,status,scores)
        SELECT 'base-'||id,$1,dataset_item_id,tenant_id,'completed','{"Match":true}'::jsonb FROM eval_run_items WHERE id IN ('itema','itemb')
        UNION ALL SELECT 'draft-'||id,$2,dataset_item_id,tenant_id,'completed',jsonb_build_object('Match',id='itemb') FROM eval_run_items WHERE id IN ('itema','itemb')`, origin.ID, candidate.ID); err != nil {
		t.Fatal(err)
	}
	comparison, err := eval.ComputeComparison(ctx, db, tenant, origin.ID, candidate.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	checks := ann.NewCreateQueueCommand(tenant, "Verify checks", "", "active", "manual", []string{cfg.ID}, []string{"a"}, "", "a", "")
	dispatch(checks)
	req = &pb.AddItemsToQueueBatchRequest{QueueId: checks.ID, ComparisonId: comparison.ComparisonID, ScorerId: cfg.ID}
	item := add(1)[0]
	if item.EvalRunItemId != "draft-itema" {
		t.Fatalf("reviewed %q", item.EvalRunItemId)
	}
	add(0)
	// The gateway attaches the exact live decision when queuing flags.
	flags := ann.NewAddItemsToQueueBatchCommand(tenant, checks.ID, []ann.BatchItem{{TraceID: "flagged", LiveEvidence: &ann.LiveReviewEvidence{
		RuleID: "traffic", ScorerID: cfg.ID, Value: false,
	}}}, "a", "")
	dispatch(flags)
	now := time.Now()
	for id, grade := range map[string]bool{item.Id: false, flags.Items[0].ID: true} {
		if err := database.ApplyAnnotationReview(ctx, db, &database.AnnotationReview{TenantID: tenant, ItemID: id, UserID: "a", CompletedBy: "a", CompletedAt: now, Status: "completed",
			Scores: []database.ReviewGrade{{ID: "grade-" + id, ScoreConfigID: cfg.ID, Value: grade, CreatedAt: now}}}, false); err != nil {
			t.Fatal(err)
		}
	}
	health, _, err := eval.ReviewQuality(ctx, db, tenant, "a", eval.ReviewQualityFilter{Days: 7})
	if err != nil || len(health) != 1 || health[0].Reviewed != 2 || health[0].Comparable != 2 || health[0].Agreed != 1 || health[0].Waiting != 0 {
		t.Fatalf("review agreement %+v, %v", health, err)
	}
	health, links, err := eval.ReviewQuality(ctx, db, tenant, "a", eval.ReviewQualityFilter{Days: 7, RunID: candidate.ID, ItemIDs: []string{"draft-itema"}})
	if err != nil || len(health) != 1 || health[0].Comparable != 1 || health[0].Agreed != 1 || len(links) != 1 || links[0].QueueItemID != item.Id {
		t.Fatalf("run agreement %+v, %+v, %v", health, links, err)
	}
	if hidden, links, err := eval.ReviewQuality(ctx, db, tenant, "b", eval.ReviewQualityFilter{Days: 7, RunID: candidate.ID, ItemIDs: []string{"draft-itema"}}); err != nil || len(hidden) != 0 || len(links) != 0 {
		t.Fatalf("leaked review %+v, %+v, %v", hidden, links, err)
	}

	t.Run("links follow the selected scorer across queues for the same answer", func(t *testing.T) {
		second := cmd.NewCreateScoreConfigCommand(tenant, "Tone", "BOOLEAN", "", "a", "", nil, nil, nil, "", "", "", "", false, "tone", "manual", "boolean", nil, nil, nil, false, nil, nil)
		dispatch(second)
		tone := ann.NewCreateQueueCommand(tenant, "Tone", "", "active", "manual", []string{second.ID}, []string{"a"}, "", "a", "")
		dispatch(tone)
		batch := ann.NewAddItemsToQueueBatchCommand(tenant, tone.ID, []ann.BatchItem{{EvalRunItemID: "draft-itema"}}, "a", "")
		dispatch(batch)
		// Changing the queue's current rubric cannot rewrite which score
		// was actually reviewed on a completed item.
		if _, err := db.Exec(`UPDATE annotation_queues SET score_config_ids='{}' WHERE id=$1`, checks.ID); err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct{ actor, scorer, want string }{
			{"a", cfg.ID, item.Id},
			{"a", second.ID, batch.Items[0].ID},
			{"a", "unrelated", ""},
			{"b", second.ID, ""},
		} {
			measures, links, err := eval.ReviewQuality(ctx, db, tenant, tc.actor, eval.ReviewQualityFilter{
				RunID: candidate.ID, ItemIDs: []string{"draft-itema"}, Days: 7, LinkScorerID: tc.scorer,
			})
			if err != nil {
				t.Fatal(err)
			}
			if tc.actor == "a" && len(measures) != 2 {
				t.Fatalf("link filter changed aggregates: %+v", measures)
			}
			if tc.want == "" && len(links) != 0 || tc.want != "" && (len(links) != 1 || links[0].QueueItemID != tc.want) {
				t.Errorf("actor %s scorer %s: got %+v, want item %q", tc.actor, tc.scorer, links, tc.want)
			}
		}
	})

	t.Run("scored choices use the rubric saved with each answer", func(t *testing.T) {
		// The current definition no longer agrees with the older score mapping.
		choice := cmd.NewCreateScoreConfigCommand(tenant, "Clarity", "LLM_JUDGE", "", "a", "", nil, nil, nil, "Judge clarity", "sample", "", "", false, "clarity", "llm_judge", "choice", nil, nil,
			[]cmd.ScoreConfigChoiceScorePayload{{Choice: "Clear", Score: 0.3}, {Choice: "Unclear", Score: 1}, {Choice: "New label", Score: 0}}, false, nil, nil)
		dispatch(choice)
		check := cmd.NewCreateEvalRunCommand(tenant, ds.ID, "Clarity test", "", "model", "sample", "a", "", nil, []string{choice.ID}, "")
		dispatch(check)
		if _, err := db.Exec(`UPDATE eval_runs SET status='completed',total_items=1,completed_items=1,
            scorer_snapshot=jsonb_build_array(jsonb_build_object('id',$2::text,'name','Clarity','choice_scores',
              '[{"choice":"Clear","score":1},{"choice":"Unclear","score":0}]'::jsonb)) WHERE id=$1`, check.ID, choice.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO eval_run_items (id,eval_run_id,dataset_item_id,tenant_id,status,scores)
           SELECT 'graded-choice',$1,dataset_item_id,tenant_id,'completed','{"Clarity":1}'::jsonb FROM eval_run_items WHERE id='itema'`, check.ID); err != nil {
			t.Fatal(err)
		}
		queue := ann.NewCreateQueueCommand(tenant, "Check clarity", "", "active", "manual", []string{choice.ID}, []string{"a"}, "", "a", "")
		dispatch(queue)
		minimum := 0.7
		flag := &ann.LiveReviewEvidence{ScorerID: choice.ID, RuleID: "clarity-check", Value: 0.2, Threshold: &minimum,
			ChoiceScores: []eval.ScoreConfigChoice{{Choice: "Clear", Score: 1}, {Choice: "Unclear", Score: 0}}}
		batch := ann.NewAddItemsToQueueBatchCommand(tenant, queue.ID, []ann.BatchItem{
			{EvalRunItemID: "graded-choice"},
			{TraceID: "agrees-on-threshold", LiveEvidence: flag},
			{TraceID: "disagrees", LiveEvidence: flag},
			{TraceID: "unknown-at-the-time", LiveEvidence: flag},
		}, "a", "")
		dispatch(batch)
		for i, value := range []string{"Clear", "Unclear", "Clear", "New label"} {
			id := batch.Items[i].ID
			if err := database.ApplyAnnotationReview(ctx, db, &database.AnnotationReview{
				TenantID: tenant, ItemID: id, UserID: "a", CompletedBy: "a", CompletedAt: now, Status: "completed",
				Scores: []database.ReviewGrade{{ID: "grade-" + id, ScoreConfigID: choice.ID, Value: value, CreatedAt: now}},
			}, false); err != nil {
				t.Fatal(err)
			}
		}
		health, _, err := eval.ReviewQuality(ctx, db, tenant, "a", eval.ReviewQualityFilter{Days: 7})
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range health {
			if row.ScorerID == choice.ID {
				if row.Reviewed != 4 || row.Comparable != 3 || row.Agreed != 2 {
					t.Fatalf("choice agreement %+v", row)
				}
				return
			}
		}
		t.Fatal("choice measure missing")
	})
}
