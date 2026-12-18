package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/lib/pq"
)

// The queue row serializes assignments and keeps a batch all-or-nothing.
// The run is resolved from its completed item, never from a caller's run ID.
func (pm *ProjectionManager) handleAnnotationItemAdded(ctx context.Context, event Event) error {
	if pm.db == nil {
		return nil
	}
	var payload map[string]any
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return err
	}
	items, ok := payload["items"].([]any)
	if !ok {
		items = []any{payload}
	}
	if len(items) == 0 {
		return ErrInvalidReview
	}
	rows, err := json.Marshal(items)
	if err != nil {
		return err
	}
	queue, tenant := payloadString(payload["queue_id"]), payloadString(payload["tenant_id"])
	tx, err := pm.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var mode, status string
	var members pq.StringArray
	err = tx.QueryRowxContext(ctx, `SELECT assignment_mode,status,annotators FROM annotation_queues WHERE id=$1 AND tenant_id=$2 FOR UPDATE`, queue, tenant).Scan(&mode, &status, &members)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if actor, isCommand := payload["user_id"].(string); isCommand {
		if status == "archived" {
			return fmt.Errorf("%w: reopen this queue to add examples", ErrInvalidReview)
		}
		if len(members) > 0 && !slices.Contains(members, actor) {
			return ErrReviewAccess
		}
	}
	// Match the delete and retry lock order. A queued answer must not
	// disappear or change while the reviewer is assessing it.
	if _, err := tx.ExecContext(ctx, `SELECT r.id FROM eval_runs r WHERE r.tenant_id=$1 AND r.id IN (
        SELECT e.eval_run_id FROM eval_run_items e
        JOIN jsonb_to_recordset($2::jsonb) i(eval_run_item_id text) ON e.id=i.eval_run_item_id
        WHERE e.tenant_id=$1) ORDER BY r.id FOR SHARE`, tenant, rows); err != nil {
		return err
	}
	var offset int64
	if mode == "round_robin" && len(members) > 0 {
		if err := tx.GetContext(ctx, &offset, `SELECT count(*) FROM annotation_queue_items WHERE tenant_id=$1 AND queue_id=$2`, tenant, queue); err != nil {
			return err
		}
	}
	var found, added int
	err = tx.QueryRowxContext(ctx, `
 WITH candidates AS (
   SELECT i.*, e.eval_run_id AS run_id, row_number() OVER ()-1 AS idx
   FROM jsonb_to_recordset($1::jsonb) i(id text,trace_id text,observation_id text,priority int,eval_run_item_id text,live_evidence jsonb)
   LEFT JOIN eval_run_items e ON e.id=i.eval_run_item_id AND e.tenant_id=$2 AND e.status='completed'
   WHERE NULLIF(i.eval_run_item_id,'') IS NULL OR e.id IS NOT NULL
 ), inserted AS (
   INSERT INTO annotation_queue_items(id,tenant_id,queue_id,trace_id,observation_id,priority,status,
     created_at,updated_at,eval_run_id,eval_run_item_id,assigned_to,live_evidence)
   SELECT id,$2,$3,COALESCE(trace_id,''),COALESCE(observation_id,''),COALESCE(priority,0),'pending',
     $4::timestamptz,$4::timestamptz,COALESCE(run_id,''),COALESCE(eval_run_item_id,''),
     CASE WHEN COALESCE(cardinality($5::text[]),0)=0 THEN ''
       WHEN $6='round_robin' THEN ($5::text[])[1+(($7::bigint+idx)%cardinality($5::text[]))::int]
       WHEN $6='random' THEN ($5::text[])[1+floor(random()*cardinality($5::text[]))::int]
       ELSE '' END,live_evidence
   FROM candidates ON CONFLICT (id) DO NOTHING RETURNING id
 )
 SELECT (SELECT count(*) FROM candidates), (SELECT count(*) FROM inserted)`,
		rows, tenant, queue, payload["created_at"], members, mode, offset).Scan(&found, &added)
	if err != nil {
		return fmt.Errorf("add review items: %w", err)
	}
	if found != len(items) {
		return fmt.Errorf("%w: completed example not found", ErrInvalidReview)
	}
	if added > 0 {
		if _, err = tx.ExecContext(ctx, `UPDATE annotation_queues SET items_pending=items_pending+$3,updated_at=now() WHERE id=$1 AND tenant_id=$2`, queue, tenant, added); err != nil {
			return err
		}
	}
	return tx.Commit()
}
