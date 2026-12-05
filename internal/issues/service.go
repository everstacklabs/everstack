package issues

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/jmoiron/sqlx"
)

// Derived status returned to callers. "regressed" is computed, not stored.
const StatusRegressed = "regressed"

// Issue is an issue group with its triage state overlaid.
type Issue struct {
	Diagnosis                                        *Diagnosis
	HTTPStatus, ErrorType, Retryable                 string
	UniqueStatuses, UniqueErrorTypes, UniqueMessages uint64
	Fingerprint                                      string
	Title                                            string
	Signature                                        string
	Category                                         string
	Status                                           string
	Count                                            int64
	FirstSeen                                        time.Time
	LastSeen                                         time.Time
	Provider                                         string
	Model                                            string
	SampleTraceIDs                                   []string
	Assignee                                         *string
	ResolvedAt                                       *time.Time
	SnoozeUntil                                      *time.Time
	Spark                                            []int32
	// PreviousCount is the count in the previous window of equal length (0
	// when that window is not fully inside the retention).
	PreviousCount int64
	IsNew         bool
	IsSpiking     bool
	// Users is exact distinct end users; set for page rows only.
	Users        int64
	Providers    []string
	Environments []string
	// Where is a span (or SDK observation) name the issue failed in.
	Where string
	// Labels are the workspace labels on the issue, sorted.
	Labels []string
	// GitHub is the issue's primary GitHub link (PrimaryGitHubLinks), or nil.
	GitHub *GitHubLink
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
	// Activity is the legacy triage history: status changes and assignments,
	// newest first, at most 50.
	Activity []IssueActivity
	// Timeline merges activity, comments and derived events, newest first,
	// at most MaxTimeline; TimelineHasMore says entries were left out.
	Timeline        []TimelineEntry
	TimelineHasMore bool
	// Stacktrace is the latest event's stack trace, scrubbed.
	Stacktrace string
	// Interval is the trend bucket size used: minute, hour or day.
	Interval string
	// PreviousWindowComplete: see ListResult.
	PreviousWindowComplete bool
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
	// Summary covers every group matching the filters except OnlyNew and
	// OnlySpiking.
	Summary Summary
	// Environments and Providers are the values seen in the window, ignoring
	// the dimension filters (category, provider, environment, assignee).
	Environments []string
	Providers    []string
	// PreviousWindowComplete reports that the previous window lies fully
	// inside the retention, so previous counts and spikes mean something.
	PreviousWindowComplete bool
	// UsersUnavailable: users were not read (the read failed, or an SDK-only
	// list not sorted by users), so every users figure is 0.
	UsersUnavailable bool
}

// Summary is the list's summary strip.
type Summary struct {
	New     int
	Spiking int
	// UsersAffected is distinct end users across all failing traces of the
	// summarised groups.
	UsersAffected int64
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
	// Sort is one of the Sort* constants; empty means SortEvents.
	Sort string
	// Categories, Providers and Environments match any of their values; an
	// empty list matches everything.
	Categories   []string
	Providers    []string
	Environments []string
	// Assignee is an email, AssigneeUnassigned, or "" for anyone.
	Assignee    string
	OnlyNew     bool
	OnlySpiking bool
	// SDKOnly: see AggQuery.SDKOnly.
	SDKOnly bool
	// Labels match any of their values (normalized lowercase); empty matches
	// everything.
	Labels []string
}

// AssigneeUnassigned is the assignee filter value for issues with nobody
// assigned.
const AssigneeUnassigned = "unassigned"

// Spike thresholds: a spike is at least spikeMinCount events in the window
// and at least spikeRatio times the previous window.
const (
	spikeMinCount = 10
	spikeRatio    = 3
)

// isSpiking is the one spike rule. The previous window must be fully inside
// the retention; a previous count of 0 is a spike only for an issue that is
// not new (a new issue has nothing to spike from).
//
// newKnowable is NewIsKnowable for the window: a previous count of 0 only
// counts as a spike when "not new" is known, not merely unknowable at the
// retention edge.
func isSpiking(count, previous int64, isNew, previousComplete, newKnowable bool) bool {
	if !previousComplete || count < spikeMinCount {
		return false
	}
	if previous == 0 {
		return newKnowable && !isNew
	}
	return count >= spikeRatio*previous
}

// isNewIssue reports whether an issue was first seen inside the window. It is
// unknowable, and so false, when the window starts at or before the retention
// start.
func isNewIssue(firstSeen, from, retentionStart time.Time) bool {
	return NewIsKnowable(from, retentionStart) && !firstSeen.IsZero() && !firstSeen.Before(from)
}

// windowSignals fills IsNew and IsSpiking for an issue read over a window.
func windowSignals(iss *Issue, from, to, retentionStart time.Time) {
	iss.IsNew = isNewIssue(iss.FirstSeen, from, retentionStart)
	iss.IsSpiking = isSpiking(iss.Count, iss.PreviousCount, iss.IsNew,
		PreviousWindowComplete(from, to, retentionStart), NewIsKnowable(from, retentionStart))
}

// Service composes the trace-store aggregation with the Postgres triage state.
type Service struct {
	explain        explainState
	explainStore   explanationStore
	providerSource ProviderSource
	catalog        ModelCatalog
	ch             *CHStore
	pg             *PGStore
	now            func() time.Time
	users          *usersCache
	// names resolves user ids to displays for the timeline; nil names
	// nobody (timelines then read "A teammate").
	names DisplayResolver
}

func NewService(conn clickhouse.Conn, db *sqlx.DB) *Service {
	ch := NewCHStore(conn)
	return &Service{explainStore: ch, ch: ch, pg: NewPGStore(db), now: time.Now, users: newUsersCache(usersCacheSize, usersCacheTTL)}
}

// WithDisplayResolver sets how the timeline names people.
func (s *Service) WithDisplayResolver(r DisplayResolver) *Service {
	s.names = r
	return s
}

// WithModelCatalog supplies the variant-aware model resolver for diagnoses.
func (s *Service) WithModelCatalog(cat ModelCatalog) *Service {
	s.catalog = cat
	return s
}

// retentionStart is the oldest instant the trace store still holds.
func (s *Service) retentionStart() time.Time {
	return s.now().UTC().Add(-Retention)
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
		HTTPStatus: a.HTTPStatus, ErrorType: a.ErrorType, Retryable: a.Retryable,
		UniqueStatuses: a.UniqueStatuses, UniqueErrorTypes: a.UniqueErrorTypes, UniqueMessages: a.UniqueMessages,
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
		PreviousCount:  a.PreviousCount,
		Providers:      a.Providers,
		Environments:   a.Environments,
		Where:          a.Where,
		Labels:         a.Labels,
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

// ListIssues returns one page of merged issues in the requested order, with
// the filtered total, per-status counts and the summary strip. Triage status
// and the assignee live in Postgres and "regressed" is derived, so filters
// cannot all run in ClickHouse: the service reads every group in the window
// (up to MaxListGroups, ordered by the requested sort so the cap keeps the
// right ones), overlays state, filters, and only then paginates. Filtering
// after a ClickHouse LIMIT would return short or empty pages and a total that
// is just the page length.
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
	retention := s.retentionStart()
	aggs, err := s.ch.ListIssues(ctx, tenantID, AggQuery{
		From: p.From, To: p.To, RetentionStart: retention,
		Query: p.Query, Sort: p.Sort, SDKOnly: p.SDKOnly, Limit: MaxListGroups,
	})
	if err != nil {
		return nil, err
	}
	s.registryFirstSeen(ctx, tenantID, aggs, p.SDKOnly)
	fps := make([]string, 0, len(aggs))
	for _, a := range aggs {
		fps = append(fps, a.Fingerprint)
	}
	states, err := s.pg.GetStates(ctx, tenantID, fps)
	if err != nil {
		return nil, err
	}
	labels, err := s.pg.GetLabels(ctx, tenantID, fps)
	if err != nil {
		return nil, err
	}
	for i := range aggs {
		aggs[i].Labels = labels[aggs[i].Fingerprint]
	}
	// Users are a second scan over every span in the window. They are read
	// for every summarised group whatever the sort (counting just a page
	// measured no cheaper: the span scan dominates), and cached, so page
	// changes, other sorts and refetches reuse one read. SDK-only lists (the
	// Connect SDK sheet's poll) skip the read unless sorted by users.
	if p.SDKOnly && p.Sort != SortUsers {
		res, err := pageIssues(aggs, states, p, retention, limit, offset, nil)
		if err == nil {
			res.UsersUnavailable = true
			s.attachGitHub(ctx, tenantID, res.Issues)
		}
		s.diagnoseList(res)
		return res, err
	}
	uq := UsersQuery{From: p.From, To: p.To, Query: p.Query, SDKOnly: p.SDKOnly}
	res, err := pageIssues(aggs, states, p, retention, limit, offset,
		func(summarised []string) (usersResult, error) {
			return s.readUsers(ctx, tenantID, uq, summarised)
		})
	if err == nil {
		s.attachGitHub(ctx, tenantID, res.Issues)
	}
	s.diagnoseList(res)
	return res, err
}

// attachGitHub sets each page row's primary GitHub link, as stored. A failed
// read leaves the rows without one rather than failing the list.
func (s *Service) attachGitHub(ctx context.Context, tenantID string, issues []Issue) {
	if len(issues) == 0 {
		return
	}
	fps := make([]string, 0, len(issues))
	for _, iss := range issues {
		fps = append(fps, iss.Fingerprint)
	}
	links, err := s.pg.PrimaryGitHubLinks(ctx, tenantID, fps)
	if err != nil {
		logger.WithFields("error", err.Error()).Warn("issues: GitHub links could not be read; listing without them")
		return
	}
	for i := range issues {
		if l, ok := links[issues[i].Fingerprint]; ok {
			issues[i].GitHub = &l
		}
	}
}

// usersResult is a users read: exact users per group, and distinct users
// across all the groups read.
type usersResult struct {
	perGroup map[string]int64
	total    int64
}

// usersReader reads users for the summarised groups.
type usersReader func(summarised []string) (usersResult, error)

// readUsers serves a users read from the cache, or reads ClickHouse. A read
// is cached under the exact set of summarised groups, so a page change,
// another sort or a refetch over the same groups reuses it, while a triage
// change that moves a group in or out of the set misses.
func (s *Service) readUsers(ctx context.Context, tenantID string, q UsersQuery, summarised []string) (usersResult, error) {
	key := usersCacheKey(tenantID, q, summarised)
	if r, ok := s.users.get(key, s.now()); ok {
		return r, nil
	}
	perGroup, total, err := s.ch.GroupUsers(ctx, tenantID, q, summarised)
	if err != nil {
		logger.WithFields("error", err.Error(), "groups", len(summarised)).Warn("issues: users read failed; listing without users")
		return usersResult{}, err
	}
	r := usersResult{perGroup: perGroup, total: total}
	s.users.put(key, r, s.now())
	return r, nil
}

// sortByUsers orders issues by users, then events, keeping the incoming
// order for ties.
func sortByUsers(issues []Issue) {
	sort.SliceStable(issues, func(i, j int) bool {
		if issues[i].Users != issues[j].Users {
			return issues[i].Users > issues[j].Users
		}
		return issues[i].Count > issues[j].Count
	})
}

// sortIssues orders merged issues like the ClickHouse read does, so the
// order does not depend on the store. SortUsers ranks by events here; the
// users order is applied once users are counted.
func sortIssues(issues []Issue, by string) {
	less := func(a, b Issue) int {
		if a.Count != b.Count {
			if a.Count > b.Count {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Fingerprint, b.Fingerprint)
	}
	byTime := func(get func(Issue) time.Time) func(a, b Issue) int {
		return func(a, b Issue) int {
			ta, tb := get(a), get(b)
			if !ta.Equal(tb) {
				if ta.After(tb) {
					return -1
				}
				return 1
			}
			return less(a, b)
		}
	}
	cmp := less
	switch by {
	case SortNewest:
		cmp = byTime(func(i Issue) time.Time { return i.FirstSeen })
	case SortRecent:
		cmp = byTime(func(i Issue) time.Time { return i.LastSeen })
	}
	sort.SliceStable(issues, func(i, j int) bool { return cmp(issues[i], issues[j]) < 0 })
}

// matchesDimensions applies the category, provider, environment, label and
// assignee filters.
func matchesDimensions(iss Issue, p ListParams) bool {
	if len(p.Categories) > 0 && !containsFold(p.Categories, iss.Category) {
		return false
	}
	if len(p.Providers) > 0 && !anyFold(p.Providers, iss.Providers) {
		return false
	}
	if len(p.Environments) > 0 && !anyFold(p.Environments, iss.Environments) {
		return false
	}
	if len(p.Labels) > 0 && !anyFold(p.Labels, iss.Labels) {
		return false
	}
	switch p.Assignee {
	case "":
	case AssigneeUnassigned:
		if iss.Assignee != nil && *iss.Assignee != "" {
			return false
		}
	default:
		if iss.Assignee == nil || !strings.EqualFold(strings.TrimSpace(*iss.Assignee), strings.TrimSpace(p.Assignee)) {
			return false
		}
	}
	return true
}

func matchesSignals(iss Issue, p ListParams) bool {
	return (!p.OnlyNew || iss.IsNew) && (!p.OnlySpiking || iss.IsSpiking)
}

func containsFold(set []string, v string) bool {
	for _, s := range set {
		if strings.EqualFold(s, v) {
			return true
		}
	}
	return false
}

func anyFold(set, values []string) bool {
	for _, v := range values {
		if containsFold(set, v) {
			return true
		}
	}
	return false
}

// pageIssues overlays triage state on ranked groups, derives the window
// signals, applies the filters, counts users and then pages. Each control's
// counts ignore that control's own filter: status counts ignore the status
// filter, and the summary ignores OnlyNew and OnlySpiking. Status counts do
// apply every other filter (category, provider, environment, assignee and the
// signal toggles), so the status tabs always add up to what the list can show
// under the current filters.
//
// Users are read for every summarised group (which includes every matched
// one), so the users sort orders all matched groups before paging. Kept free
// of I/O apart from users, for testing.
func pageIssues(aggs []IssueAgg, states map[string]IssueState, p ListParams, retentionStart time.Time, limit, offset int, users usersReader) (*ListResult, error) {
	res := &ListResult{
		Issues:                 []Issue{},
		Truncated:              len(aggs) >= MaxListGroups,
		PreviousWindowComplete: PreviousWindowComplete(p.From, p.To, retentionStart),
	}
	merged := make([]Issue, 0, len(aggs))
	envs, provs := map[string]bool{}, map[string]bool{}
	for _, a := range aggs {
		var st *IssueState
		if v, ok := states[a.Fingerprint]; ok {
			st = &v
		}
		iss := mergeIssue(a, st)
		windowSignals(&iss, p.From, p.To, retentionStart)
		for _, e := range iss.Environments {
			envs[e] = true
		}
		for _, pr := range iss.Providers {
			provs[pr] = true
		}
		merged = append(merged, iss)
	}
	res.Environments, res.Providers = sortedKeys(envs), sortedKeys(provs)
	sortIssues(merged, p.Sort)

	matched := make([]Issue, 0, len(merged))
	var summarised []string
	for _, iss := range merged {
		if !matchesDimensions(iss, p) {
			continue
		}
		if matchesSignals(iss, p) {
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
		}
		if !matchesStatus(p.StatusFilter, iss.Status) {
			continue
		}
		summarised = append(summarised, iss.Fingerprint)
		if iss.IsNew {
			res.Summary.New++
		}
		if iss.IsSpiking {
			res.Summary.Spiking++
		}
		if matchesSignals(iss, p) {
			matched = append(matched, iss)
		}
	}
	if len(summarised) > 0 && users != nil {
		r, err := users(summarised)
		if err != nil {
			// The list still answers without users; the response says so
			// and the users sort falls back to events.
			res.UsersUnavailable = true
		} else {
			res.Summary.UsersAffected = r.total
			for i := range matched {
				matched[i].Users = r.perGroup[matched[i].Fingerprint]
			}
			if p.Sort == SortUsers {
				sortByUsers(matched)
			}
		}
	}
	res.Total = len(matched)
	if pg := pageOf(matched, limit, offset); pg != nil {
		res.Issues = pg
	}
	return res, nil
}

// pageOf is one page of issues, or nil past the end.
func pageOf(issues []Issue, limit, offset int) []Issue {
	if offset >= len(issues) {
		return nil
	}
	end := offset + limit
	if end > len(issues) {
		end = len(issues)
	}
	return issues[offset:end]
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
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
func (s *Service) GetIssue(ctx context.Context, tenantID string, caller Caller, fingerprint string, from, to time.Time, interval string) (*IssueDetail, error) {
	retention := s.retentionStart()
	agg, err := s.ch.GetIssue(ctx, tenantID, fingerprint, from, to, retention)
	if err != nil {
		return nil, err
	}
	st, err := s.pg.GetState(ctx, tenantID, fingerprint)
	if err != nil {
		return nil, err
	}
	var iss Issue
	if agg != nil {
		aggs := []IssueAgg{*agg}
		s.registryFirstSeen(ctx, tenantID, aggs, false)
		agg = &aggs[0]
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

	if agg != nil {
		windowSignals(&iss, from, to, retention)
	}
	if labels, err := s.pg.GetLabels(ctx, tenantID, []string{fingerprint}); err == nil {
		iss.Labels = labels[fingerprint]
	} else {
		return nil, err
	}
	detail := &IssueDetail{Issue: iss, Occurrences: occ, Trend: trend, Interval: interval,
		PreviousWindowComplete: PreviousWindowComplete(from, to, retention)}

	// Event-centric enrichment. These power the highlights / breadcrumbs /
	// tags / users panels; a failure in any one shouldn't sink the whole
	// detail, so they degrade gracefully rather than erroring the request.
	if ev, e := s.ch.LatestEvent(ctx, tenantID, fingerprint, from, to); e == nil && ev != nil {
		// The stack trace moves out of the attributes, scrubbed, so the
		// contexts panel never shows the raw one.
		st := TakeStacktrace(ev.Attributes)
		if st == "" {
			st, _ = s.ch.ExceptionEventStacktrace(ctx, tenantID, ev.TraceID, ev.SpanID, ev.Timestamp)
		}
		detail.Stacktrace = ScrubStacktrace(st)
		ev.Message = ScrubMessage(ev.Message)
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
		detail.Issue.Users = users
	}
	detail.Timeline, detail.Activity, detail.TimelineHasMore = s.timeline(ctx, tenantID, fingerprint, detail.Issue, to, caller)
	one := []Issue{detail.Issue}
	s.attachGitHub(ctx, tenantID, one)
	detail.Issue.GitHub = one[0].GitHub
	detail.Issue.Diagnosis = Diagnose(detailDiagnosisInput(detail), s.catalog)

	return detail, nil
}

// issueExists reports whether the tenant has an issue with this
// fingerprint: stored triage state, or an occurrence in the retention.
func (s *Service) issueExists(ctx context.Context, tenantID, fingerprint string) (bool, error) {
	st, err := s.pg.GetState(ctx, tenantID, fingerprint)
	if err != nil {
		return false, err
	}
	if st != nil {
		return true, nil
	}
	if s.ch == nil || s.ch.conn == nil {
		return false, nil
	}
	now := s.now().UTC()
	retention := s.retentionStart()
	at, err := s.ch.FirstOccurrenceAfter(ctx, tenantID, fingerprint, retention, retention, now)
	if err != nil {
		return false, err
	}
	return !at.IsZero(), nil
}

// UpdateStatus persists a triage change and returns the issue as currently seen
// over the last 7 days (so the UI reflects fresh counts after the change).
func (s *Service) UpdateStatus(ctx context.Context, tenantID string, caller Caller, st *IssueState) (*Issue, error) {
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
	actor := s.activityActor(ctx, tenantID, caller)
	// Log a transition, and also a resolve of an already resolved issue: that
	// is resolving a regression again, which moves resolved_at.
	if st.Status != fromStatus || (statusSent && st.Status == StatusResolved) {
		a := actor
		a.Action, a.FromStatus, a.ToStatus = st.Status, fromStatus, st.Status
		if st.Status == StatusUnresolved {
			a.Action = ActionReopened
		}
		_ = s.pg.InsertActivity(ctx, tenantID, st.Fingerprint, a)
	}
	if !sameStr(prevAssignee, st.Assignee) {
		a := actor
		a.Action = ActionAssigned
		if st.Assignee == nil || *st.Assignee == "" {
			a.Action = ActionUnassigned
		} else {
			a.Note = *st.Assignee
		}
		_ = s.pg.InsertActivity(ctx, tenantID, st.Fingerprint, a)
	}
	to := time.Now().UTC()
	from := to.AddDate(0, 0, -7)
	// The returned issue carries no window signals, so pass the window start
	// as the retention start: that skips the previous-window and first-seen
	// lookback scans on this write path.
	agg, err := s.ch.GetIssue(ctx, tenantID, st.Fingerprint, from, to, from)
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
	if labels, err := s.pg.GetLabels(ctx, tenantID, []string{st.Fingerprint}); err == nil {
		iss.Labels = labels[st.Fingerprint]
	}
	iss.Diagnosis = Diagnose(issueDiagnosisInput(iss), s.catalog)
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

func issueDiagnosisInput(i Issue) DiagnoseInput {
	return DiagnoseInput{Message: i.Title, Provider: i.Provider, Model: i.Model, SpanName: i.Where,
		HTTPStatus: i.HTTPStatus, ErrorType: i.ErrorType, Retryable: i.Retryable == "true",
		UniqueStatuses: i.UniqueStatuses, UniqueErrorTypes: i.UniqueErrorTypes, UniqueMessages: i.UniqueMessages}
}

// detailDiagnosisInput follows only the failing occurrence's ancestor chain.
// For agent.session issues whose provider error propagated up, it also follows
// a failing provider descendant. Sibling calls never supply a key or agent.
func detailDiagnosisInput(detail *IssueDetail) DiagnoseInput {
	in := issueDiagnosisInput(detail.Issue)
	if detail.LatestEvent == nil {
		return in
	}
	byID := make(map[string]SpanCrumb, len(detail.Breadcrumbs))
	for _, c := range detail.Breadcrumbs {
		byID[c.SpanID] = c
	}
	failing, ok := byID[detail.LatestEvent.SpanID]
	if !ok {
		return in
	}
	provider := failing
	if !strings.HasPrefix(provider.Name, "provider.") {
		for _, c := range detail.Breadcrumbs {
			if !strings.HasPrefix(c.Name, "provider.") || !otelCrumbFailed(c) {
				continue
			}
			// A descendant must carry this same error, not an unrelated failed call.
			if c.StatusMessage == "" || !strings.Contains(detail.Issue.Title, c.StatusMessage) {
				continue
			}
			seen := map[string]bool{}
			cur := c
			for cur.SpanID != "" && !seen[cur.SpanID] {
				seen[cur.SpanID] = true
				if cur.SpanID == failing.SpanID {
					if provider.SpanID == failing.SpanID || c.Timestamp.After(provider.Timestamp) {
						provider = c
					}
					break
				}
				cur = byID[cur.ParentSpanID]
			}
		}
	}
	seen := map[string]bool{}
	cur := provider
	for cur.SpanID != "" && !seen[cur.SpanID] {
		seen[cur.SpanID] = true
		if in.KeyName == "" && strings.HasPrefix(cur.Name, "provider.") && otelCrumbFailed(cur) {
			in.KeyName = cur.KeyName
		}
		if strings.HasPrefix(cur.Name, "agent.") && cur.AgentID != "" {
			in.AgentID = cur.AgentID
			in.AgentName = cur.AgentName
			break
		}
		cur = byID[cur.ParentSpanID]
	}
	return in
}

func otelCrumbFailed(c SpanCrumb) bool {
	return c.StatusCode == "STATUS_CODE_ERROR" || strings.EqualFold(c.StatusCode, "error") || c.StatusCode == "2"
}

func (s *Service) diagnoseList(res *ListResult) {
	if res == nil {
		return
	}
	for i := range res.Issues {
		res.Issues[i].Diagnosis = Diagnose(issueDiagnosisInput(res.Issues[i]), s.catalog)
	}
}
