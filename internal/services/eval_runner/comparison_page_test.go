package eval_runner

import (
	"testing"
)

func TestComparisonFiltersMatchDrilldown(t *testing.T) {
	rows := []ComparisonRowData{
		{RowNumber: 1, CandidateItemID: "a", ScorerDeltas: []ScorerCellDelta{{Name: "a", Delta: -.2}, {Name: "b", Delta: .2}}},
		{RowNumber: 2, CandidateItemID: "b", ScorerDeltas: []ScorerCellDelta{{Name: "a", Delta: -.4}}},
		{RowNumber: 3, CandidateItemID: "c", ScorerDeltas: []ScorerCellDelta{{Name: "a", Delta: .1}}},
		{RowNumber: 4, CandidateItemID: "d", ScorerDeltas: []ScorerCellDelta{{Name: "b"}}},
		{RowNumber: 5, CandidateItemID: "e"},
	}
	p := filterComparisonRows(rows, ComparisonFilter{Change: "worse", Sort: "drop", Limit: 1}, nil)
	if p.Worse != 2 || p.Better != 1 || p.Unscored != 1 || p.Unchanged != 1 || p.Total != 2 || len(p.Rows) != 1 || p.Rows[0].RowNumber != 2 {
		t.Fatalf("partition %+v", p)
	}
	p = filterComparisonRows(rows, ComparisonFilter{Scorer: "b", Sort: "gain", Limit: 1}, nil)
	if p.Better != 1 || p.Worse != 0 || p.Unscored != 3 || p.Unchanged != 1 || p.Total != 5 || p.Rows[0].RowNumber != 1 {
		t.Fatalf("focused partition %+v", p)
	}
	p = filterComparisonRows(rows, ComparisonFilter{Change: "worse", Sort: "drop", Limit: 1, Offset: 1}, map[string]bool{"a": true, "b": true})
	if p.Better != 0 || p.Unscored != 0 || p.Total != 2 || len(p.Rows) != 1 || p.Rows[0].RowNumber != 1 {
		t.Fatalf("page %+v", p)
	}
}

func TestComparisonChangedJudge(t *testing.T) {
	m, err := alignMeasures([]byte(`[{"id":"judge","name":"safe","eval_prompt":"policy v1"},{"id":"tone","name":"old"}]`),
		[]byte(`[{"id":"judge","name":"safe","eval_prompt":"policy v2"},{"id":"tone","name":"new"}]`))
	if err != nil || len(m.changed) != 1 || m.changed[0] != "safe" {
		t.Fatalf("changed %v, %v", m, err)
	}
	p := comparisonPair{base: &comparisonItemRow{Scores: []byte(`{"safe":true,"old":0.3}`)}, cand: &comparisonItemRow{Scores: []byte(`{"safe":false,"new":0.9}`)}}
	results := m.compare([]comparisonPair{p})
	if len(results) != 1 || results[0].Name != "new" || results[0].Better != 1 || results[0].N != 1 {
		t.Fatalf("verdict %+v", results)
	}
	if d := m.deltas(p); len(d) != 1 || d[0].Name != "new" {
		t.Fatalf("deltas %+v", d)
	}
	p.cand.Status = "failed"
	if len(m.deltas(p)) != 0 {
		t.Fatal("counted scores for an incomplete response")
	}
}
