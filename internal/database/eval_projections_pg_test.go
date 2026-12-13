package database

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/database/migrations/migratedpg"
)

func evalEvent(t *testing.T, typ string, payload map[string]interface{}) Event {
	t.Helper()
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return Event{ID: typ + "-evt", Type: typ, Payload: data, CreatedAt: time.Now().Unix()}
}

// Runs against the real migrated schema (EVS_TEST_PG_DSN). For every eval
// projection write that used to filter by id alone, an event carrying tenant
// B's id must leave tenant A's row untouched, while tenant A's own event
// still applies.
func TestPGEvalProjectionsAreTenantScoped(t *testing.T) {
	db := migratedpg.New(t, "eval_projections")
	ctx := context.Background()
	pm := NewProjectionManager(db, nil)
	now := time.Now().UTC().Format(time.RFC3339)
	const a, b = "tenant-a", "tenant-b"

	apply := func(h func(context.Context, Event) error, typ string, p map[string]interface{}) {
		t.Helper()
		if err := h(ctx, evalEvent(t, typ, p)); err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
	}
	scalar := func(q string, args ...interface{}) string {
		t.Helper()
		var v string
		if err := db.GetContext(ctx, &v, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return v
	}

	// Tenant A's rows.
	apply(pm.handleDatasetCreated, "dataset.created", map[string]interface{}{
		"id": "ds-a", "tenant_id": a, "name": "golden", "created_at": now, "updated_at": now})
	apply(pm.handleDatasetItemCreated, "dataset_item.created", map[string]interface{}{
		"id": "item-a", "dataset_id": "ds-a", "tenant_id": a, "input": map[string]interface{}{"q": 1},
		"status": "active", "created_at": now, "updated_at": now})
	apply(pm.handleScoreConfigCreated, "score_config.created", map[string]interface{}{
		"id": "sc-a", "tenant_id": a, "name": "accuracy", "data_type": "NUMERIC",
		"scorer_code": "return 1", "created_at": now, "updated_at": now})
	apply(pm.handleEvalRunCreated, "eval_run.created", map[string]interface{}{
		"id": "run-a", "tenant_id": a, "dataset_id": "ds-a", "name": "run", "status": "pending",
		"eval_target_type": "model", "eval_config": map[string]interface{}{}, "scorer_config_ids": []string{"sc-a"},
		"score_summary": map[string]interface{}{}, "created_at": now, "updated_at": now})
	apply(pm.handleAnnotationQueueCreated, "annotation_queue.created", map[string]interface{}{
		"id": "q-a", "tenant_id": a, "name": "review", "status": "active", "assignment_mode": "manual",
		"created_at": now, "updated_at": now})

	// Tenant B replays every write against tenant A's ids.
	apply(pm.handleDatasetCreated, "dataset.created", map[string]interface{}{
		"id": "ds-a", "tenant_id": b, "name": "hijacked", "created_at": now, "updated_at": now})
	apply(pm.handleDatasetUpdated, "dataset.updated", map[string]interface{}{
		"id": "ds-a", "tenant_id": b, "name": "hijacked", "updated_at": now})
	apply(pm.handleDatasetDeleted, "dataset.deleted", map[string]interface{}{
		"id": "ds-a", "tenant_id": b, "deleted_at": now})
	apply(pm.handleDatasetItemUpdated, "dataset_item.updated", map[string]interface{}{
		"id": "item-a", "tenant_id": b, "status": "archived", "updated_at": now})
	apply(pm.handleDatasetItemCreated, "dataset_item.created", map[string]interface{}{
		"id": "item-b", "dataset_id": "ds-a", "tenant_id": b, "input": map[string]interface{}{"q": 2},
		"status": "active", "created_at": now, "updated_at": now})
	apply(pm.handleScoreConfigCreated, "score_config.created", map[string]interface{}{
		"id": "sc-a", "tenant_id": b, "name": "x", "data_type": "NUMERIC", "scorer_code": "evil()",
		"created_at": now, "updated_at": now})
	apply(pm.handleScoreConfigUpdated, "score_config.updated", map[string]interface{}{
		"id": "sc-a", "tenant_id": b, "scorer_code": "evil()", "updated_at": now})
	apply(pm.handleEvalRunCancelled, "eval_run.cancelled", map[string]interface{}{
		"id": "run-a", "tenant_id": b, "status": "cancelled", "updated_at": now})
	apply(pm.handleEvalRunCreated, "eval_run.created", map[string]interface{}{
		"id": "run-b", "tenant_id": b, "dataset_id": "ds-a", "name": "run", "status": "pending",
		"eval_target_type": "model", "created_at": now, "updated_at": now})
	apply(pm.handleAnnotationQueueCreated, "annotation_queue.created", map[string]interface{}{
		"id": "q-a", "tenant_id": b, "name": "hijacked", "status": "paused", "assignment_mode": "manual", "created_at": now, "updated_at": now})
	apply(pm.handleAnnotationQueueUpdated, "annotation_queue.updated", map[string]interface{}{
		"id": "q-a", "tenant_id": b, "annotators": []string{"attacker"}, "updated_at": now})
	apply(pm.handleAnnotationItemAdded, "annotation_queue_item.added", map[string]interface{}{
		"id": "qi-b", "queue_id": "q-a", "tenant_id": b, "trace_id": "t", "status": "pending",
		"created_at": now, "updated_at": now})

	if got := scalar(`SELECT name || '|' || (archived_at IS NULL)::text || '|' || tenant_id FROM datasets WHERE id = 'ds-a'`); got != "golden|true|tenant-a" {
		t.Errorf("dataset after tenant B writes = %q", got)
	}
	if got := scalar(`SELECT status FROM dataset_items WHERE id = 'item-a'`); got != "active" {
		t.Errorf("dataset item status after tenant B update = %q", got)
	}
	if got := scalar(`SELECT COUNT(*)::text FROM dataset_items WHERE id = 'item-b'`); got != "0" {
		t.Errorf("tenant B inserted an item into tenant A's dataset")
	}
	if got := scalar(`SELECT scorer_code || '|' || name FROM score_configs WHERE id = 'sc-a'`); got != "return 1|accuracy" {
		t.Errorf("score config after tenant B writes = %q", got)
	}
	if got := scalar(`SELECT status FROM eval_runs WHERE id = 'run-a'`); got != "pending" {
		t.Errorf("eval run status after tenant B cancel = %q", got)
	}
	if got := scalar(`SELECT COUNT(*)::text FROM eval_runs WHERE id = 'run-b'`); got != "0" {
		t.Errorf("tenant B created a run on tenant A's dataset")
	}
	if got := scalar(`SELECT name || '|' || status || '|' || COALESCE(cardinality(annotators), 0)::text || '|' || items_pending::text FROM annotation_queues WHERE id = 'q-a'`); got != "review|active|0|0" {
		t.Errorf("queue after tenant B writes = %q", got)
	}
	if got := scalar(`SELECT COUNT(*)::text FROM annotation_queue_items WHERE id = 'qi-b'`); got != "0" {
		t.Errorf("tenant B inserted an item into tenant A's queue")
	}

	// Positive control: tenant A's own writes still apply.
	apply(pm.handleDatasetUpdated, "dataset.updated", map[string]interface{}{
		"id": "ds-a", "tenant_id": a, "name": "golden-v2", "updated_at": now})
	apply(pm.handleDatasetItemUpdated, "dataset_item.updated", map[string]interface{}{
		"id": "item-a", "tenant_id": a, "status": "archived", "updated_at": now})
	apply(pm.handleScoreConfigUpdated, "score_config.updated", map[string]interface{}{
		"id": "sc-a", "tenant_id": a, "scorer_code": "return 2", "updated_at": now})
	apply(pm.handleAnnotationQueueUpdated, "annotation_queue.updated", map[string]interface{}{
		"id": "q-a", "tenant_id": a, "name": "review-v2", "updated_at": now})
	apply(pm.handleAnnotationItemAdded, "annotation_queue_item.added", map[string]interface{}{
		"id": "qi-a", "queue_id": "q-a", "tenant_id": a, "trace_id": "t", "status": "pending",
		"created_at": now, "updated_at": now})
	apply(pm.handleEvalRunCancelled, "eval_run.cancelled", map[string]interface{}{
		"id": "run-a", "tenant_id": a, "status": "cancelled", "updated_at": now})
	apply(pm.handleDatasetDeleted, "dataset.deleted", map[string]interface{}{
		"id": "ds-a", "tenant_id": a, "deleted_at": now})

	if got := scalar(`SELECT name || '|' || (archived_at IS NULL)::text FROM datasets WHERE id = 'ds-a'`); got != "golden-v2|false" {
		t.Errorf("tenant A dataset writes did not apply: %q", got)
	}
	if got := scalar(`SELECT status FROM dataset_items WHERE id = 'item-a'`); got != "archived" {
		t.Errorf("tenant A item update did not apply: %q", got)
	}
	if got := scalar(`SELECT scorer_code FROM score_configs WHERE id = 'sc-a'`); got != "return 2" {
		t.Errorf("tenant A score config update did not apply: %q", got)
	}
	if got := scalar(`SELECT name || '|' || items_pending::text FROM annotation_queues WHERE id = 'q-a'`); got != "review-v2|1" {
		t.Errorf("tenant A queue writes did not apply: %q", got)
	}
	if got := scalar(`SELECT status FROM eval_runs WHERE id = 'run-a'`); got != "cancelled" {
		t.Errorf("tenant A cancel did not apply: %q", got)
	}
}

// The completed projection makes annotation_item_scores hold exactly the
// event's scores, and never writes a score for a config of another tenant.
func TestPGAnnotationCompletedProjectionPersistsScores(t *testing.T) {
	db := migratedpg.New(t, "annotation_scores")
	ctx := context.Background()
	pm := NewProjectionManager(db, nil)
	now := time.Now().UTC().Format(time.RFC3339)

	for _, stmt := range []string{
		`INSERT INTO score_configs (id, tenant_id, name, data_type) VALUES ('sc-a', 'tenant-a', 'quality', 'NUMERIC'), ('sc-b', 'tenant-b', 'other', 'NUMERIC')`,
		`INSERT INTO annotation_queues (id, tenant_id, name) VALUES ('q-a', 'tenant-a', 'review')`,
		`INSERT INTO annotation_queue_items (id, queue_id, tenant_id, trace_id) VALUES ('qi-a', 'q-a', 'tenant-a', 'trace-1')`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	submit := func(scores []map[string]interface{}) {
		t.Helper()
		ev := evalEvent(t, "annotation_queue_item.completed", map[string]interface{}{
			"item_id": "qi-a", "tenant_id": "tenant-a", "completed_by": "user-a", "user_id": "user-a",
			"completed_at": now, "updated_at": now, "scores": scores,
		})
		if err := pm.handleAnnotationItemCompleted(ctx, ev); err != nil {
			t.Fatalf("completed projection: %v", err)
		}
	}
	submit([]map[string]interface{}{
		{"id": "s1", "score_config_id": "sc-a", "score_id": "0.5", "created_at": now},
		{"id": "s2", "score_config_id": "sc-b", "score_id": "1", "created_at": now},
	})
	var rows []string
	if err := db.SelectContext(ctx, &rows, `SELECT score_config_id || '=' || score_id FROM annotation_item_scores WHERE queue_item_id = 'qi-a' AND tenant_id = 'tenant-a' ORDER BY 1`); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0] != "sc-a=0.5" {
		t.Fatalf("scores after first submit = %v, want [sc-a=0.5] (foreign config dropped)", rows)
	}

	// Resubmission replaces, not appends.
	submit([]map[string]interface{}{{"id": "s3", "score_config_id": "sc-a", "score_id": "0.9", "created_at": now}})
	rows = nil
	if err := db.SelectContext(ctx, &rows, `SELECT score_config_id || '=' || score_id FROM annotation_item_scores WHERE queue_item_id = 'qi-a' ORDER BY 1`); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0] != "sc-a=0.9" {
		t.Fatalf("scores after resubmit = %v, want [sc-a=0.9]", rows)
	}
}
