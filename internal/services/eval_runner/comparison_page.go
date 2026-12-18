package eval_runner

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

type ComparisonFilter struct {
	Change, Search, Scorer, Sort string
	Limit, Offset                int
}

type ComparisonPage struct {
	Worse, Better, Unchanged, Unscored, Total int
	Rows                                      []ComparisonRowData
}

type comparisonMetaRow struct {
	BaselineRunID    string `db:"baseline_run_id"`
	CandidateRunID   string `db:"candidate_run_id"`
	MatchMode        string `db:"match_mode"`
	BaseScorers      []byte `db:"base_scorers"`
	CandidateScorers []byte `db:"candidate_scorers"`
}

// Keep existing callers and filters compatible.
func GetComparisonRows(ctx context.Context, db *sqlx.DB, tenant, id string, limit, offset int, onlyRegressions bool) ([]ComparisonRowData, int, error) {
	f := ComparisonFilter{Limit: limit, Offset: offset}
	if onlyRegressions {
		f.Change = "worse"
	}
	page, err := GetComparisonPage(ctx, db, tenant, id, f)
	if err != nil {
		return nil, 0, err
	}
	return page.Rows, page.Total, nil
}

func GetComparisonPage(ctx context.Context, db *sqlx.DB, tenant, id string, f ComparisonFilter) (*ComparisonPage, error) {
	if tenant == "" || id == "" {
		return nil, invalidEvaluation("a tenant and comparison are required")
	}
	switch f.Change {
	case "", "worse", "better", "unchanged", "unscored":
	default:
		return nil, invalidEvaluation("unknown change filter")
	}
	switch f.Sort {
	case "", "row", "drop", "gain":
	default:
		return nil, invalidEvaluation("unknown comparison order")
	}
	f.Search = strings.TrimSpace(f.Search)
	if len(f.Search) > 2048 {
		return nil, invalidEvaluation("search is too long")
	}
	// A retry must not combine an earlier set of grades with newer answers.
	tx, err := db.BeginTxx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	loaded, err := comparisonRows(ctx, tx, tenant, id)
	if err != nil {
		return nil, err
	}
	meta, measures := loaded.meta, loaded.measures
	var found map[string]bool
	if f.Search != "" {
		var ids []string
		if err := tx.SelectContext(ctx, &ids, `SELECT id FROM eval_run_items
            WHERE tenant_id=$1 AND eval_run_id IN ($2,$3)
            AND strpos(lower(concat_ws(' ', COALESCE(sample->'input',input_canonical)::text,
            sample->'expected_output'::text,output::text,error,scores::text)),lower($4))>0`,
			tenant, meta.BaselineRunID, meta.CandidateRunID, f.Search); err != nil {
			return nil, err
		}
		found = make(map[string]bool, len(ids))
		for _, id := range ids {
			found[id] = true
		}
	}
	page := filterComparisonRows(loaded.rows, f, found)
	if err := loadRowDetails(ctx, tx, tenant, meta, measures, page.Rows); err != nil {
		return nil, err
	}
	return page, tx.Commit()
}

func (m measureAlignment) rows(mode string, base, candidate []comparisonItemRow) []ComparisonRowData {
	pairs := pairComparisonItems(mode, base, candidate)
	positions := make(map[string]int, len(candidate))
	for i := range candidate {
		positions[candidate[i].ID] = i + 1
	}
	rows := make([]ComparisonRowData, 0, len(pairs))
	for _, p := range pairs {
		row := ComparisonRowData{
			InputHash: p.base.InputHash.String, RowNumber: positions[p.cand.ID], DatasetItemID: p.cand.DatasetItemID,
			BaselineItemID: p.base.ID, CandidateItemID: p.cand.ID, ScorerDeltas: m.deltas(p),
			BaselineStatus: p.base.Status, CandidateStatus: p.cand.Status, CandidateCost: p.cand.Cost.Float64,
			BaselineError: p.base.Error.String, CandidateError: p.cand.Error.String, CandidateScores: p.cand.Scores,
			InputPreview:   previewString(p.base.InputCanonical, 200),
			BaselineOutput: compactJSONString(p.base.Output), CandidateOutput: compactJSONString(p.cand.Output),
		}
		for _, d := range row.ScorerDeltas {
			if d.Delta < 0 {
				row.Regression = true
				break
			}
		}
		rows = append(rows, row)
	}
	return rows
}

// A row can get worse on one measure and better on another. The combined
// view counts it once under worse. A selected measure has its own partition.
func filterComparisonRows(rows []ComparisonRowData, f ComparisonFilter, found map[string]bool) *ComparisonPage {
	page := &ComparisonPage{}
	type entry struct {
		index int
		rank  float64
	}
	retained := make([]entry, 0, len(rows))
	for i, r := range rows {
		if found != nil && !found[r.BaselineItemID] && !found[r.CandidateItemID] {
			continue
		}
		low, high := math.Inf(1), math.Inf(-1)
		for _, d := range r.ScorerDeltas {
			if f.Scorer != "" && f.Scorer != d.Name {
				continue
			}
			low = min(low, d.Delta)
			high = max(high, d.Delta)
		}
		var kind string
		switch {
		case low < 0:
			kind = "worse"
			page.Worse++
		case high > 0:
			kind = "better"
			page.Better++
		case math.IsInf(low, 1):
			kind = "unscored"
			page.Unscored++
		default:
			kind = "unchanged"
			page.Unchanged++
		}
		if f.Change != "" && kind != f.Change {
			continue
		}
		rank := float64(r.RowNumber)
		if f.Sort == "drop" {
			rank = low
		} else if f.Sort == "gain" {
			rank = -high
		}
		retained = append(retained, entry{index: i, rank: rank})
	}
	if f.Sort == "drop" || f.Sort == "gain" {
		sort.SliceStable(retained, func(i, j int) bool { return retained[i].rank < retained[j].rank })
	}
	page.Total = len(retained)
	start := min(max(0, f.Offset), page.Total)
	limit := min(f.Limit, comparisonRowsMaxLimit)
	if limit <= 0 {
		limit = comparisonRowsDefaultLimit
	}
	for _, e := range retained[start:min(start+limit, page.Total)] {
		page.Rows = append(page.Rows, rows[e.index])
	}
	return page
}

func loadRowDetails(ctx context.Context, tx *sqlx.Tx, tenant string, meta comparisonMetaRow, m measureAlignment, rows []ComparisonRowData) error {
	if len(rows) == 0 {
		return nil
	}
	ids := make([]string, 0, len(rows)*2)
	pending := make(map[string]*ComparisonRowData, len(rows)*2)
	for i := range rows {
		r := &rows[i]
		ids = append(ids, r.BaselineItemID, r.CandidateItemID)
		pending[r.BaselineItemID], pending[r.CandidateItemID] = r, r
	}
	records, err := tx.QueryContext(ctx, `SELECT e.id,e.eval_run_id,COALESCE(e.sample->'input',e.input_canonical,d.input),
        COALESCE(e.sample->'expected_output',d.expected_output),e.output,e.scores,
        COALESCE(e.trace_id,''),COALESCE(e.correlation_id,''),e.updated_at
        FROM eval_run_items e LEFT JOIN dataset_items d ON e.sample IS NULL AND d.tenant_id=e.tenant_id AND d.id=e.dataset_item_id
        WHERE e.id=ANY($1::text[]) AND e.tenant_id=$2 AND e.eval_run_id IN ($3,$4)`,
		pq.Array(ids), tenant, meta.BaselineRunID, meta.CandidateRunID)
	if err != nil {
		return err
	}
	defer records.Close()
	for records.Next() {
		var id, run, trace, correlation string
		var input, expected, output, scores []byte
		var updated time.Time
		if err := records.Scan(&id, &run, &input, &expected, &output, &scores, &trace, &correlation, &updated); err != nil {
			return err
		}
		r := pending[id]
		var values map[string]any
		_ = json.Unmarshal(scores, &values)
		if run == meta.BaselineRunID {
			r.BaselineOutput = compactJSONString(output)
			r.BaselineScores = scores
			if r.CandidateItemID == "" {
				r.Input, r.Expected = input, expected
			}
			r.InputPreview = previewString(input, 200)
			for i, d := range r.ScorerDeltas {
				cfg, _ := m.measure(d.Name)
				r.ScorerDeltas[i].BaselineReason, _ = values[cfg.baseline+"_reason"].(string)
			}
		} else {
			r.CandidateOutput = compactJSONString(output)
			r.Input, r.Expected = input, expected
			r.TraceID, r.CorrelationID, r.CandidateUpdatedAt = trace, correlation, updated
			for i, d := range r.ScorerDeltas {
				r.ScorerDeltas[i].Reason, _ = values[d.Name+"_reason"].(string)
			}
		}
	}
	return records.Err()
}

type comparisonData struct {
	meta     comparisonMetaRow
	measures measureAlignment
	rows     []ComparisonRowData
}

func comparisonRows(ctx context.Context, tx *sqlx.Tx, tenant, id string) (*comparisonData, error) {
	var meta comparisonMetaRow
	err := tx.GetContext(ctx, &meta, `SELECT c.baseline_run_id,c.candidate_run_id,c.match_mode,
        a.scorer_snapshot AS base_scorers,b.scorer_snapshot AS candidate_scorers
        FROM comparisons c JOIN eval_runs a ON a.tenant_id=c.tenant_id AND a.id=c.baseline_run_id
        JOIN eval_runs b ON b.tenant_id=c.tenant_id AND b.id=c.candidate_run_id
        WHERE c.tenant_id=$1 AND c.id=$2`, tenant, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrComparisonNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("load comparison: %w", err)
	}
	measures, err := alignMeasures(meta.BaseScorers, meta.CandidateScorers)
	if err != nil {
		return nil, err
	}
	base, err := loadComparisonItems(ctx, tx, tenant, meta.BaselineRunID)
	if err != nil {
		return nil, err
	}
	candidate, err := loadComparisonItems(ctx, tx, tenant, meta.CandidateRunID)
	if err != nil {
		return nil, err
	}

	return &comparisonData{meta: meta, measures: measures, rows: measures.rows(meta.MatchMode, base, candidate)}, nil
}

// RegressionCandidates obtains only completed answer IDs using exactly the
// same pairing and grader versions as the comparison. No answer payloads
// are read for queue creation.
func RegressionCandidates(ctx context.Context, db *sqlx.DB, tenant, id, scorer string) ([]string, error) {
	if tenant == "" || id == "" {
		return nil, invalidEvaluation("a comparison is required")
	}
	tx, err := db.BeginTxx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	loaded, err := comparisonRows(ctx, tx, tenant, id)
	if err != nil {
		return nil, err
	}
	return negativeCandidates(loaded, scorer), tx.Commit()
}

func negativeCandidates(loaded *comparisonData, scorer string) []string {
	type drop struct {
		id    string
		delta float64
	}
	var matches []drop
	for _, row := range loaded.rows {
		worst := 0.0
		for _, d := range row.ScorerDeltas {
			m, _ := loaded.measures.measure(d.Name)
			if scorer == "" || m.id == scorer {
				worst = min(worst, d.Delta)
			}
		}
		if worst < 0 && row.CandidateStatus == "completed" {
			matches = append(matches, drop{row.CandidateItemID, worst})
		}
	}
	sort.SliceStable(matches, func(i, j int) bool { return matches[i].delta < matches[j].delta })
	result := make([]string, len(matches))
	for i, v := range matches {
		result[i] = v.id
	}
	return result
}
