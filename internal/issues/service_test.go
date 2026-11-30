package issues

import (
	"fmt"
	"testing"
	"time"
)

func TestPageIssues_FiltersBeforePaging(t *testing.T) {
	t0 := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	resolvedAt := t0.Add(time.Hour)
	var aggs []IssueAgg
	states := map[string]IssueState{}
	// 10 groups ranked by count: fp0 has the most occurrences.
	for i := 0; i < 10; i++ {
		fp := fmt.Sprintf("fp%d", i)
		aggs = append(aggs, IssueAgg{Fingerprint: fp, Count: int64(100 - i), LastSeen: t0.Add(2 * time.Hour)})
	}
	// fp0..fp3 resolved before their last occurrence: regressed.
	for i := 0; i < 4; i++ {
		states[fmt.Sprintf("fp%d", i)] = IssueState{Status: StatusResolved, ResolvedAt: &resolvedAt}
	}
	// fp4 resolved after its last occurrence: stays resolved.
	later := t0.Add(3 * time.Hour)
	states["fp4"] = IssueState{Status: StatusResolved, ResolvedAt: &later}
	// fp5, fp6 ignored. fp7..fp9 have no state: unresolved.
	states["fp5"] = IssueState{Status: StatusIgnored}
	states["fp6"] = IssueState{Status: StatusIgnored}

	all := pageIssues(aggs, states, "", 100, 0)
	if all.Total != 10 || len(all.Issues) != 10 {
		t.Fatalf("all: total %d, page %d", all.Total, len(all.Issues))
	}
	want := StatusCounts{Unresolved: 3, Regressed: 4, Resolved: 1, Ignored: 2}
	if all.Counts != want {
		t.Fatalf("counts %+v, want %+v", all.Counts, want)
	}

	// Unresolved includes regressed: 7 issues. A page of 3 from offset 3
	// must hold the 4th to 6th of them, not a slice of the unfiltered list.
	page := pageIssues(aggs, states, StatusUnresolved, 3, 3)
	if page.Total != 7 {
		t.Fatalf("unresolved total %d, want 7", page.Total)
	}
	got := []string{}
	for _, iss := range page.Issues {
		got = append(got, iss.Fingerprint+"="+iss.Status)
	}
	if fmt.Sprint(got) != "[fp3=regressed fp7=unresolved fp8=unresolved]" {
		t.Fatalf("unresolved page %v", got)
	}

	if r := pageIssues(aggs, states, StatusRegressed, 100, 0); r.Total != 4 {
		t.Fatalf("regressed total %d, want 4", r.Total)
	}
	if r := pageIssues(aggs, states, StatusIgnored, 1, 5); r.Total != 2 || len(r.Issues) != 0 {
		t.Fatalf("ignored past the end: total %d, page %d", r.Total, len(r.Issues))
	}
	if all.Truncated {
		t.Fatal("10 groups is not truncated")
	}
}

func TestTrendIntervalAndZeroFill(t *testing.T) {
	t0 := time.Date(2026, 11, 20, 10, 30, 0, 0, time.UTC)
	cases := []struct {
		d    time.Duration
		req  string
		want string
	}{
		{time.Hour, "", "minute"},
		{6 * time.Hour, "", "minute"},
		{24 * time.Hour, "", "hour"},
		{7 * 24 * time.Hour, "", "day"},
		{7 * 24 * time.Hour, "HOUR", "hour"},
		{time.Hour, "week", "minute"},
		// A requested bucket that would exceed the point cap is coarsened.
		{30 * 24 * time.Hour, "minute", "hour"}, // 720 points
		{40 * 24 * time.Hour, "hour", "day"},
		{5 * 24 * time.Hour, "minute", "hour"},
	}
	for _, c := range cases {
		if got := trendInterval(t0, t0.Add(c.d), c.req); got != c.want {
			t.Errorf("trendInterval(%v, %q) = %s, want %s", c.d, c.req, got, c.want)
		}
	}

	// 10:30 to 14:30 hourly: buckets 10, 11, 12, 13, 14; occurrences at 11
	// and 13 only.
	points := []TrendPoint{
		{Timestamp: time.Date(2026, 11, 20, 11, 0, 0, 0, time.UTC), Count: 3},
		{Timestamp: time.Date(2026, 11, 20, 13, 0, 0, 0, time.UTC), Count: 1},
	}
	filled := zeroFillTrend(points, t0, t0.Add(4*time.Hour), "hour")
	got := []int64{}
	for _, p := range filled {
		got = append(got, p.Count)
	}
	if fmt.Sprint(got) != "[0 3 0 1 0]" {
		t.Fatalf("zero-filled %v", got)
	}
	if got := zeroFillTrend(points, t0, t0.Add(-time.Hour), "minute"); len(got) != 0 {
		t.Fatalf("inverted window filled %d points", len(got))
	}
	if !filled[0].Timestamp.Equal(time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("first bucket %v", filled[0].Timestamp)
	}
}

func TestMatchesStatus(t *testing.T) {
	cases := []struct {
		filter, status string
		want           bool
	}{
		{"", StatusIgnored, true},
		{StatusUnresolved, StatusUnresolved, true},
		{StatusUnresolved, StatusRegressed, true},
		{StatusUnresolved, StatusResolved, false},
		{StatusRegressed, StatusUnresolved, false},
		{StatusResolved, StatusRegressed, false},
		{StatusIgnored, StatusIgnored, true},
	}
	for _, c := range cases {
		if got := matchesStatus(c.filter, c.status); got != c.want {
			t.Errorf("matchesStatus(%q, %q) = %v", c.filter, c.status, got)
		}
	}
}

func TestKeepUnchanged(t *testing.T) {
	resolvedAt := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	alice := "alice"
	prev := &IssueState{Status: StatusResolved, ResolvedAt: &resolvedAt, Assignee: &alice}

	// Assign-only on a resolved (possibly regressed) issue keeps status and
	// the original resolved_at.
	bob := "bob"
	st := &IssueState{Assignee: &bob}
	keepUnchanged(st, prev)
	if st.Status != StatusResolved || st.ResolvedAt == nil || !st.ResolvedAt.Equal(resolvedAt) || *st.Assignee != "bob" {
		t.Fatalf("assign-only: %+v", st)
	}

	// Status-only keeps the assignee; resolved_at is left for the store to
	// stamp afresh.
	st = &IssueState{Status: StatusIgnored}
	keepUnchanged(st, prev)
	if st.Assignee == nil || *st.Assignee != "alice" || st.ResolvedAt != nil {
		t.Fatalf("status-only: %+v", st)
	}

	// Explicit unassign is kept as empty.
	empty := ""
	st = &IssueState{Status: StatusUnresolved, Assignee: &empty}
	keepUnchanged(st, prev)
	if *st.Assignee != "" {
		t.Fatalf("unassign: %+v", st)
	}

	// Assign-only on an untracked issue starts it unresolved.
	st = &IssueState{Assignee: &bob}
	keepUnchanged(st, nil)
	if st.Status != StatusUnresolved {
		t.Fatalf("untracked: %+v", st)
	}
}
