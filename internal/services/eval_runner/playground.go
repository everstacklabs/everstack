package eval_runner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"

	"github.com/jmoiron/sqlx"
)

// A bench reuses the original examples, never today's dataset contents.
// The evaluation worker still owns execution, scoring, cancellation and
// retries. Only a dedicated CreateEvalRun selection can opt into this mode.
type PlaygroundSelection struct {
	RunID        string `json:"run_id"`
	ComparisonID string `json:"comparison_id,omitempty"`
	ScorerID     string `json:"scorer_id,omitempty"`
	Subset       string `json:"subset"`
	Seed         string `json:"seed,omitempty"`
	AgainstRunID string `json:"against_run_id,omitempty"`
	Epoch        int64  `json:"epoch"`
}

type PlaygroundSource struct {
	Selection PlaygroundSelection
	DatasetID string
	VersionID string
	ItemIDs   []string
	scorers   []byte
	positions map[string]int
	originals []comparisonItemRow
}

type PlaygroundMetric struct {
	Name, ScorerID, Kind string
	Boolean              bool
	Count, Better, Worse int32
	Original, Draft      *float64
}

type PlaygroundPage struct {
	Selection                PlaygroundSelection
	Rows                     []ComparisonRowData
	Total, Completed, Failed int
	Metrics                  []PlaygroundMetric
	Changed                  []string
}

func ResolvePlayground(ctx context.Context, db *sqlx.DB, tenant string, selection PlaygroundSelection) (*PlaygroundSource, error) {
	tx, err := db.BeginTxx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	src, err := readPlaygroundSource(ctx, tx, tenant, selection, false)
	if err != nil {
		return nil, err
	}
	if len(src.ItemIDs) == 0 {
		return nil, invalidEvaluation("there are no rows in this selection")
	}
	return src, tx.Commit()
}

func readPlaygroundSource(ctx context.Context, tx *sqlx.Tx, tenant string, selection PlaygroundSelection, frozen bool) (*PlaygroundSource, error) {
	if tenant == "" || selection.RunID == "" || len(selection.Seed) > 128 {
		return nil, invalidEvaluation("choose an original run")
	}
	src := &PlaygroundSource{Selection: selection, positions: make(map[string]int)}
	var epoch int64
	err := tx.QueryRowContext(ctx, `SELECT dataset_id,COALESCE(dataset_version_id,''),scorer_snapshot,lease_epoch
        FROM eval_runs WHERE tenant_id=$1 AND id=$2 AND status='completed'`, tenant, selection.RunID).
		Scan(&src.DatasetID, &src.VersionID, &src.scorers, &epoch)
	if err != nil {
		return nil, err
	}
	if frozen && epoch != selection.Epoch {
		return nil, ErrEvaluationChanged
	}
	src.Selection.Epoch = epoch
	originals, err := loadComparisonItems(ctx, tx, tenant, selection.RunID)
	if err != nil {
		return nil, err
	}
	for i, v := range originals {
		src.positions[v.ID] = i + 1
	}
	if frozen {
		// Read membership from the draft itself. Its source comparison can
		// later be removed and the sample must still be the same.
		src.originals = originals
		return src, nil
	}
	if selection.ComparisonID != "" {
		err = tx.GetContext(ctx, &src.Selection.AgainstRunID, `SELECT baseline_run_id FROM comparisons
            WHERE tenant_id=$1 AND id=$2 AND candidate_run_id=$3`, tenant, selection.ComparisonID, selection.RunID)
		if err != nil {
			return nil, err
		}
	}
	switch selection.Subset {
	case "worse":
		if selection.ComparisonID == "" {
			return nil, invalidEvaluation("select a comparison for rows that got worse")
		}
		data, err := comparisonRows(ctx, tx, tenant, selection.ComparisonID)
		if err != nil {
			return nil, err
		}
		selected := negativeCandidates(data, selection.ScorerID)
		byID := make(map[string]comparisonItemRow, len(originals))
		for _, item := range originals {
			byID[item.ID] = item
		}
		for _, id := range selected {
			if original, ok := byID[id]; ok {
				src.originals = append(src.originals, original)
			}
		}
	case "random":
		// A stable permutation lets preview and launch agree without the
		// client having to pass back a list of trusted example identifiers.
		keys := make(map[string][32]byte, len(originals))
		for _, v := range originals {
			keys[v.ID] = sha256.Sum256([]byte(selection.Seed + "\x00" + v.ID))
		}
		sort.Slice(originals, func(i, j int) bool {
			a, b := keys[originals[i].ID], keys[originals[j].ID]
			return bytes.Compare(a[:], b[:]) < 0
		})
		src.originals = originals[:min(20, len(originals))]
	case "all":
		src.originals = originals
	default:
		return nil, invalidEvaluation("choose all rows, a random sample or rows that got worse")
	}
	for _, item := range src.originals {
		src.ItemIDs = append(src.ItemIDs, item.ID)
	}
	return src, nil
}

func GetPlaygroundPage(ctx context.Context, db *sqlx.DB, tenant string, selection PlaygroundSelection, draft string, limit, offset int) (*PlaygroundPage, error) {
	if limit <= 0 {
		limit = 25
	}
	limit = min(limit, 100)
	if offset < 0 {
		return nil, invalidEvaluation("use a nonnegative row offset")
	}
	if tenant == "" {
		return nil, invalidEvaluation("an organization is required")
	}
	tx, err := db.BeginTxx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var draftScorers []byte
	if draft != "" {
		var meta []byte
		err = tx.QueryRowContext(ctx, `SELECT eval_config->'playground',scorer_snapshot FROM eval_runs
            WHERE id=$1 AND tenant_id=$2 AND run_trigger='playground'`, draft, tenant).Scan(&meta, &draftScorers)
		if err != nil {
			return nil, err
		}
		selection = PlaygroundSelection{}
		if err = json.Unmarshal(meta, &selection); err != nil {
			return nil, errors.New("read playground source")
		}
	}
	src, err := readPlaygroundSource(ctx, tx, tenant, selection, draft != "")
	if err != nil {
		return nil, err
	}
	if draft == "" {
		draftScorers = src.scorers
	}
	aligned, err := alignMeasures(src.scorers, draftScorers)
	if err != nil {
		return nil, err
	}
	page := &PlaygroundPage{Selection: src.Selection, Changed: aligned.changed}
	pairs := make([]comparisonPair, 0, len(src.originals))
	if draft != "" {
		items, err := loadComparisonItems(ctx, tx, tenant, draft)
		if err != nil {
			return nil, err
		}
		byDataset := make(map[string]comparisonItemRow, len(src.originals))
		for _, item := range src.originals {
			byDataset[item.DatasetItemID] = item
		}
		for _, item := range items {
			base, ok := byDataset[item.DatasetItemID]
			if !ok || base.InputHash.Valid && item.InputHash.Valid && base.InputHash.String != item.InputHash.String {
				return nil, ErrEvaluationChanged
			}
			pairs = append(pairs, comparisonPair{base: &base, cand: &item})
		}
	} else {
		for _, item := range src.originals {
			pairs = append(pairs, comparisonPair{base: &item, cand: &comparisonItemRow{}})
		}
	}
	page.Total = len(pairs)
	for _, p := range pairs {
		switch p.cand.Status {
		case "completed":
			page.Completed++
		case "failed":
			page.Failed++
		}
	}
	for _, p := range pairs[min(offset, len(pairs)):min(offset+limit, len(pairs))] {
		page.Rows = append(page.Rows, ComparisonRowData{
			RowNumber: src.positions[p.base.ID], DatasetItemID: p.base.DatasetItemID,
			BaselineItemID: p.base.ID, BaselineStatus: p.base.Status, BaselineError: p.base.Error.String,
			CandidateItemID: p.cand.ID, CandidateStatus: p.cand.Status, CandidateError: p.cand.Error.String,
			CandidateCost: p.cand.Cost.Float64, CandidateScores: p.cand.Scores,
			ScorerDeltas: aligned.deltas(p),
		})
	}
	meta := comparisonMetaRow{BaselineRunID: src.Selection.RunID, CandidateRunID: draft}
	if err := loadRowDetails(ctx, tx, tenant, meta, aligned, page.Rows); err != nil {
		return nil, err
	}
	page.Metrics = playgroundScores(pairs, aligned, draft != "")
	if draft != "" {
		// Only compare words and spend on completed pairs. A missing
		// provider price is not a free model call.
		var words, cost = PlaygroundMetric{Name: "Words per answer", Kind: "words"}, PlaygroundMetric{Name: "Cost per answer", Kind: "cost"}
		err = tx.QueryRowContext(ctx, `WITH completed AS (
            SELECT a.output->>'content' AS before_text,b.output->>'content' AS after_text,
                   `+comparableAnswerCost("a.")+` AS before_cost,`+comparableAnswerCost("b.")+` AS after_cost
            FROM eval_run_items a JOIN eval_run_items b ON a.dataset_item_id=b.dataset_item_id AND a.tenant_id=b.tenant_id
            WHERE a.tenant_id=$1 AND a.eval_run_id=$2 AND b.eval_run_id=$3 AND a.status='completed' AND b.status='completed'
        ) SELECT count(*) FILTER (WHERE before_text IS NOT NULL AND after_text IS NOT NULL),
            avg(cardinality(regexp_split_to_array(trim(before_text),'\s+'))) FILTER (WHERE after_text IS NOT NULL),
            avg(cardinality(regexp_split_to_array(trim(after_text),'\s+'))) FILTER (WHERE before_text IS NOT NULL),
            count(*) FILTER (WHERE before_cost IS NOT NULL AND after_cost IS NOT NULL),
            avg(before_cost) FILTER (WHERE before_cost IS NOT NULL AND after_cost IS NOT NULL),
            avg(after_cost) FILTER (WHERE before_cost IS NOT NULL AND after_cost IS NOT NULL)
            FROM completed`, tenant, src.Selection.RunID, draft).
			Scan(&words.Count, &words.Original, &words.Draft, &cost.Count, &cost.Original, &cost.Draft)
		if err != nil {
			return nil, err
		}
		if words.Count > 0 {
			page.Metrics = append(page.Metrics, words)
		}
		if cost.Count > 0 {
			page.Metrics = append(page.Metrics, cost)
		}
	}
	return page, tx.Commit()
}

// No statistical verdict on a deliberately selected subset. Unlike Compare,
// show added scorers as standalone results, and only compute deltas on
// unchanged scorers with answers on both sides.
func playgroundScores(pairs []comparisonPair, aligned measureAlignment, started bool) []PlaygroundMetric {
	grouped := map[string]*PlaygroundMetric{}
	add := func(name string, old, after *float64) {
		m := grouped[name]
		if m == nil {
			cfg, _ := aligned.measure(name)
			m = &PlaygroundMetric{Name: name, Kind: "score", ScorerID: cfg.id, Boolean: cfg.boolean}
			grouped[name] = m
		}
		m.Count++
		if old != nil {
			if m.Original == nil {
				m.Original = new(float64)
			}
			*m.Original += *old
		}
		if after != nil {
			if m.Draft == nil {
				m.Draft = new(float64)
			}
			*m.Draft += *after
		}
		if old != nil && after != nil {
			if *after > *old {
				m.Better++
			} else if *after < *old {
				m.Worse++
			}
		}
	}
	for _, p := range pairs {
		if !started {
			if p.base.Status == "completed" {
				for name, v := range itemScoreMap(p.base.Scores) {
					add(name, &v, nil)
				}
			}
			continue
		}
		if p.cand.Status != "completed" {
			continue
		}
		for _, d := range aligned.deltas(p) {
			add(d.Name, &d.Baseline, &d.Candidate)
		}
		for name, v := range itemScoreMap(p.cand.Scores) {
			if _, exists := aligned.measure(name); !exists {
				add(name, nil, &v)
			}
		}
	}
	result := make([]PlaygroundMetric, 0, len(grouped))
	for _, m := range grouped {
		if m.Original != nil {
			*m.Original /= float64(m.Count)
		}
		if m.Draft != nil {
			*m.Draft /= float64(m.Count)
		}
		result = append(result, *m)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result
}
