package eval_runner

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
)

// A grade is only comparable when it measured the same thing. Snapshot IDs
// survive renames. If the evaluator itself changed, surface that in provenance
// and exclude the column from the verdict, the drill-down and regression gates.
// Historical runs without snapshots keep name-based matching.
type alignedMeasure struct {
	baseline string
	id       string
	boolean  bool
}
type measureAlignment struct {
	aligned map[string]alignedMeasure
	changed []string
}

func alignMeasures(a, b []byte) (measureAlignment, error) {
	var result measureAlignment
	if len(a) == 0 || len(b) == 0 {
		return result, nil
	}
	var base, candidate []ScoreConfig
	if json.Unmarshal(a, &base) != nil || json.Unmarshal(b, &candidate) != nil {
		return result, fmt.Errorf("read frozen scorers for comparison")
	}
	if base == nil || candidate == nil {
		return result, nil
	}
	result.aligned = make(map[string]alignedMeasure)
	byID := map[string]ScoreConfig{}
	for _, cfg := range base {
		byID[cfg.ID] = cfg
	}
	for _, cfg := range candidate {
		prev, ok := byID[cfg.ID]
		delete(byID, cfg.ID)
		before := prev.Name
		prev.Name, prev.Slug = cfg.Name, cfg.Slug
		if !ok || !reflect.DeepEqual(prev, cfg) {
			result.changed = append(result.changed, cfg.Name)
			continue
		}
		result.aligned[cfg.Name] = alignedMeasure{baseline: before, id: cfg.ID, boolean: effectiveOutputType(cfg) == "boolean"}
	}
	for _, v := range byID {
		result.changed = append(result.changed, v.Name)
	}
	sort.Strings(result.changed)
	return result, nil
}

func (m measureAlignment) measure(name string) (alignedMeasure, bool) {
	if m.aligned == nil {
		return alignedMeasure{baseline: name}, true
	}
	v, ok := m.aligned[name]
	return v, ok
}

func (m measureAlignment) deltas(p comparisonPair) []ScorerCellDelta {
	// A failed answer can contain a partial set of scores. It contributes
	// to the error-rate signal, never to a quality claim.
	if p.base.Status != "" && p.base.Status != "completed" || p.cand.Status != "" && p.cand.Status != "completed" {
		return nil
	}
	base, candidate := itemScoreMap(p.base.Scores), itemScoreMap(p.cand.Scores)
	result := make([]ScorerCellDelta, 0, len(candidate))
	for name, after := range candidate {
		measure, comparable := m.measure(name)
		before, exists := base[measure.baseline]
		if !comparable || !exists {
			continue
		}
		result = append(result, ScorerCellDelta{Name: name, Baseline: before, Candidate: after, Delta: after - before, Boolean: measure.boolean})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result
}

func (m measureAlignment) compare(pairs []comparisonPair) []ScorerResult {
	type series struct {
		a, b          []float64
		worse, better int
	}
	results := map[string]*series{}
	for _, p := range pairs {
		for _, d := range m.deltas(p) {
			v := results[d.Name]
			if v == nil {
				v = &series{}
				results[d.Name] = v
			}
			v.a = append(v.a, d.Baseline)
			v.b = append(v.b, d.Candidate)
			switch {
			case d.Delta < 0:
				v.worse++
			case d.Delta > 0:
				v.better++
			}
		}
	}
	out := make([]ScorerResult, 0, len(results))
	for name, s := range results {
		metric, _ := m.measure(name)
		pc := comparePaired(s.a, s.b)
		out = append(out, ScorerResult{
			Name: name, ScorerID: metric.id, Boolean: metric.boolean, Worse: s.worse, Better: s.better, Unchanged: pc.n - s.worse - s.better,
			BaselineMean: pc.meanA, CandidateMean: pc.meanB, MeanDiff: pc.meanDiff,
			CILow: pc.ciLow, CIHigh: pc.ciHigh, PValue: pc.pValue, Verdict: pc.verdict, N: pc.n,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
