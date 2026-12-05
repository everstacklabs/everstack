package issues

import (
	"fmt"
	"testing"
	"time"
)

// statusPage runs pageIssues with a status filter only, over a window far from
// the retention edge, without users.
func statusPage(t *testing.T, aggs []IssueAgg, states map[string]IssueState, status string, limit, offset int) *ListResult {
	t.Helper()
	t0 := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	r, err := pageIssues(aggs, states, ListParams{StatusFilter: status, From: t0, To: t0.Add(6 * time.Hour)},
		t0.Add(-Retention+7*24*time.Hour), limit, offset, nil)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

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

	all := statusPage(t, aggs, states, "", 100, 0)
	if all.Total != 10 || len(all.Issues) != 10 {
		t.Fatalf("all: total %d, page %d", all.Total, len(all.Issues))
	}
	want := StatusCounts{Unresolved: 3, Regressed: 4, Resolved: 1, Ignored: 2}
	if all.Counts != want {
		t.Fatalf("counts %+v, want %+v", all.Counts, want)
	}

	// Unresolved includes regressed: 7 issues. A page of 3 from offset 3
	// must hold the 4th to 6th of them, not a slice of the unfiltered list.
	page := statusPage(t, aggs, states, StatusUnresolved, 3, 3)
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

	if r := statusPage(t, aggs, states, StatusRegressed, 100, 0); r.Total != 4 {
		t.Fatalf("regressed total %d, want 4", r.Total)
	}
	if r := statusPage(t, aggs, states, StatusIgnored, 1, 5); r.Total != 2 || len(r.Issues) != 0 {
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

func TestIsSpiking(t *testing.T) {
	for _, c := range []struct {
		count, prev               int64
		isNew, complete, knowable bool
		want                      bool
	}{
		{30, 10, false, true, true, true},   // exactly 3x
		{29, 10, false, true, true, false},  // under 3x
		{9, 0, false, true, true, false},    // under the floor
		{10, 0, false, true, true, true},    // from nothing, not new
		{10, 0, true, true, true, false},    // new: nothing to spike from
		{100, 1, false, false, true, false}, // previous window cut by retention
		// Near the retention edge "new" is unknowable: from nothing is not
		// a spike, it may be a new issue. A ratio still is.
		{10, 0, false, true, false, false},
		{30, 10, false, true, false, true},
	} {
		if got := isSpiking(c.count, c.prev, c.isNew, c.complete, c.knowable); got != c.want {
			t.Errorf("isSpiking(%+v) = %v", c, got)
		}
	}
}

func TestRetentionEdge(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	retention := now.Add(-Retention)
	// A "last 30 days" window from a client 5 s ahead of the server starts
	// just after the retention start: new is still not knowable.
	from := now.Add(5 * time.Second).Add(-Retention)
	if NewIsKnowable(from, retention) {
		t.Fatal("30d window from a skewed client: new must not be knowable")
	}
	if isNewIssue(from.Add(time.Minute), from, retention) {
		t.Fatal("30d window: no issue is new")
	}
	if !NewIsKnowable(now.Add(-14*24*time.Hour), retention) {
		t.Fatal("14d window: new is knowable")
	}
	// A 15-day window from a client 5 s behind: the previous window starts
	// a few seconds before the retention start and still counts as complete.
	to := now.Add(-5 * time.Second)
	if !PreviousWindowComplete(to.Add(-15*24*time.Hour), to, retention) {
		t.Fatal("15d window, skewed client: previous window is complete")
	}
	if PreviousWindowComplete(now.Add(-16*24*time.Hour), now, retention) {
		t.Fatal("16d window: previous window is cut by the retention")
	}
}

func TestPageIssues_SignalsFiltersAndSummary(t *testing.T) {
	t0 := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	from, to := t0, t0.Add(24*time.Hour)
	retention := t0.Add(-20 * 24 * time.Hour)
	alice := "Alice@example.com"
	aggs := []IssueAgg{
		// spiking: 40 vs 10, first seen long before.
		{Fingerprint: "spike", Count: 40, PreviousCount: 10, FirstSeen: t0.Add(-5 * 24 * time.Hour), LastSeen: t0.Add(time.Hour),
			Category: "rate_limit", Providers: []string{"openai"}, Environments: []string{"prod"}},
		// new: first seen inside the window.
		{Fingerprint: "new", Count: 12, FirstSeen: t0.Add(2 * time.Hour), LastSeen: t0.Add(3 * time.Hour),
			Category: "provider_5xx", Providers: []string{"anthropic", "openai"}, Environments: []string{"staging"}},
		// steady, assigned, most users.
		{Fingerprint: "steady", Count: 5, PreviousCount: 5, FirstSeen: t0.Add(-3 * 24 * time.Hour), LastSeen: t0.Add(20 * time.Hour),
			Category: "timeout", Providers: []string{"groq"}, Environments: []string{"prod"}},
		// ignored.
		{Fingerprint: "ignored", Count: 3, FirstSeen: t0.Add(-3 * 24 * time.Hour), LastSeen: t0.Add(time.Hour), Category: "other"},
	}
	states := map[string]IssueState{
		"steady":  {Status: StatusUnresolved, Assignee: &alice},
		"ignored": {Status: StatusIgnored},
	}
	var asked []string
	users := func(summarised []string) (usersResult, error) {
		asked = summarised
		return usersResult{perGroup: map[string]int64{"spike": 2, "new": 1, "steady": 7, "ignored": 9}, total: 9}, nil
	}
	run := func(p ListParams, limit, offset int) *ListResult {
		t.Helper()
		p.From, p.To = from, to
		r, err := pageIssues(aggs, states, p, retention, limit, offset, users)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	fps := func(r *ListResult) string {
		out := []string{}
		for _, iss := range r.Issues {
			out = append(out, iss.Fingerprint)
		}
		return fmt.Sprint(out)
	}

	all := run(ListParams{StatusFilter: StatusUnresolved}, 100, 0)
	if got := fps(all); got != "[spike new steady]" {
		t.Fatalf("events order %s", got)
	}
	if !all.Issues[0].IsSpiking || all.Issues[0].IsNew || !all.Issues[1].IsNew || all.Issues[1].IsSpiking || all.Issues[2].IsSpiking {
		t.Fatalf("signals %+v", all.Issues)
	}
	if all.Summary != (Summary{New: 1, Spiking: 1, UsersAffected: 9}) {
		t.Fatalf("summary %+v", all.Summary)
	}
	if fmt.Sprint(asked) != "[spike new steady]" {
		t.Fatalf("users asked for %v, want the summarised (unresolved) groups", asked)
	}
	if fmt.Sprint(all.Environments) != "[prod staging]" || fmt.Sprint(all.Providers) != "[anthropic groq openai]" {
		t.Fatalf("options envs %v providers %v", all.Environments, all.Providers)
	}
	if !all.PreviousWindowComplete {
		t.Fatal("previous window is inside retention")
	}

	// The users sort orders every matched group before paging: page 1 of 1
	// row is the group with the most users, not the first by events.
	if r := run(ListParams{StatusFilter: StatusUnresolved, Sort: SortUsers}, 1, 0); fps(r) != "[steady]" || r.Issues[0].Users != 7 || r.Total != 3 {
		t.Fatalf("users sort page 1 %s total %d", fps(r), r.Total)
	}
	if r := run(ListParams{StatusFilter: StatusUnresolved, Sort: SortRecent}, 100, 0); fps(r) != "[steady new spike]" {
		t.Fatalf("recent %s", fps(r))
	}
	if r := run(ListParams{StatusFilter: StatusUnresolved, Sort: SortNewest}, 100, 0); fps(r) != "[new steady spike]" {
		t.Fatalf("newest %s", fps(r))
	}

	// Signal toggles filter the list but not the summary; status counts
	// follow them.
	r := run(ListParams{StatusFilter: StatusUnresolved, OnlySpiking: true}, 100, 0)
	if fps(r) != "[spike]" || r.Summary.New != 1 || r.Summary.Spiking != 1 || r.Counts.Unresolved != 1 {
		t.Fatalf("only spiking %s summary %+v counts %+v", fps(r), r.Summary, r.Counts)
	}
	if r := run(ListParams{StatusFilter: StatusUnresolved, OnlyNew: true}, 100, 0); fps(r) != "[new]" {
		t.Fatalf("only new %s", fps(r))
	}

	// Dimension filters: any-of, case-insensitive; status counts follow.
	if r := run(ListParams{Providers: []string{"OpenAI"}}, 100, 0); fps(r) != "[spike new]" || r.Counts.Unresolved != 2 {
		t.Fatalf("provider %s counts %+v", fps(r), r.Counts)
	}
	if r := run(ListParams{Environments: []string{"prod"}}, 100, 0); fps(r) != "[spike steady]" {
		t.Fatalf("environment %s", fps(r))
	}
	if r := run(ListParams{Categories: []string{"timeout", "other"}}, 100, 0); fps(r) != "[steady ignored]" || r.Counts.Ignored != 1 {
		t.Fatalf("categories %s counts %+v", fps(r), r.Counts)
	}
	if r := run(ListParams{Assignee: "alice@EXAMPLE.com"}, 100, 0); fps(r) != "[steady]" {
		t.Fatalf("assignee %s", fps(r))
	}
	if r := run(ListParams{Assignee: AssigneeUnassigned, StatusFilter: StatusUnresolved}, 100, 0); fps(r) != "[spike new]" {
		t.Fatalf("unassigned %s", fps(r))
	}

	// A window cut by the retention: no spikes, and the response says so.
	cut := ListParams{StatusFilter: StatusUnresolved, From: retention.Add(time.Hour), To: retention.Add(25 * time.Hour)}
	rc, err := pageIssues(aggs, states, cut, retention, 100, 0, users)
	if err != nil {
		t.Fatal(err)
	}
	if rc.PreviousWindowComplete || rc.Summary.Spiking != 0 {
		t.Fatalf("cut window: complete %v spiking %d", rc.PreviousWindowComplete, rc.Summary.Spiking)
	}
}

func TestPageIssues_UsersReads(t *testing.T) {
	t0 := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	retention := t0.Add(-20 * 24 * time.Hour)
	var aggs []IssueAgg
	for i := 0; i < 5; i++ {
		aggs = append(aggs, IssueAgg{Fingerprint: fmt.Sprintf("fp%d", i), Count: int64(50 - i), FirstSeen: t0.Add(-48 * time.Hour), LastSeen: t0})
	}
	perGroup := map[string]int64{"fp0": 1, "fp1": 2, "fp2": 3, "fp3": 9, "fp4": 4}
	var got []string
	reader := func(summarised []string) (usersResult, error) {
		got = summarised
		return usersResult{perGroup: perGroup, total: 12}, nil
	}
	p := ListParams{From: t0, To: t0.Add(24 * time.Hour)}

	// Every sort reads all summarised groups, so the total is the full one
	// on any page.
	r, err := pageIssues(aggs, nil, p, retention, 2, 2, reader)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(got) != "[fp0 fp1 fp2 fp3 fp4]" || r.Summary.UsersAffected != 12 || r.Issues[1].Users != 9 {
		t.Fatalf("events order: read %v total %d rows %+v", got, r.Summary.UsersAffected, r.Issues)
	}
	// Users order: sorted before paging.
	p.Sort = SortUsers
	r, err = pageIssues(aggs, nil, p, retention, 1, 0, reader)
	if err != nil {
		t.Fatal(err)
	}
	if r.Issues[0].Fingerprint != "fp3" || r.Summary.UsersAffected != 12 {
		t.Fatalf("users order: first %s total %d", r.Issues[0].Fingerprint, r.Summary.UsersAffected)
	}
	// A failed read degrades: the list still answers, in events order, with
	// users flagged unavailable.
	failing := func(_ []string) (usersResult, error) { return usersResult{}, fmt.Errorf("clickhouse down") }
	r, err = pageIssues(aggs, nil, p, retention, 2, 0, failing)
	if err != nil {
		t.Fatal(err)
	}
	if !r.UsersUnavailable || r.Total != 5 || r.Issues[0].Fingerprint != "fp0" || r.Issues[0].Users != 0 || r.Summary.UsersAffected != 0 {
		t.Fatalf("failed read: %+v", r)
	}
}

func TestUsersCache(t *testing.T) {
	t0 := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	q := UsersQuery{From: t0, To: t0.Add(time.Hour)}
	c := newUsersCache(2, time.Minute)
	r := usersResult{total: 3}
	k := usersCacheKey("t1", q, []string{"b", "a"})
	c.put(k, r, t0)
	if got, ok := c.get(usersCacheKey("t1", q, []string{"a", "b"}), t0.Add(30*time.Second)); !ok || got.total != 3 {
		t.Fatal("same tenant, window and groups (any order) must hit")
	}
	for name, key := range map[string]string{
		"other tenant": usersCacheKey("t2", q, []string{"a", "b"}),
		"other groups": usersCacheKey("t1", q, []string{"a"}),
		"other window": usersCacheKey("t1", UsersQuery{From: t0, To: t0.Add(2 * time.Hour)}, []string{"a", "b"}),
		"sdk only":     usersCacheKey("t1", UsersQuery{From: q.From, To: q.To, SDKOnly: true}, []string{"a", "b"}),
		"search":       usersCacheKey("t1", UsersQuery{From: q.From, To: q.To, Query: "x"}, []string{"a", "b"}),
	} {
		if _, ok := c.get(key, t0); ok {
			t.Errorf("%s must miss", name)
		}
	}
	if _, ok := c.get(k, t0.Add(time.Minute)); ok {
		t.Fatal("an entry a minute old must miss")
	}
	// Bounded: a third entry evicts the oldest.
	c.put("k1", r, t0)
	c.put("k2", r, t0.Add(time.Second))
	c.put("k3", r, t0.Add(2*time.Second))
	if len(c.entries) != 2 {
		t.Fatalf("size %d, want 2", len(c.entries))
	}
	if _, ok := c.get("k1", t0.Add(3*time.Second)); ok {
		t.Fatal("the oldest entry must be evicted")
	}
}

func TestPageIssues_LabelFilter(t *testing.T) {
	t0 := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	var aggs []IssueAgg
	for i := 0; i < 6; i++ {
		agg := IssueAgg{Fingerprint: fmt.Sprintf("fp%d", i), Count: int64(100 - i), LastSeen: t0.Add(time.Hour)}
		switch i % 3 {
		case 0:
			agg.Labels = []string{"checkout", "p1"}
		case 1:
			agg.Labels = []string{"p2"}
		}
		aggs = append(aggs, agg)
	}
	states := map[string]IssueState{"fp3": {Status: StatusIgnored}}
	run := func(labels []string, limit int) *ListResult {
		t.Helper()
		r, err := pageIssues(aggs, states, ListParams{From: t0, To: t0.Add(6 * time.Hour), Labels: labels},
			t0.Add(-Retention+7*24*time.Hour), limit, 0, nil)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	// Any of: p1 or p2 matches four groups, filtered before paging so a page
	// of 2 still reports the total and the status counts.
	r := run([]string{"p1", "P2"}, 2)
	if r.Total != 4 || len(r.Issues) != 2 || r.Issues[0].Fingerprint != "fp0" || r.Issues[1].Fingerprint != "fp1" {
		t.Fatalf("total %d page %+v", r.Total, r.Issues)
	}
	if r.Counts.Unresolved != 3 || r.Counts.Ignored != 1 {
		t.Fatalf("counts %+v", r.Counts)
	}
	if fmt.Sprint(r.Issues[0].Labels) != "[checkout p1]" {
		t.Fatalf("labels carried %v", r.Issues[0].Labels)
	}
	if r := run([]string{"nope"}, 10); r.Total != 0 {
		t.Fatalf("unknown label matched %d", r.Total)
	}
	if r := run(nil, 10); r.Total != 6 {
		t.Fatalf("no filter %d", r.Total)
	}
}
