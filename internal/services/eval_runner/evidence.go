package eval_runner

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jmoiron/sqlx"
)

// ScoreEvidence is a narrow read model across the three score stores. It
// contains a grade and a locator, never input, answers, reviewer notes or code.
type ScoreEvidence struct {
	ID, ScorerID, ScorerName, Source, ParentID, ParentName, ItemID string
	RecordedAt                                                     time.Time
	Value                                                          any
}

func RunScores(ctx context.Context, db *sqlx.DB, tenant, scorer string, limit, offset int) ([]ScoreEvidence, error) {
	// Keys in scores refer to the name when the run started. Only pre-snapshot
	// runs may fall back to a live name, and still require the matching ID.
	return readEvidence(ctx, db, `WITH runs AS (
        SELECT r.tenant_id,r.id,r.name,
            CASE WHEN r.scorer_snapshot IS NULL THEN current.name ELSE frozen.scorer_name END AS scorer_name
        FROM eval_runs r
        LEFT JOIN score_configs current ON current.id=$2 AND current.tenant_id=r.tenant_id
        LEFT JOIN LATERAL (
            SELECT config->>'name' AS scorer_name
            FROM jsonb_array_elements(r.scorer_snapshot) config WHERE config->>'id'=$2 LIMIT 1
        ) frozen ON TRUE
        WHERE r.tenant_id=$1 AND r.scorer_config_ids @> ARRAY[$2]::text[]
    )
    SELECT i.id,r.scorer_name,i.updated_at,i.scores->r.scorer_name,r.id,r.name,i.id
        FROM runs r JOIN eval_run_items i ON i.tenant_id=r.tenant_id AND i.eval_run_id=r.id
        WHERE i.status='completed' AND jsonb_typeof(i.scores->r.scorer_name) IN ('number','boolean','string')
        ORDER BY i.updated_at DESC,i.id LIMIT $3 OFFSET $4`, scorer, "run", tenant, scorer, limit, offset)
}

func ReviewScores(ctx context.Context, db *sqlx.DB, tenant, actor, scorer string, limit, offset int) ([]ScoreEvidence, error) {
	// Match ListQueues and ListQueueItems. A tenant member cannot learn
	// scores or queue names from a restricted queue they do not belong to.
	return readEvidence(ctx, db, `SELECT g.id,g.scorer_name,g.created_at,g.value,q.id,q.name,i.id
        FROM annotation_item_scores g
        JOIN annotation_queue_items i ON i.id=g.queue_item_id AND i.tenant_id=g.tenant_id
        JOIN annotation_queues q ON q.id=i.queue_id AND q.tenant_id=i.tenant_id
        WHERE g.tenant_id=$1 AND g.score_config_id=$2 AND i.status='completed'
            AND (COALESCE(cardinality(q.annotators),0)=0 OR ($3<>'' AND $3=ANY(q.annotators)))
            AND jsonb_typeof(g.value) IN ('number','boolean','string')
        ORDER BY g.created_at DESC,g.id LIMIT $4 OFFSET $5`, scorer, "review", tenant, scorer, actor, limit, offset)
}

func readEvidence(ctx context.Context, db *sqlx.DB, statement, scorer, source string, args ...any) ([]ScoreEvidence, error) {
	rows, err := db.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []ScoreEvidence
	for rows.Next() {
		v := ScoreEvidence{Source: source, ScorerID: scorer}
		var value []byte
		if err := rows.Scan(&v.ID, &v.ScorerName, &v.RecordedAt, &value, &v.ParentID, &v.ParentName, &v.ItemID); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(value, &v.Value); err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	return items, rows.Err()
}

func (r *Runner) TrafficScores(ctx context.Context, tenant, scorer, rule string, limit, offset int) ([]ScoreEvidence, error) {
	if r == nil || r.chConn == nil {
		return nil, ErrTrafficUnavailable
	}
	if tenant == "" || (rule == "" && scorer == "") {
		return nil, invalidEvaluation("provide a live rule or a scorer")
	}
	args := []any{tenant}
	where := "TenantId=? AND ConfigId!=''"
	if scorer != "" {
		where += " AND ConfigId=?"
		args = append(args, scorer)
	}
	if rule != "" {
		where += " AND Source='EVAL' AND JSONExtractString(Metadata,'sampling_rule_id')=?"
		args = append(args, rule)
	}
	args = append(args, limit, offset)
	rows, err := r.chConn.Query(ctx, `SELECT ScoreId,ConfigId,Name,Timestamp,TraceId,Source,
        if(Source='EVAL',JSONExtractString(Metadata,'sampling_rule_id'),''),
        DataType,NumericValue,StringValue,BooleanValue FROM otel_trace_scores WHERE `+where+`
        ORDER BY Timestamp DESC,ScoreId LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []ScoreEvidence{}
	for rows.Next() {
		var v ScoreEvidence
		var source, kind string
		var n *float64
		var s *string
		var b *uint8
		if err := rows.Scan(&v.ID, &v.ScorerID, &v.ScorerName, &v.RecordedAt, &v.ItemID, &source, &v.ParentID, &kind, &n, &s, &b); err != nil {
			return nil, err
		}
		switch {
		case kind == "BOOLEAN" && b != nil:
			v.Value = *b != 0
		case kind == "CATEGORICAL" && s != nil:
			v.Value = *s
		case n != nil:
			v.Value = *n
		default:
			return nil, errors.New("invalid trace score")
		}
		v.Source = "traffic"
		if source == "API" {
			v.Source = "api"
		}
		items = append(items, v)
	}
	return items, rows.Err()
}
