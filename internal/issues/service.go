package issues

import (
	"context"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/jmoiron/sqlx"
)

// Derived status returned to callers. "regressed" is computed, not stored.
const StatusRegressed = "regressed"

// Issue is an issue group with its triage state overlaid.
type Issue struct {
	Fingerprint    string
	Title          string
	Signature      string
	Category       string
	Status         string
	Count          int64
	FirstSeen      time.Time
	LastSeen       time.Time
	Provider       string
	Model          string
	SampleTraceIDs []string
	Assignee       *string
	ResolvedAt     *time.Time
	SnoozeUntil    *time.Time
	Spark          []int32
}

// IssueDetail bundles an issue with its occurrences and trend.
type IssueDetail struct {
	Issue       Issue
	Occurrences []Occurrence
	Trend       []TrendPoint
	LatestEvent *EventDetail
	Breadcrumbs []SpanCrumb
	Tags        []TagDistribution
	Users       int64
	Sessions    int64
	Activity    []IssueActivity
	// Interval is the trend bucket size used: minute, hour or day.
	Interval string
}

// StatusCounts is how many issue groups in the window are in each status.
// The buckets are exclusive: a regressed issue is counted under Regressed
// only, even though the "unresolved" filter also returns it.
type StatusCounts struct {
	Unresolved int
	Regressed  int
	Resolved   int
	Ignored    int
}

// ListResult is one page of issues plus the totals the list needs.
type ListResult struct {
	Issues []Issue
	// Total is the number of issues matching the filter across all pages.
	Total  int
	Counts StatusCounts
	// Truncated reports that the window had more issue groups than one read
	// aggregates (MaxListGroups), so totals and counts are lower bounds.
	Truncated bool
}

// ListParams are the inputs to ListIssues.
type ListParams struct {
	From time.Time
	To   time.Time
	// StatusFilter is "" for all, or unresolved (which includes regressed
	// issues: they are open again), regressed, resolved or ignored.
	StatusFilter string
	Query        string
	Limit        int
	Offset       int
}

// Service composes the trace-store aggregation with the Postgres triage state.
type Service struct {
	ch *CHStore
	pg *PGStore
}

func NewService(conn clickhouse.Conn, db *sqlx.DB) *Service {
	return &Service{ch: NewCHStore(conn), pg: NewPGStore(db)}
}

// deriveStatus overlays triage state onto an aggregation, detecting regressions
// (a resolved issue whose latest occurrence is after it was resolved).
func deriveStatus(st *IssueState, lastSeen time.Time) (status string, assignee *string, resolvedAt, snooze *time.Time) {
	if st == nil {
		return StatusUnresolved, nil, nil, nil
	}
	status = st.Status
	if status == StatusResolved && st.ResolvedAt != nil && lastSeen.After(*st.ResolvedAt) {
		status = StatusRegressed
	}
	return status, st.Assignee, st.ResolvedAt, st.SnoozeUntil
}

func mergeIssue(a IssueAgg, st *IssueState) Issue {
	status, assignee, resolvedAt, snooze := deriveStatus(st, a.LastSeen)
	return Issue{
		Fingerprint:    a.Fingerprint,
		Title:          a.Title,
		Signature:      a.Signature,
		Category:       a.Category,
		Status:         status,
		Count:          a.Count,
		FirstSeen:      a.FirstSeen,
		LastSeen:       a.LastSeen,
		Provider:       a.Provider,
		Model:          a.Model,
		SampleTraceIDs: a.SampleTraceIDs,
		Assignee:       assignee,
		ResolvedAt:     resolvedAt,
		SnoozeUntil:    snooze,
		Spark:          a.Spark,
	}
}

// matchesStatus reports whether an issue belongs under a status filter.
// Unresolved means "needs attention", so it includes regressed issues.
func matchesStatus(filter, status string) bool {
	switch filter {
	case "":
		return true
	case StatusUnresolved:
		return status == StatusUnresolved || status == StatusRegressed
	default:
		return status == filter
	}
}

// ListIssues returns one page of merged issues ranked by count, with the
// filtered total and per-status counts. Triage status lives in Postgres and
// "regressed" is derived, so the status filter cannot run in ClickHouse: the
// service reads every group in the window (up to MaxListGroups), overlays
// state, filters, and only then paginates. Filtering after a ClickHouse LIMIT
// would return short or empty pages and a total that is just the page length.
func (s *Service) ListIssues(ctx context.Context, tenantID string, p ListParams) (*ListResult, error) {
	limit := p.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	offset := p.Offset
	if offset < 0 {
		offset = 0
	}
	aggs, err := s.ch.ListIssues(ctx, tenantID, p.From, p.To, p.Query, MaxListGroups, 0)
	if err != nil {
		return nil, err
	}
	fps := make([]string, 0, len(aggs))
	for _, a := range aggs {
		fps = append(fps, a.Fingerprint)
	}
	states, err := s.pg.GetStates(ctx, tenantID, fps)
	if err != nil {
		return nil, err
	}
	res := pageIssues(aggs, states, p.StatusFilter, limit, offset)

	// First seen over the retention, not the window, for the rows shown.
	if len(res.Issues) > 0 {
		page := make([]string, 0, len(res.Issues))
		for _, iss := range res.Issues {
			page = append(page, iss.Fingerprint)
		}
		if first, err := s.ch.FirstSeen(ctx, tenantID, page, p.To); err == nil {
			for i := range res.Issues {
				if ts, ok := first[res.Issues[i].Fingerprint]; ok && ts.Before(res.Issues[i].FirstSeen) {
					res.Issues[i].FirstSeen = ts
				}
			}
		}
	}
	return res, nil
}

// pageIssues overlays triage state on ranked groups, counts them per status,
// applies the status filter and then the page. Kept pure for testing.
func pageIssues(aggs []IssueAgg, states map[string]IssueState, filter string, limit, offset int) *ListResult {
	res := &ListResult{Issues: []Issue{}, Truncated: len(aggs) >= MaxListGroups}
	matched := make([]Issue, 0, len(aggs))
	for _, a := range aggs {
		var st *IssueState
		if v, ok := states[a.Fingerprint]; ok {
			st = &v
		}
		iss := mergeIssue(a, st)
		switch iss.Status {
		case StatusUnresolved:
			res.Counts.Unresolved++
		case StatusRegressed:
			res.Counts.Regressed++
		case StatusResolved:
			res.Counts.Resolved++
		case StatusIgnored:
			res.Counts.Ignored++
		}
		if matchesStatus(filter, iss.Status) {
			matched = append(matched, iss)
		}
	}
	res.Total = len(matched)
	if offset < len(matched) {
		end := offset + limit
		if end > len(matched) {
			end = len(matched)
		}
		res.Issues = matched[offset:end]
	}
	return res
}

// trendInterval picks the trend bucket for a window when the caller did not:
// minutes up to 6 hours, hours up to 3 days, days beyond. That keeps the
// chart between roughly 24 and 360 points.
func trendInterval(from, to time.Time, requested string) string {
	d := to.Sub(from)
	switch r := strings.ToLower(requested); r {
	case "minute", "hour", "day":
		// A requested bucket is coarsened when it would exceed maxTrendPoints.
		for r != "day" && d/intervalStep(r) > maxTrendPoints {
			if r == "minute" {
				r = "hour"
			} else {
				r = "day"
			}
		}
		return r
	}
	switch {
	case d <= 6*time.Hour:
		return "minute"
	case d <= 72*time.Hour:
		return "hour"
	default:
		return "day"
	}
}

func intervalStep(interval string) time.Duration {
	switch interval {
	case "minute":
		return time.Minute
	case "day":
		return 24 * time.Hour
	default:
		return time.Hour
	}
}

// maxTrendPoints caps the detail trend; a finer requested bucket is coarsened.
const maxTrendPoints = 750

// MaxWindow is the longest window the issue reads accept: the raw span
// retention plus a day of slack.
const MaxWindow = 31 * 24 * time.Hour

// zeroFillTrend returns one point per bucket of [from, to), with buckets that
// had no occurrence at 0. Occurrence counts are count-like: an empty bucket
// is a real zero, and drawing only the buckets that had events would join
// distant spikes into a misleading line. Buckets align to UTC like ClickHouse
// toStartOfMinute/Hour/Day.
func zeroFillTrend(points []TrendPoint, from, to time.Time, interval string) []TrendPoint {
	step := intervalStep(interval)
	if !to.After(from) {
		return []TrendPoint{}
	}
	counts := make(map[int64]int64, len(points))
	for _, p := range points {
		counts[p.Timestamp.UTC().Truncate(step).Unix()] += p.Count
	}
	start := from.UTC().Truncate(step)
	out := make([]TrendPoint, 0, int(to.Sub(start)/step)+1)
	for t := start; t.Before(to); t = t.Add(step) {
		out = append(out, TrendPoint{Timestamp: t, Count: counts[t.Unix()]})
	}
	return out
}

// GetIssue returns one issue with occurrences and trend.
func (s *Service) GetIssue(ctx context.Context, tenantID, fingerprint string, from, to time.Time, interval string) (*IssueDetail, error) {
	agg, err := s.ch.GetIssue(ctx, tenantID, fingerprint, from, to)
	if err != nil {
		return nil, err
	}
	st, err := s.pg.GetState(ctx, tenantID, fingerprint)
	if err != nil {
		return nil, err
	}
	var iss Issue
	if agg != nil {
		iss = mergeIssue(*agg, st)
	} else if st != nil {
		// Aged out of the window but still tracked: surface the stored state.
		status, assignee, resolvedAt, snooze := deriveStatus(st, time.Time{})
		iss = Issue{Fingerprint: fingerprint, Title: st.Title, Signature: st.Signature,
			Status: status, Assignee: assignee, ResolvedAt: resolvedAt, SnoozeUntil: snooze}
	} else {
		iss = Issue{Fingerprint: fingerprint, Status: StatusUnresolved}
	}

	occ, err := s.ch.Occurrences(ctx, tenantID, fingerprint, from, to, 50)
	if err != nil {
		return nil, err
	}
	interval = trendInterval(from, to, interval)
	trend, err := s.ch.Trend(ctx, tenantID, fingerprint, from, to, interval)
	if err != nil {
		return nil, err
	}
	trend = zeroFillTrend(trend, from, to, interval)

	detail := &IssueDetail{Issue: iss, Occurrences: occ, Trend: trend, Interval: interval}
	if agg != nil {
		if first, e := s.ch.FirstSeen(ctx, tenantID, []string{fingerprint}, to); e == nil {
			if ts, ok := first[fingerprint]; ok && ts.Before(detail.Issue.FirstSeen) {
				detail.Issue.FirstSeen = ts
			}
		}
	}

	// Event-centric enrichment. These power the highlights / breadcrumbs /
	// tags / users panels; a failure in any one shouldn't sink the whole
	// detail, so they degrade gracefully rather than erroring the request.
	if ev, e := s.ch.LatestEvent(ctx, tenantID, fingerprint, from, to); e == nil && ev != nil {
		detail.LatestEvent = ev
		if crumbs, e2 := s.ch.Breadcrumbs(ctx, tenantID, ev.TraceID); e2 == nil {
			detail.Breadcrumbs = crumbs
		}
	}
	if tags, e := s.ch.TagDistributions(ctx, tenantID, fingerprint, from, to); e == nil {
		detail.Tags = tags
	}
	if users, sessions, e := s.ch.AffectedUsers(ctx, tenantID, fingerprint, from, to); e == nil {
		detail.Users, detail.Sessions = users, sessions
	}
	if acts, e := s.pg.ListActivity(ctx, tenantID, fingerprint, 50); e == nil {
		detail.Activity = acts
	}

	return detail, nil
}

// UpdateStatus persists a triage change and returns the issue as currently seen
// over the last 7 days (so the UI reflects fresh counts after the change).
func (s *Service) UpdateStatus(ctx context.Context, tenantID, actor string, st *IssueState) (*Issue, error) {
	st.TenantID = tenantID

	// Capture the prior state so we can record what actually changed. A read
	// error must stop the update: treating it as "no prior state" would turn
	// an assign-only change into a reopen that clears resolved_at.
	prev, err := s.pg.GetState(ctx, tenantID, st.Fingerprint)
	if err != nil {
		return nil, err
	}
	fromStatus := StatusUnresolved
	var prevAssignee *string
	if prev != nil {
		fromStatus = prev.Status
		prevAssignee = prev.Assignee
	}

	statusSent := st.Status != ""
	keepUnchanged(st, prev)

	if err := s.pg.UpsertState(ctx, st); err != nil {
		return nil, err
	}

	// Triage history: log a status transition and/or an (un)assignment.
	if actor == "" {
		actor = "system"
	}
	// Log a transition, and also a resolve of an already resolved issue: that
	// is resolving a regression again, which moves resolved_at.
	if st.Status != fromStatus || (statusSent && st.Status == StatusResolved) {
		action := st.Status
		if st.Status == StatusUnresolved {
			action = "reopened"
		}
		_ = s.pg.InsertActivity(ctx, tenantID, st.Fingerprint, IssueActivity{
			Actor: actor, Action: action, FromStatus: fromStatus, ToStatus: st.Status,
		})
	}
	if !sameStr(prevAssignee, st.Assignee) {
		action, note := "assigned", ""
		if st.Assignee == nil || *st.Assignee == "" {
			action = "unassigned"
		} else {
			note = *st.Assignee
		}
		_ = s.pg.InsertActivity(ctx, tenantID, st.Fingerprint, IssueActivity{
			Actor: actor, Action: action, Note: note,
		})
	}
	to := time.Now().UTC()
	from := to.AddDate(0, 0, -7)
	agg, err := s.ch.GetIssue(ctx, tenantID, st.Fingerprint, from, to)
	if err != nil {
		return nil, err
	}
	stored, err := s.pg.GetState(ctx, tenantID, st.Fingerprint)
	if err != nil {
		return nil, err
	}
	var iss Issue
	if agg != nil {
		iss = mergeIssue(*agg, stored)
	} else {
		status, assignee, resolvedAt, snooze := deriveStatus(stored, time.Time{})
		iss = Issue{Fingerprint: st.Fingerprint, Title: st.Title, Signature: st.Signature,
			Status: status, Assignee: assignee, ResolvedAt: resolvedAt, SnoozeUntil: snooze}
	}
	return &iss, nil
}

// keepUnchanged fills the fields an update leaves out from the stored state.
// A nil assignee means "not changing it" (status-only updates omit it); an
// explicit empty string means unassign, so a resolve or ignore does not drop
// ownership. An empty status means "not changing it" (assignment-only
// updates): the stored status is kept and, crucially, so is its resolved_at,
// because re-stamping it would hide a regression (regressed is derived from
// resolved_at).
func keepUnchanged(st, prev *IssueState) {
	if prev == nil {
		if st.Status == "" {
			st.Status = StatusUnresolved
		}
		return
	}
	if st.Assignee == nil {
		st.Assignee = prev.Assignee
	}
	if st.Status == "" {
		st.Status = prev.Status
		st.ResolvedAt = prev.ResolvedAt
		if st.SnoozeUntil == nil {
			st.SnoozeUntil = prev.SnoozeUntil
		}
	}
}

// sameStr reports whether two optional strings are equal (nil == nil, nil != "").
func sameStr(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
