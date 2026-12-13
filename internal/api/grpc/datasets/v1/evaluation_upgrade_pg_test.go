package v1

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"connectrpc.com/connect"

	"github.com/everstacklabs/everstack/internal/commands"
	cmd "github.com/everstacklabs/everstack/internal/commands/handlers/datasets"
	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/database/migrations"
	"github.com/everstacklabs/everstack/internal/database/migrations/migratedpg"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	annotations "github.com/everstacklabs/everstack/internal/query/handlers/annotations"
	eval "github.com/everstacklabs/everstack/internal/services/eval_runner"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/datasets/v1"
)

// Start from the real pre-upgrade tables. Rolling back just these migrations
// avoids exercising unrelated future down scripts on an older test fixture.
func TestPGEvaluationUpgrade(t *testing.T) {
	db := migratedpg.New(t, "eval_upgrade")
	ctx := contextkeys.WithTenantID(context.Background(), "org")
	for _, v := range []int64{20261213124500, 20261213120200, 20261213115000, 20261213113000, 20261213105500, 20261213103400, 20261213093000} {
		var name string
		if err := db.Get(&name, `SELECT name FROM everstack.schema_migrations WHERE version=$1 AND dialect='postgres'`, v); err != nil {
			t.Fatalf("migration %d: %v", v, err)
		}
		file := fmt.Sprintf("internal/database/migrations/sql/postgres/%s_%d/down.sql", name, v)
		script, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(script)); err != nil {
			t.Fatalf("reverting %s: %v", name, err)
		}
		db.MustExec(`DELETE FROM everstack.schema_migrations WHERE version=$1 AND dialect='postgres'`, v)
	}
	db.MustExec(`
	INSERT INTO datasets (id,tenant_id,name) VALUES ('d','org','Places');
	INSERT INTO dataset_items (id,dataset_id,tenant_id,input,expected_output)
	  VALUES ('i','d','org','{"content":"Capital of France?"}','{"content":"Paris"}');
	INSERT INTO score_configs (id,tenant_id,name,data_type) VALUES ('accuracy','org','Correct','BOOLEAN');
	INSERT INTO eval_schedules (id,tenant_id,name,dataset_id,eval_target_type,eval_target_id,cron_expression,timezone,next_run_at)
	  VALUES ('s','org','Nightly','d','model','example','0 0 * * *','Europe/Paris','2027-01-01T00:00Z');
	INSERT INTO eval_runs (id,tenant_id,dataset_id,name,schedule_id,is_baseline,status,created_at)
	  VALUES ('first','org','d','Early','s',true,'completed','2026-01-01T00:00Z'),
	         ('second','org','d','Recent','s',false,'completed','2026-01-02T00:00Z'),
	         ('third','org','d','Unfiled',NULL,false,'completed','2026-01-03T00:00Z');
	INSERT INTO eval_run_items (id,eval_run_id,dataset_item_id,tenant_id,status,output)
	  VALUES ('answer','first','i','org','completed','{"content":"Paris"}');
	INSERT INTO sampling_eval_rules (id,tenant_id,name,enabled,last_processed_trace_at)
	  VALUES ('live','org','Live',false,'2026-01-02T00:00Z');
	INSERT INTO annotation_queues (id,tenant_id,name,score_config_ids) VALUES ('queue','org','Check','{accuracy}');
	INSERT INTO annotation_queue_items (id,tenant_id,queue_id,trace_id,completed_by,status)
	  VALUES ('item','org','queue','trace','user','completed');
	INSERT INTO annotation_item_scores (id,tenant_id,queue_item_id,score_config_id,score_id)
	  VALUES ('legacy','org','item','accuracy','external-id');
	`)
	if err := migrations.Ensure(ctx, db, "postgres"); err != nil {
		t.Fatal(err)
	}
	s := &EvalServer{db: db, ctx: ctx}
	res, err := s.GetEvaluation(ctx, connect.NewRequest(&pb.GetEvaluationRequest{Id: "s"}))
	if err != nil {
		t.Fatal(err)
	}
	d := res.Msg.Evaluation
	if d.Revision != 1 || d.RunCount != 2 || d.BaselineRunId != "first" || d.LatestRun.GetId() != "second" ||
		d.LatestRun.RunNumber != 2 || d.LatestRun.Trigger != "schedule" || d.Timezone != "Europe/Paris" || !d.Enabled ||
		d.NextRunAt == nil || d.NextRunAt.AsTime().Year() != 2027 || len(d.Gates) != 0 {
		t.Fatalf("changed schedule or history: %v", d)
	}
	var ok bool
	if err := db.Get(&ok, `SELECT run_trigger='manual' AND run_number=0 FROM eval_runs WHERE id='third'`); err != nil || !ok {
		t.Fatalf("manual run reclassified: %v", err)
	}
	// Old imports could store string counts and placeholders in JSONB. One
	// incomplete summary must not hide other measures or appear as a zero.
	db.MustExec(`UPDATE eval_runs SET scorer_config_ids='{accuracy}',score_summary='{"scores":[{"name":"Correct","count":"unknown","avgScore":"n/a"}]}' WHERE id='third'`)
	if measures, err := eval.DatasetQuality(ctx, db, "org", ""); err != nil || len(measures) != 1 ||
		measures[0].RunID != "third" || measures[0].Mean != nil || measures[0].Scored != 0 {
		t.Fatalf("incomplete historical summary blocked quality: %+v (%v)", measures, err)
	}
	live, err := eval.GetSamplingEvalRule(ctx, db, "live", "org")
	if err != nil || live == nil || live.Enabled || live.Revision != 1 || live.EvaluationID.Valid || !live.LastProcessedTraceAt.Valid {
		t.Fatalf("sampling rule changed: %+v (%v)", live, err)
	}
	result, err := annotations.NewListQueueItemsHandler(db).Handle(ctx, annotations.NewListQueueItemsQuery("org", "queue", nil, nil, 10, 0))
	if err != nil {
		t.Fatal(err)
	}
	items := result.([]annotations.QueueItemReadModel)
	if len(items) != 1 || items[0].Status != "completed" || items[0].TraceID != "trace" || items[0].ReviewRevision != 0 ||
		!bytes.Contains(items[0].Scores, []byte("external-id")) {
		t.Fatalf("review history lost: %+v", items)
	}
	events := database.NewInMemoryEventBus()
	if err := database.NewProjectionManager(db, events).Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	bus := commands.NewCommandBus(nil, events)
	bus.RegisterHandler(cmd.NewDatasetsCommandHandler(db))
	if err := bus.Dispatch(ctx, cmd.NewDeleteDatasetItemCommand("i", "org", "user", "")); err != nil {
		t.Fatal(err)
	}
	var sample []byte
	if err := db.Get(&sample, `SELECT sample FROM eval_run_items WHERE id='answer' AND NOT EXISTS(SELECT 1 FROM dataset_items WHERE id='i')`); err != nil {
		t.Fatal(err)
	}
	var frozen struct {
		Expected map[string]string `json:"expected_output"`
	}
	if err := json.Unmarshal(sample, &frozen); err != nil || frozen.Expected["content"] != "Paris" {
		t.Fatalf("deletion lost answer key: %s (%v)", sample, err)
	}
}
