package eval_runner

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

// DatasetMeasure is the last attempt for a scorer on an evaluation. It
// deliberately includes failed attempts so a stale successful run cannot
// hide a broken test. No prompts, answers or grader definitions are loaded.
type DatasetMeasure struct {
	ScorerID              string `db:"scorer_id"`
	EvaluationID          string `db:"evaluation_id"`
	RunID                 string `db:"run_id"`
	RunName               string `db:"run_name"`
	DatasetID             string `db:"dataset_id"`
	DatasetName           string `db:"dataset_name"`
	Status                string
	CreatedAt             time.Time `db:"created_at"`
	RunNumber             int32     `db:"run_number"`
	Model                 string
	FailureReason         string `db:"failure_reason"`
	Total, Failed, Scored int32
	Mean, Minimum         *float64
	BaselineRunID         string   `db:"baseline_run_id"`
	BaselineMean          *float64 `db:"baseline_mean"`
	PairedMean            *float64 `db:"paired_mean"`
	Paired, Worse         int32
	Verdict               string
	IsBaseline            bool `db:"is_baseline"`
}

func DatasetQuality(ctx context.Context, db *sqlx.DB, tenant, evaluation string) ([]DatasetMeasure, error) {
	var records []struct {
		DatasetMeasure
		Stats, Threshold, Delta []byte
	}
	err := db.SelectContext(ctx, &records, `
WITH latest AS (
    SELECT DISTINCT ON (r.schedule_id, r.dataset_id,
        CASE WHEN r.schedule_id IS NULL THEN r.eval_target_id END, scorer.id)
        r.id,scorer.id AS scorer_id
    FROM eval_runs r CROSS JOIN LATERAL unnest(r.scorer_config_ids) scorer(id)
    WHERE r.tenant_id=$1 AND r.run_trigger<>'playground' AND ($2='' OR r.schedule_id=$2)
      -- Keep retired definitions in run history, out of the current inbox.
      AND (r.schedule_id IS NULL OR EXISTS (
          SELECT 1 FROM eval_schedules e WHERE e.tenant_id=r.tenant_id
              AND e.id=r.schedule_id AND e.dataset_id=r.dataset_id
              AND scorer.id=ANY(e.scorer_config_ids)))
    ORDER BY r.schedule_id,r.dataset_id,CASE WHEN r.schedule_id IS NULL THEN r.eval_target_id END,
        scorer.id,r.created_at DESC,r.id DESC
)
SELECT l.scorer_id,COALESCE(r.schedule_id,'') AS evaluation_id,r.id AS run_id,r.run_number,r.name AS run_name,
       r.dataset_id,d.name AS dataset_name,r.status,r.created_at,COALESCE(r.eval_target_id,'') AS model,
       r.failure_reason,r.total_items AS total,r.failed_items AS failed,r.is_baseline,
       summary.v AS stats,gate.v->'minimum' AS threshold,
       COALESCE(b.id,'') AS baseline_run_id,pair.v AS delta
FROM latest l JOIN eval_runs r ON r.tenant_id=$1 AND r.id=l.id
    JOIN datasets d ON d.tenant_id=$1 AND d.id=r.dataset_id AND d.archived_at IS NULL
    JOIN score_configs c ON c.tenant_id=$1 AND c.id=l.scorer_id AND NOT c.is_archived
    LEFT JOIN eval_runs b ON b.tenant_id=$1 AND b.id=r.baseline_run_id AND b.id<>r.id AND NOT r.is_baseline
    LEFT JOIN LATERAL (SELECT v->>'name' AS name FROM jsonb_array_elements(CASE WHEN jsonb_typeof(r.scorer_snapshot)='array' THEN r.scorer_snapshot END) v WHERE v->>'id'=l.scorer_id LIMIT 1) frozen ON TRUE
    LEFT JOIN LATERAL (SELECT summary_item AS v FROM jsonb_array_elements(CASE WHEN jsonb_typeof(r.score_summary->'scores')='array' THEN r.score_summary->'scores' END) summary_item
        WHERE summary_item->>'name'=COALESCE(frozen.name,c.name) LIMIT 1) summary ON TRUE
    LEFT JOIN LATERAL (SELECT gate_item AS v FROM jsonb_array_elements(CASE WHEN jsonb_typeof(r.pass_gates)='array' THEN r.pass_gates END) gate_item WHERE gate_item->>'scorer_config_id'=l.scorer_id LIMIT 1) gate ON TRUE
    LEFT JOIN LATERAL (SELECT pair_item AS v FROM jsonb_array_elements(CASE WHEN jsonb_typeof(r.regression_result->'scores')='array' THEN r.regression_result->'scores' END) pair_item
        WHERE b.id IS NOT NULL AND (pair_item->>'scorer_id'=l.scorer_id OR (pair_item->>'scorer_id' IS NULL AND pair_item->>'score_name'=COALESCE(frozen.name,c.name))) LIMIT 1) pair ON TRUE
ORDER BY r.created_at DESC,r.id DESC,l.scorer_id`, tenant, evaluation)
	if err != nil {
		return nil, err
	}
	// Decode each historic JSON fragment independently. Casting JSON text in
	// SQL would let one old, malformed count break the entire quality view.
	result := make([]DatasetMeasure, 0, len(records))
	for _, row := range records {
		m := row.DatasetMeasure
		var stats scoreStatistic
		if json.Unmarshal(row.Stats, &stats) == nil && stats.Count >= 0 {
			m.Scored, m.Mean = stats.Count, stats.AvgScore
		}
		var minimum *float64
		if json.Unmarshal(row.Threshold, &minimum) == nil {
			m.Minimum = minimum
		}
		var pair struct {
			Baseline     *float64 `json:"baseline_avg"`
			Current      *float64 `json:"current_avg"`
			Pairs, Worse int32
			Verdict      string
			Regressed    bool
		}
		if len(row.Delta) != 0 && json.Unmarshal(row.Delta, &pair) == nil &&
			pair.Pairs >= 0 && pair.Worse >= 0 && pair.Worse <= pair.Pairs {
			m.BaselineMean, m.PairedMean = pair.Baseline, pair.Current
			m.Paired, m.Worse, m.Verdict = pair.Pairs, pair.Worse, pair.Verdict
			if m.Verdict == "" && pair.Regressed {
				m.Verdict = "regression"
			}
		}
		result = append(result, m)
	}
	return result, nil
}

type TrafficDay struct {
	Day                      string
	Scored, Numeric, Flagged int32
	Mean                     *float64
}
type TrafficMeasure struct {
	ScorerID, RuleID, LatestFlaggedTraceID string
	LastScoredAt                           time.Time
	Days                                   []TrafficDay
}

// The threshold belongs to the event. Editing a scorer tomorrow must not
// reinterpret yesterday's outputs. Read the same live-rule attribution as
// TrafficScores, including older Boolean results without a saved threshold.
func (r *Runner) TrafficQuality(ctx context.Context, tenant, evaluation string, days int) ([]TrafficMeasure, error) {
	if r == nil || r.chConn == nil {
		return nil, ErrTrafficUnavailable
	}
	filter := ""
	args := []any{tenant, time.Now().UTC().AddDate(0, 0, -days)}
	if evaluation != "" {
		var ids []string
		if err := r.db.SelectContext(ctx, &ids, `SELECT id FROM sampling_eval_rules WHERE tenant_id=$1 AND evaluation_id=$2`, tenant, evaluation); err != nil {
			return nil, err
		}
		if len(ids) == 0 {
			return nil, nil
		}
		filter = " AND rule IN (?)"
		args = append(args, ids)
	}
	rows, err := r.chConn.Query(ctx, `WITH
        JSONExtractString(Metadata,'sampling_rule_id') AS rule,
        if(DataType='BOOLEAN',toFloat64(BooleanValue),NumericValue) AS value_num,
        `+liveFlagSQL+` AS flagged
        SELECT ConfigId,rule,toString(toDate(Timestamp,'UTC')) AS day,
               count(),count(value_num),sum(ifNull(value_num,0)),countIf(flagged),
               argMaxIf(TraceId,Timestamp,flagged), max(Timestamp)
        FROM otel_trace_scores WHERE TenantId=? AND Source='EVAL' AND ConfigId!='' AND rule!=''
            AND Timestamp>=? AND Timestamp<=now64(6)`+filter+`
        GROUP BY ConfigId,rule,day ORDER BY ConfigId,rule,day`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []TrafficMeasure
	for rows.Next() {
		var scorer, rule, day, latest string
		var n, numeric, flags uint64
		var sum float64
		var ts time.Time
		if err := rows.Scan(&scorer, &rule, &day, &n, &numeric, &sum, &flags, &latest, &ts); err != nil {
			return nil, err
		}
		if len(result) == 0 || result[len(result)-1].ScorerID != scorer || result[len(result)-1].RuleID != rule {
			result = append(result, TrafficMeasure{ScorerID: scorer, RuleID: rule})
		}
		m := &result[len(result)-1]
		m.LastScoredAt = ts
		if latest != "" {
			m.LatestFlaggedTraceID = latest
		}
		point := TrafficDay{Day: day, Scored: int32(n), Flagged: int32(flags), Numeric: int32(numeric)}
		if numeric > 0 {
			mean := sum / float64(numeric)
			point.Mean = &mean
		}
		m.Days = append(m.Days, point)
	}
	return result, rows.Err()
}

type ReviewMeasure struct {
	ScorerID                              string `db:"scorer_id"`
	QueueID                               string `db:"queue_id"`
	QueueName                             string `db:"queue_name"`
	Waiting, Reviewed, Comparable, Agreed int32
	NextItemID                            string `db:"next_item_id"`
}

type ReviewLink struct {
	RunItemID   string `db:"eval_run_item_id"`
	QueueID     string `db:"queue_id"`
	QueueItemID string `db:"id"`
}

type ReviewQualityFilter struct {
	EvaluationID string
	RunID        string
	Days         int
	ItemIDs      []string
	LinkScorerID string
}

// Use the review queue ACL before computing counts or resolving grade links.
// A human score is comparable only to the very same scorer on the very same
// answer. Numeric agreement uses the threshold saved at execution, if any.
// Otherwise use exact equality. Live traces without a linked grade remain
// reviews and never contribute to the agreement denominator.
func ReviewQuality(ctx context.Context, db *sqlx.DB, tenant, actor string, filter ReviewQualityFilter) ([]ReviewMeasure, []ReviewLink, error) {
	var measures []ReviewMeasure
	var links []ReviewLink
	err := db.SelectContext(ctx, &measures, `
WITH visible AS (
    SELECT q.id AS queue_id,q.name AS queue_name,q.score_config_ids,i.id,i.status,i.priority,i.created_at,i.assigned_to,
           i.eval_run_item_id, r.scorer_snapshot, i.eval_run_id, i.live_evidence,
           q.status='active' AND i.status IN ('pending','in_progress') AS waiting
    FROM annotation_queues q JOIN annotation_queue_items i ON q.id=i.queue_id AND q.tenant_id=i.tenant_id
    LEFT JOIN eval_runs r ON r.id=i.eval_run_id AND r.tenant_id=q.tenant_id
    WHERE q.tenant_id=$1 AND (COALESCE(cardinality(q.annotators),0)=0 OR ($2<>'' AND $2=ANY(q.annotators)))
      AND ($3='' OR r.schedule_id=$3 OR EXISTS(
          SELECT 1 FROM sampling_eval_rules sr WHERE sr.tenant_id=$1 AND sr.evaluation_id=$3 AND sr.id=i.live_evidence->>'rule_id'
      )) AND ($4='' OR r.id=$4)
      AND ((q.status='active' AND i.status IN ('pending','in_progress')) OR
           (i.status='completed' AND i.completed_at>=now()-$5 * interval '1 day'))
), graded AS (
    SELECT v.queue_id,v.queue_name,v.id,v.waiting,v.assigned_to,v.priority,v.created_at,
           s.scorer_id,g.value AS grade,
           CASE WHEN v.live_evidence->>'scorer_id'=s.scorer_id THEN v.live_evidence->'choice_scores' ELSE f.choices END AS choices,
           CASE WHEN v.live_evidence->>'scorer_id'=s.scorer_id THEN v.live_evidence->'value' ELSE e.scores->f.name END AS automatic,
           CASE WHEN v.live_evidence->>'scorer_id'=s.scorer_id THEN (v.live_evidence->>'threshold')::float8 ELSE f.threshold END AS threshold
    FROM visible v CROSS JOIN LATERAL (
       SELECT unnest(v.score_config_ids) AS scorer_id WHERE v.waiting
       UNION
       SELECT score_config_id FROM annotation_item_scores WHERE queue_item_id=v.id AND tenant_id=$1 AND NOT v.waiting
    ) s
    LEFT JOIN annotation_item_scores g ON g.queue_item_id=v.id AND g.tenant_id=$1 AND g.score_config_id=s.scorer_id
    LEFT JOIN eval_run_items e ON e.tenant_id=$1 AND e.id=v.eval_run_item_id AND e.eval_run_id=v.eval_run_id AND e.status='completed'
    LEFT JOIN LATERAL (
        SELECT cfg->>'name' AS name, (cfg->>'pass_threshold')::float8 AS threshold, cfg->'choice_scores' AS choices
        FROM jsonb_array_elements(CASE WHEN jsonb_typeof(v.scorer_snapshot)='array' THEN v.scorer_snapshot END) cfg
        WHERE cfg->>'id'=s.scorer_id LIMIT 1
    ) f ON TRUE
),
-- Reviewers pick a label, while scored choices produce a number. Only map
-- the label through the rubric recorded with this answer. An unknown label
-- still counts as reviewed, but gives us no comparable numeric value.
normalized AS (
    SELECT g.*,CASE WHEN jsonb_typeof(g.grade)='string' AND jsonb_typeof(g.automatic)='number'
        THEN (SELECT c->'score' FROM jsonb_array_elements(CASE WHEN jsonb_typeof(g.choices)='array' THEN g.choices END) c
            WHERE c->'choice'=g.grade AND jsonb_typeof(c->'score')='number' LIMIT 1)
        ELSE g.grade END AS human
    FROM graded g
), matched AS (
    SELECT *,CASE
        WHEN jsonb_typeof(human)<>jsonb_typeof(automatic) THEN NULL
        WHEN jsonb_typeof(human)='number' AND threshold IS NOT NULL THEN ((human#>>'{}')::float8>=threshold)=((automatic#>>'{}')::float8>=threshold)
        WHEN jsonb_typeof(human) IN ('number','boolean','string') THEN human=automatic
    END AS agreement FROM normalized
)
SELECT queue_id,queue_name,scorer_id, count(*) FILTER(WHERE waiting) AS waiting,
       count(*) FILTER(WHERE NOT waiting AND grade IS NOT NULL) AS reviewed,
       count(agreement) AS comparable,count(*) FILTER(WHERE agreement) AS agreed,
       COALESCE((array_agg(id ORDER BY (assigned_to=$2) DESC,priority DESC,created_at,id)
          FILTER(WHERE waiting AND (assigned_to='' OR assigned_to=$2)))[1],'') AS next_item_id
FROM matched GROUP BY queue_id,queue_name,scorer_id ORDER BY waiting DESC,queue_id,scorer_id`, tenant, actor, filter.EvaluationID, filter.RunID, filter.Days)
	if err != nil {
		return nil, nil, err
	}
	if filter.RunID != "" && len(filter.ItemIDs) > 0 {
		err = db.SelectContext(ctx, &links, `SELECT DISTINCT ON (i.eval_run_item_id) i.eval_run_item_id,i.queue_id,i.id
            FROM annotation_queue_items i JOIN annotation_queues q ON q.tenant_id=i.tenant_id AND q.id=i.queue_id
            WHERE i.tenant_id=$1 AND (COALESCE(cardinality(q.annotators),0)=0 OR ($2<>'' AND $2=ANY(q.annotators)))
              AND i.eval_run_id=$3 AND i.eval_run_item_id=ANY($4::text[])
              AND ($5='' OR CASE WHEN i.status='completed' THEN EXISTS (
                  SELECT 1 FROM annotation_item_scores g
                  WHERE g.tenant_id=i.tenant_id AND g.queue_item_id=i.id AND g.score_config_id=$5
              ) ELSE $5=ANY(q.score_config_ids) END)
            ORDER BY i.eval_run_item_id,(q.status='active') DESC,(i.assigned_to=$2) DESC,i.updated_at DESC,i.id`,
			tenant, actor, filter.RunID, pq.Array(filter.ItemIDs), filter.LinkScorerID)
	}
	return measures, links, err
}

const liveFlagSQL = `ifNull((DataType='BOOLEAN' AND BooleanValue=0) OR
               (DataType='NUMERIC' AND JSONHas(Metadata,'pass_threshold') AND NumericValue<JSONExtractFloat(Metadata,'pass_threshold')),0)`

type FlaggedAnswer struct {
	ChoiceScores []ScoreConfigChoice
	TraceID      string
	Value        any
	Threshold    *float64
}

// Visit at most one page at a time. Include already queued trace IDs in the
// exclusion set so another click reaches the next set of flagged answers.
func (r *Runner) FlaggedTraffic(ctx context.Context, tenant, rule, scorer string, days, limit int, used map[string]bool) ([]FlaggedAnswer, error) {
	if r == nil || r.chConn == nil {
		return nil, ErrTrafficUnavailable
	}
	if tenant == "" || rule == "" || scorer == "" || days < 1 || days > 30 || limit < 1 || limit > 1000 {
		return nil, invalidEvaluation("invalid live selection")
	}
	rows, err := r.chConn.Query(ctx, `SELECT TraceId,argMax(DataType,(Timestamp,ScoreId)),
        argMax(ifNull(NumericValue,0),(Timestamp,ScoreId)),argMax(JSONExtractFloat(Metadata,'pass_threshold'),(Timestamp,ScoreId)),
        argMax(JSONExtractRaw(Metadata,'choice_scores'),(Timestamp,ScoreId))
        FROM otel_trace_scores
        WHERE TenantId=? AND Source='EVAL' AND ConfigId=? AND JSONExtractString(Metadata,'sampling_rule_id')=?
        AND Timestamp>=? AND Timestamp<=now64(6) AND `+liveFlagSQL+`
        GROUP BY TraceId ORDER BY max(Timestamp) DESC,TraceId LIMIT ?`, tenant, scorer, rule, time.Now().UTC().AddDate(0, 0, -days), limit+len(used))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []FlaggedAnswer
	for rows.Next() {
		var id, kind, choices string
		var number, threshold float64
		if err := rows.Scan(&id, &kind, &number, &threshold, &choices); err != nil {
			return nil, err
		}
		if id != "" && !used[id] {
			answer := FlaggedAnswer{TraceID: id, Value: false}
			if kind == "NUMERIC" {
				answer.Value = number
				answer.Threshold = &threshold
				if choices != "" {
					if err := json.Unmarshal([]byte(choices), &answer.ChoiceScores); err != nil {
						return nil, err
					}
				}
			}
			result = append(result, answer)
		}
		if len(result) == limit {
			break
		}
	}
	return result, rows.Err()
}
