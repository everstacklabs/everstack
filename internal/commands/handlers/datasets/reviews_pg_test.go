package datasets_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	annotationscmd "github.com/everstacklabs/everstack/internal/commands/handlers/annotations"
	"github.com/everstacklabs/everstack/internal/database"
	annotationsquery "github.com/everstacklabs/everstack/internal/query/handlers/annotations"
	eval "github.com/everstacklabs/everstack/internal/services/eval_runner"
)

func TestPGReviewAssignmentAndCorrections(t *testing.T) {
	s := newEvalStack(t, "review_corrections")
	ctx := context.Background()
	const tenant = "tenant-a"
	if _, err := s.db.Exec(`INSERT INTO score_configs(id,tenant_id,name,data_type,min_value,max_value,categories) VALUES
 ('accurate','tenant-a','Accurate','BOOLEAN',null,null,null),
 ('quality','tenant-a','Quality','NUMERIC',0,5,null),
 ('reason','tenant-a','Issue','CATEGORICAL',null,null,'{"0":"None","1":"Missing fact"}')`); err != nil {
		t.Fatal(err)
	}
	q := annotationscmd.NewCreateQueueCommand(tenant, "Quality review", "", "active", "manual", []string{"accurate", "quality", "reason"}, []string{"a", "b"}, "", "a", "")
	s.dispatch(t, q)
	batch := annotationscmd.NewAddItemsToQueueBatchCommand(tenant, q.ID, []annotationscmd.BatchItem{{TraceID: "normal"}, {TraceID: "important", Priority: 5}, {TraceID: "lowest", Priority: -2}}, "a", "")
	s.dispatch(t, batch)
	list := annotationsquery.NewListQueuesHandler(s.db)
	restricted := annotationsquery.NewListQueuesQuery(tenant, nil, 1, 0)
	restricted.AnnotatorID = "other"
	if got, err := list.Handle(ctx, restricted); err != nil || len(got.([]annotationsquery.QueueReadModel)) != 0 {
		t.Fatalf("listed restricted queue: %v, %v", got, err)
	}
	next := annotationsquery.NewGetNextItemHandler(s.db)
	claim := func(actor string) (*annotationsquery.QueueItemReadModel, error) {
		got, err := next.Handle(ctx, annotationsquery.NewGetNextItemQuery(tenant, q.ID, actor))
		if got == nil || err != nil {
			return nil, err
		}
		return got.(*annotationsquery.QueueItemReadModel), nil
	}
	if got, err := claim("other"); err != nil || got != nil {
		t.Fatalf("non-member claimed a review item: %+v %v", got, err)
	}
	// Concurrent requests from the same reviewer must resume the same example.
	claims := make(chan string, 2)
	for i := 0; i < 2; i++ {
		go func() {
			item, err := claim("a")
			if err != nil || item == nil {
				t.Errorf("claim: %v", err)
				claims <- ""
				return
			}
			claims <- item.ID
		}()
	}
	first, again := <-claims, <-claims
	if first == "" || first != again || first != batch.Items[1].ID {
		t.Fatalf("unstable claims: %q, %q", first, again)
	}
	second, err := claim("b")
	if err != nil || second == nil || second.TraceID != "normal" {
		t.Fatalf("second reviewer: %+v, %v", second, err)
	}
	submit := func(actor string, rev int32, score, issue any) error {
		cmd := annotationscmd.NewSubmitAnnotationCommand(tenant, first, actor, []annotationscmd.ScoreEntry{
			{ScoreConfigID: "accurate", Value: false, Reason: "  Incorrect date. "},
			{ScoreConfigID: "quality", Value: score},
			{ScoreConfigID: "reason", Value: issue},
		}, actor, "")
		cmd.ExpectedRevision = &rev
		return s.bus.Dispatch(ctx, cmd)
	}
	if err := submit("b", 0, 1.0, "None"); !errors.Is(err, database.ErrReviewAccess) {
		t.Fatalf("another reviewer graded the item: %v", err)
	}
	for _, tc := range []struct{ score, issue any }{{7.0, "None"}, {"1", "None"}, {4.0, "Other"}} {
		if err := submit("a", 0, tc.score, tc.issue); !errors.Is(err, database.ErrInvalidReview) {
			t.Fatalf("invalid grade accepted: %v", err)
		}
	}
	if err := submit("a", 0, 0.0, "None"); err != nil {
		t.Fatal(err)
	}
	if err := submit("a", 1, 2.0, "Missing fact"); err != nil {
		t.Fatal(err)
	}
	if err := submit("a", 1, 4.0, "None"); !errors.Is(err, database.ErrReviewConflict) {
		t.Fatalf("stale grade: %v", err)
	}
	health, _, err := eval.ReviewQuality(ctx, s.db, tenant, "a", eval.ReviewQualityFilter{Days: 7})
	if err != nil || len(health) != 3 || health[0].Reviewed != 1 || health[0].Waiting != 2 || health[0].NextItemID == "" || health[0].Comparable != 0 {
		t.Fatalf("review health %+v %v", health, err)
	}
	if rows, _, err := eval.ReviewQuality(ctx, s.db, tenant, "other", eval.ReviewQualityFilter{Days: 7}); err != nil || len(rows) > 0 {
		t.Fatalf("unassigned review health %v %v", rows, err)
	}
	// Re-deliver an older event after both synchronous writes.
	if err := database.ApplyAnnotationReview(ctx, s.db, &database.AnnotationReview{TenantID: tenant, ItemID: first, UserID: "a", CompletedBy: "a", Status: "completed", Revision: 1, CompletedAt: time.Now()}, true); err != nil {
		t.Fatal(err)
	}
	query := annotationsquery.NewListQueueItemsQuery(tenant, q.ID, nil, nil, 1, 0)
	rows, err := annotationsquery.NewListQueueItemsHandler(s.db).Handle(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	item := rows.([]annotationsquery.QueueItemReadModel)[0]
	if item.ID != first || item.Total != 3 || item.ReviewRevision != 2 || item.CompletedBy.String != "a" {
		t.Fatalf("wrong history: %+v", item)
	}
	var scores []database.ReviewGrade
	if err := json.Unmarshal(item.Scores, &scores); err != nil {
		t.Fatal(err)
	}
	if len(scores) != 3 || scores[0].Value != false || scores[0].Reason != "Incorrect date." || scores[1].Value != "Missing fact" || scores[2].Value != 2.0 {
		t.Fatalf("lost typed correction: %+v", scores)
	}
	for _, actor := range []string{"a", "b", "", "outsider"} {
		rows, err := eval.ReviewScores(ctx, s.db, tenant, actor, "quality", 5, 0)
		if err != nil {
			t.Fatal(err)
		}
		if actor == "" || actor == "outsider" {
			if len(rows) != 0 {
				t.Fatalf("restricted score disclosed to %q", actor)
			}
		} else if len(rows) != 1 || rows[0].Value != 2.0 || rows[0].ParentID != q.ID || rows[0].ItemID != first {
			t.Fatalf("wrong corrected score %+v", rows)
		}
	}
	s.dispatch(t, annotationscmd.NewSkipItemCommand(tenant, second.ID, "b", "b", ""))
	restricted.AnnotatorID = "b"
	got, err := list.Handle(ctx, restricted)
	if err != nil {
		t.Fatal(err)
	}
	queue := got.([]annotationsquery.QueueReadModel)[0]
	if queue.ItemsSkipped != 1 || queue.ItemsCompleted != 1 || queue.ItemsPending != 1 || queue.ItemsInProgress != 0 {
		t.Fatalf("queue summary: %+v", queue)
	}
	paused := "paused"
	update := annotationscmd.NewUpdateQueueCommand(q.ID, tenant, "a", "")
	update.Status = &paused
	s.dispatch(t, update)
	if item, err := claim("a"); item != nil || err != nil {
		t.Fatalf("paused queue: %+v %v", item, err)
	}
	if err := submit("a", 2, 3.0, "None"); !errors.Is(err, database.ErrReviewAccess) {
		t.Fatalf("changed paused queue: %v", err)
	}
}

func TestPGReviewBatchAtomicityAndRouting(t *testing.T) {
	s := newEvalStack(t, "review_batch")
	const tenant = "tenant-a"
	ctx := context.Background()
	q := annotationscmd.NewCreateQueueCommand(tenant, "Round robin", "", "active", "round_robin", nil, []string{"reviewer-a", "reviewer-b"}, "", "reviewer-a", "")
	s.dispatch(t, q)
	batch := func(items ...annotationscmd.BatchItem) error {
		return s.bus.Dispatch(ctx, annotationscmd.NewAddItemsToQueueBatchCommand(tenant, q.ID, items, "reviewer-a", ""))
	}
	if err := batch(annotationscmd.BatchItem{TraceID: "good"}, annotationscmd.BatchItem{EvalRunItemID: "missing"}); !errors.Is(err, database.ErrInvalidReview) {
		t.Fatalf("missing run result: %v", err)
	}
	var count int
	if err := s.db.Get(&count, `SELECT count(*) FROM annotation_queue_items WHERE tenant_id=$1`, tenant); err != nil || count != 0 {
		t.Fatalf("partially written batch: %d %v", count, err)
	}
	if err := batch(annotationscmd.BatchItem{TraceID: "one"}, annotationscmd.BatchItem{TraceID: "two"}, annotationscmd.BatchItem{TraceID: "three"}); err != nil {
		t.Fatal(err)
	}
	if err := s.db.Get(&count, `SELECT count(*) FROM annotation_queue_items WHERE tenant_id=$1 AND assigned_to='reviewer-a'`, tenant); err != nil || count != 2 {
		t.Fatalf("round robin: %d %v", count, err)
	}
}
