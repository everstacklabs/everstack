package datasets_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/commands"
	annotationscmd "github.com/everstacklabs/everstack/internal/commands/handlers/annotations"
	datasetscmd "github.com/everstacklabs/everstack/internal/commands/handlers/datasets"
	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/database/migrations/migratedpg"
	annotationsquery "github.com/everstacklabs/everstack/internal/query/handlers/annotations"
	datasetsquery "github.com/everstacklabs/everstack/internal/query/handlers/datasets"
	"github.com/jmoiron/sqlx"
)

type evalStack struct {
	db  *sqlx.DB
	bus *commands.DefaultCommandBus
}

// newEvalStack wires the real command handlers, event bus and projections to
// a scratch database migrated with the shipped migrations.
func newEvalStack(t *testing.T, label string) *evalStack {
	t.Helper()
	db := migratedpg.New(t, label)
	events := database.NewInMemoryEventBus()
	if err := database.NewProjectionManager(db, events).Initialize(context.Background()); err != nil {
		t.Fatalf("projections: %v", err)
	}
	cb := commands.NewCommandBus(nil, events)
	cb.RegisterHandler(datasetscmd.NewDatasetsCommandHandler(db))
	cb.RegisterHandler(datasetscmd.NewEvalCommandHandler(db))
	cb.RegisterHandler(annotationscmd.NewAnnotationsCommandHandler(db))
	return &evalStack{db: db, bus: cb}
}

func (s *evalStack) dispatch(t *testing.T, cmd commands.Command) {
	t.Helper()
	if err := s.bus.Dispatch(context.Background(), cmd); err != nil {
		t.Fatalf("%s: %v", cmd.CommandType(), err)
	}
}

// eventually polls until cond holds; projections apply asynchronously.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// The core loop against the real schema: create returns the stored id, items
// and runs can be added with it, run list/detail/items read without sqlx
// scan errors even with every later column populated, and counts are right.
func TestPGEvalCoreLoop(t *testing.T) {
	s := newEvalStack(t, "eval_core_loop")
	ctx := context.Background()
	const tenant = "tenant-a"

	ds := datasetscmd.NewCreateDatasetCommand(tenant, "golden", "", "user-a", "", nil)
	s.dispatch(t, ds)
	getDataset := datasetsquery.NewGetDatasetByIDQueryHandler(s.db)
	eventually(t, "dataset row under the returned id", func() bool {
		res, err := getDataset.Handle(ctx, datasetsquery.NewGetDatasetByIDQuery(ds.ID, tenant))
		return err == nil && res != nil
	})

	var items []datasetscmd.CreateDatasetItemCommand
	for i := 0; i < 3; i++ {
		items = append(items, *datasetscmd.NewCreateDatasetItemCommand(tenant, ds.ID, "user-a", "",
			map[string]interface{}{"q": i}, map[string]interface{}{"a": i}, nil, "", ""))
	}
	s.dispatch(t, datasetscmd.NewCreateDatasetItemBatchCommand(tenant, ds.ID, "user-a", "", items))
	eventually(t, "three dataset items", func() bool {
		var n int
		_ = s.db.Get(&n, `SELECT COUNT(*) FROM dataset_items WHERE dataset_id = $1 AND tenant_id = $2`, ds.ID, tenant)
		return n == 3
	})
	for _, it := range items {
		var n int
		if err := s.db.Get(&n, `SELECT COUNT(*) FROM dataset_items WHERE id = $1`, it.ID); err != nil || n != 1 {
			t.Fatalf("item stored under a different id than the command returned (%s): n=%d err=%v", it.ID, n, err)
		}
	}

	res, err := getDataset.Handle(ctx, datasetsquery.NewGetDatasetByIDQuery(ds.ID, tenant))
	if err != nil || res.(*datasetsquery.DatasetReadModel).ItemCount != 3 {
		t.Fatalf("GetDataset item_count = %+v err=%v, want 3", res, err)
	}
	list, err := datasetsquery.NewListDatasetsQueryHandler(s.db).Handle(ctx, datasetsquery.NewListDatasetsQuery(tenant, 0, 0))
	if err != nil || len(list.([]datasetsquery.DatasetReadModel)) != 1 || list.([]datasetsquery.DatasetReadModel)[0].ItemCount != 3 {
		t.Fatalf("ListDatasets = %+v err=%v, want one dataset with item_count 3", list, err)
	}

	sc := datasetscmd.NewCreateScoreConfigCommand(tenant, "accuracy", "NUMERIC", "", "user-a", "",
		nil, nil, nil, "", "", "", "", false, "", "", "", nil, nil, nil, false, nil, nil)
	s.dispatch(t, sc)
	getScoreConfig := datasetsquery.NewGetScoreConfigQueryHandler(s.db)
	eventually(t, "score config row under the returned id", func() bool {
		res, err := getScoreConfig.Handle(ctx, datasetsquery.NewGetScoreConfigQuery(sc.ID, tenant))
		return err == nil && res != nil
	})

	run := datasetscmd.NewCreateEvalRunCommand(tenant, ds.ID, "run", "", "model", "gpt", "user-a", "", nil, []string{sc.ID}, "")
	s.dispatch(t, run)
	eventually(t, "eval run row under the returned id", func() bool {
		var n int
		_ = s.db.Get(&n, `SELECT COUNT(*) FROM eval_runs WHERE id = $1 AND tenant_id = $2`, run.ID, tenant)
		return n == 1
	})

	// Populate every column added after the read models were written: the
	// SELECT * versions failed on exactly these with "missing destination name".
	if _, err := s.db.Exec(`UPDATE eval_runs SET lease_owner = 'w1', lease_expires_at = NOW(), lease_epoch = 3, schedule_id = 'sched-1' WHERE id = $1`, run.ID); err != nil {
		t.Fatal(err)
	}
	for i, it := range items {
		if _, err := s.db.Exec(`INSERT INTO eval_run_items (id, eval_run_id, dataset_item_id, tenant_id, status, hypothesis_text, hypothesis_diff, input_canonical, input_hash)
			VALUES ($1, $2, $3, $4, 'completed', 'h', '{"model":"x"}', '{"q":1}', 'abc')`,
			run.ID+"-item-"+string(rune('a'+i)), run.ID, it.ID, tenant); err != nil {
			t.Fatal(err)
		}
	}

	got, err := datasetsquery.NewGetEvalRunQueryHandler(s.db).Handle(ctx, datasetsquery.NewGetEvalRunQuery(run.ID, tenant))
	if err != nil || got == nil {
		t.Fatalf("GetEvalRun: %v (res=%v)", err, got)
	}
	runs, err := datasetsquery.NewListEvalRunsQueryHandler(s.db).Handle(ctx, datasetsquery.NewListEvalRunsQuery(tenant, nil, nil, 0, 0))
	if err != nil || len(runs.([]datasetsquery.EvalRunReadModel)) != 1 {
		t.Fatalf("ListEvalRuns: %v (res=%v)", err, runs)
	}
	runItems, err := datasetsquery.NewListEvalRunItemsQueryHandler(s.db).Handle(ctx, datasetsquery.NewListEvalRunItemsQuery(tenant, run.ID, nil, 0, 0))
	if err != nil || len(runItems.([]datasetsquery.EvalRunItemReadModel)) != 3 {
		t.Fatalf("ListEvalRunItems: %v (res=%v)", err, runItems)
	}
	if _, err := datasetsquery.NewListScoreConfigsQueryHandler(s.db).Handle(ctx, datasetsquery.NewListScoreConfigsQuery(tenant, 0, 0)); err != nil {
		t.Fatalf("ListScoreConfigs: %v", err)
	}
	if _, err := datasetsquery.NewListDatasetItemsQueryHandler(s.db).Handle(ctx, datasetsquery.NewListDatasetItemsQuery(tenant, ds.ID, nil, 0, 0)); err != nil {
		t.Fatalf("ListDatasetItems: %v", err)
	}

	// Another tenant cannot touch any of it, and is told NotFound.
	const other = "tenant-b"
	for _, cmd := range []commands.Command{
		datasetscmd.NewUpdateDatasetCommand(ds.ID, other, "user-b", ""),
		datasetscmd.NewDeleteDatasetCommand(ds.ID, other, "user-b", ""),
		datasetscmd.NewCreateDatasetItemCommand(other, ds.ID, "user-b", "", map[string]interface{}{"q": 9}, nil, nil, "", ""),
		datasetscmd.NewUpdateDatasetItemCommand(items[0].ID, other, "user-b", ""),
		datasetscmd.NewDeleteDatasetItemCommand(items[0].ID, other, "user-b", ""),
		datasetscmd.NewUpdateScoreConfigCommand(sc.ID, other, "user-b", ""),
		datasetscmd.NewDeleteScoreConfigCommand(sc.ID, other, "user-b", ""),
		datasetscmd.NewCreateEvalRunCommand(other, ds.ID, "run", "", "model", "gpt", "user-b", "", nil, nil, ""),
		datasetscmd.NewCancelEvalRunCommand(run.ID, other, "user-b", ""),
		datasetscmd.NewDeleteEvalRunCommand(run.ID, other, "user-b", ""),
	} {
		if err := s.bus.Dispatch(ctx, cmd); !errors.Is(err, datasetscmd.ErrNotFound) {
			t.Errorf("%s by another tenant: err = %v, want ErrNotFound", cmd.CommandType(), err)
		}
	}
}

// Annotation queue: create returns the stored id, submitted scores land in
// annotation_item_scores, and the queue list counters agree with the stats.
func TestPGAnnotationQueueLoop(t *testing.T) {
	s := newEvalStack(t, "annotation_loop")
	ctx := context.Background()
	const tenant = "tenant-a"

	if _, err := s.db.Exec(`INSERT INTO score_configs (id, tenant_id, name, data_type) VALUES ('sc-a', $1, 'quality', 'NUMERIC')`, tenant); err != nil {
		t.Fatal(err)
	}
	q := annotationscmd.NewCreateQueueCommand(tenant, "review", "", "active", "manual", []string{"sc-a"}, nil, "", "user-a", "")
	s.dispatch(t, q)
	getQueue := annotationsquery.NewGetQueueByIDHandler(s.db)
	eventually(t, "queue row under the returned id", func() bool {
		res, err := getQueue.Handle(ctx, annotationsquery.NewGetQueueByIDQuery(q.ID, tenant))
		return err == nil && res != nil
	})

	add1 := annotationscmd.NewAddItemToQueueCommand(tenant, q.ID, "trace-1", "", 0, "user-a", "")
	add2 := annotationscmd.NewAddItemToQueueCommand(tenant, q.ID, "trace-2", "", 0, "user-a", "")
	s.dispatch(t, add1)
	s.dispatch(t, add2)
	eventually(t, "two queue items under the returned ids", func() bool {
		var n int
		_ = s.db.Get(&n, `SELECT COUNT(*) FROM annotation_queue_items WHERE id IN ($1, $2)`, add1.ID, add2.ID)
		return n == 2
	})

	s.dispatch(t, annotationscmd.NewSubmitAnnotationCommand(tenant, add1.ID, "user-a",
		[]annotationscmd.ScoreEntry{{ScoreConfigID: "sc-a", ScoreID: "0.8"}}, "user-a", ""))

	var stored []string
	if err := s.db.Select(&stored, `SELECT score_config_id || '=' || score_id FROM annotation_item_scores WHERE queue_item_id = $1 AND tenant_id = $2`, add1.ID, tenant); err != nil {
		t.Fatal(err)
	}
	if len(stored) != 1 || stored[0] != "sc-a=0.8" {
		t.Fatalf("annotation_item_scores = %v, want [sc-a=0.8]", stored)
	}

	res, err := annotationsquery.NewListQueuesHandler(s.db).Handle(ctx, annotationsquery.NewListQueuesQuery(tenant, nil, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	queues := res.([]annotationsquery.QueueReadModel)
	stats, err := annotationsquery.NewGetQueueStatsHandler(s.db).Handle(ctx, annotationsquery.NewGetQueueStatsQuery(tenant, q.ID))
	if err != nil {
		t.Fatal(err)
	}
	st := stats.(*annotationsquery.QueueStatsReadModel)
	if len(queues) != 1 || queues[0].ItemsCompleted != 1 || queues[0].ItemsPending != 1 ||
		st.CompletedItems != queues[0].ItemsCompleted || st.PendingItems != queues[0].ItemsPending {
		t.Fatalf("queue list pending/done = %d/%d, stats = %d/%d, want 1/1 on both",
			queues[0].ItemsPending, queues[0].ItemsCompleted, st.PendingItems, st.CompletedItems)
	}

	// Another tenant cannot update, delete or add to the queue.
	for _, cmd := range []commands.Command{
		annotationscmd.NewUpdateQueueCommand(q.ID, "tenant-b", "user-b", ""),
		annotationscmd.NewDeleteQueueCommand(q.ID, "tenant-b", "user-b", ""),
		annotationscmd.NewAddItemToQueueCommand("tenant-b", q.ID, "trace-x", "", 0, "user-b", ""),
	} {
		if err := s.bus.Dispatch(ctx, cmd); !errors.Is(err, annotationscmd.ErrNotFound) {
			t.Errorf("%s by another tenant: err = %v, want ErrNotFound", cmd.CommandType(), err)
		}
	}
}

// SDKs, the CLI and the GitHub action create a parent and immediately use the
// returned id. The ownership checks read the parent row, so the parent's
// create projection must have applied by the time Dispatch returns.
func TestPGCreateThenUseImmediately(t *testing.T) {
	s := newEvalStack(t, "create_then_use")
	const tenant = "tenant-a"
	for i := 0; i < 100; i++ {
		ds := datasetscmd.NewCreateDatasetCommand(tenant, "ds-"+time.Now().Format("150405.000000000"), "", "user-a", "", nil)
		s.dispatch(t, ds)
		s.dispatch(t, datasetscmd.NewCreateDatasetItemCommand(tenant, ds.ID, "user-a", "", map[string]interface{}{"q": i}, nil, nil, "", ""))
		s.dispatch(t, datasetscmd.NewCreateEvalRunCommand(tenant, ds.ID, "run", "", "model", "gpt", "user-a", "", nil, nil, ""))
		sc := datasetscmd.NewCreateScoreConfigCommand(tenant, "sc-"+ds.ID, "NUMERIC", "", "user-a", "",
			nil, nil, nil, "", "", "", "", false, "", "", "", nil, nil, nil, false, nil, nil)
		s.dispatch(t, sc)
		s.dispatch(t, datasetscmd.NewDeleteScoreConfigCommand(sc.ID, tenant, "user-a", ""))
		q := annotationscmd.NewCreateQueueCommand(tenant, "q-"+ds.ID, "", "active", "manual", nil, nil, "", "user-a", "")
		s.dispatch(t, q)
		s.dispatch(t, annotationscmd.NewAddItemToQueueCommand(tenant, q.ID, "trace", "", 0, "user-a", ""))
	}
}
