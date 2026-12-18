package database

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

var ErrPlaygroundSource = errors.New("this run supplies examples to a Playground draft. Keep the source or remove the draft first")
var ErrSelectionChanged = errors.New("the original answers changed or have no saved examples. Open a completed run and try again")

// Clone in the very same transaction as the run projection. The worker
// never sees an empty Playground run that could expand to the full dataset.
// The IDs in the event are not authorization, even during a replay.
func freezePlaygroundRows(ctx context.Context, tx *sqlx.Tx, tenant, id string, ids []string) error {
	if len(ids) == 0 {
		return ErrSelectionChanged
	}
	var source string
	err := tx.GetContext(ctx, &source, `SELECT r.id FROM eval_runs d JOIN eval_runs r
        ON r.tenant_id=d.tenant_id AND r.id=d.eval_config->'playground'->>'run_id'
        AND r.dataset_id=d.dataset_id AND r.dataset_version_id IS NOT DISTINCT FROM d.dataset_version_id
        AND r.lease_epoch::text=d.eval_config->'playground'->>'epoch'
        WHERE d.tenant_id=$1 AND d.id=$2 AND r.status='completed' AND d.run_trigger='playground'
        AND (COALESCE(d.eval_config->'playground'->>'comparison_id','')='' OR EXISTS (
            SELECT 1 FROM comparisons c WHERE c.tenant_id=d.tenant_id AND c.candidate_run_id=r.id
              AND c.id=d.eval_config->'playground'->>'comparison_id'))
        FOR SHARE OF r`, tenant, id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrSelectionChanged
	}
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO eval_run_items (
            id,eval_run_id,dataset_item_id,tenant_id,status,input_canonical,input_hash,created_at,updated_at,sample
        ) SELECT gen_random_uuid()::text,$1,i.dataset_item_id,i.tenant_id,'pending',i.input_canonical,i.input_hash,
                 now()+n.ordinality*interval '1 microsecond',now(),i.sample
          FROM unnest($2::text[]) WITH ORDINALITY AS n(id,ordinality)
          JOIN eval_run_items i ON i.id=n.id AND i.tenant_id=$3 AND i.eval_run_id=$4
          WHERE i.sample IS NOT NULL AND i.sample ? 'input'
        ON CONFLICT (eval_run_id,dataset_item_id) DO NOTHING`, id, pq.Array(ids), tenant, source)
	if err != nil {
		return err
	}
	count, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if count != int64(len(ids)) {
		return ErrSelectionChanged
	}
	_, err = tx.ExecContext(ctx, `UPDATE eval_runs SET total_items=$3 WHERE id=$1 AND tenant_id=$2`, id, tenant, count)
	return err
}
