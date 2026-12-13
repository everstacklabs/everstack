package migratedpg

import "testing"

func TestMigratedSchemaHasEvalTables(t *testing.T) {
	db := New(t, "migratedpg_smoke")
	for _, table := range []string{"datasets", "dataset_items", "score_configs", "eval_runs", "eval_run_items", "annotation_queues", "annotation_queue_items", "annotation_item_scores"} {
		var n int
		if err := db.Get(&n, `SELECT COUNT(*) FROM information_schema.tables WHERE table_name = $1`, table); err != nil || n == 0 {
			t.Fatalf("table %s missing after migrations (n=%d err=%v)", table, n, err)
		}
	}
}
