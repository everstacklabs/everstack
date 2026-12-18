package scopes

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/lib/pq"
)

// The Deployments entry: every readable thing as one card, grouped Needs
// you, Changed since your last visit, and Running quietly. Rules run on
// read over rows that exist after Phase 1; there is no classifier and no
// cache across callers. The console writes the words from these facts with
// fixed templates.

const (
	GroupNeedsYou = "needs_you"
	GroupChanged  = "changed"
	GroupQuiet    = "quiet"

	// R1 thresholds (plan 7.1): a release that went live in the window
	// with at least 20 failed requests since, at least 2% of requests. It
	// leaves after 60 minutes under 2%.
	failingFloor    = 20
	failingFraction = 0.02
	failingCalm     = time.Hour
	// window bounds "today" numbers and the first visit's Changed group.
	window = 24 * time.Hour
)

// Rules are the reasons a card is where it is. Needs you rules are R1;
// the rest are Changed events.
const (
	RuleFailing         = "failing"        // R1: requests failing since a release
	RuleReleaseFailed   = "release_failed" // R1: the newest release failed
	RuleShipped         = "shipped"
	RuleVariableChanged = "variable_changed"
	RuleAdded           = "added"
	RuleLinked          = "linked"
	RuleUnlinked        = "unlinked"
	RulePublished       = "published"
	RuleCreated         = "created"
)

type ThingRef struct {
	Kind        string `json:"kind"`
	ID          string `json:"id"`
	Name        string `json:"name"`
	Project     *Named `json:"project,omitempty"`
	Environment string `json:"environment,omitempty"`
	// Preview is true for a thing outside Production (a preview environment).
	Preview bool   `json:"preview,omitempty"`
	Image   string `json:"image,omitempty"`
	// Framework is the app's framework label (next, vite), for its logo.
	Framework string `json:"framework,omitempty"`
}

type Requests struct {
	Requests int64 `json:"requests"`
	Failed   int64 `json:"failed"`
}

type Release struct {
	ID string    `json:"id"`
	At time.Time `json:"at"`
}

type Card struct {
	Group string   `json:"group"`
	Rule  string   `json:"rule,omitempty"`
	New   bool     `json:"new,omitempty"`
	Thing ThingRef `json:"thing"`
	// Status is the thing's own state: running, stopped, ready, active...
	Status string `json:"status,omitempty"`
	Asleep bool   `json:"asleep,omitempty"`
	// At, Actor and Variable describe the event behind Rule.
	At       *time.Time `json:"at,omitempty"`
	Actor    string     `json:"actor,omitempty"`
	Variable string     `json:"variable,omitempty"`
	Release  *Release   `json:"release,omitempty"`
	// SinceRelease counts requests since Release went live (R1).
	SinceRelease *Requests `json:"since_release,omitempty"`
	// LastHour and Day count requests for apps and workers.
	LastHour *Requests `json:"last_hour,omitempty"`
	Day      *Requests `json:"day,omitempty"`
	// PreviewRelease names the release whose stored screenshot the console
	// may fetch from the sandbox-owned preview route.
	PreviewRelease string     `json:"preview_release,omitempty"`
	Bytes          *int64     `json:"bytes,omitempty"`
	Objects        *int64     `json:"objects,omitempty"`
	Files          *int32     `json:"files,omitempty"`
	PublishedAt    *time.Time `json:"published_at,omitempty"`

	nav   string
	onset time.Time
}

type Overview struct {
	Now time.Time `json:"now"`
	// LastVisit is the visit before this one; nil on the first ever, when
	// Changed covers the last 24 hours instead.
	LastVisit *time.Time `json:"last_visit"`
	Since     time.Time  `json:"since"`
	Cards     []Card     `json:"cards"`
	Truncated bool       `json:"truncated,omitempty"`

	projects int
	kinds    []string
}

type NavItem struct {
	Count    int `json:"count"`
	NeedsYou int `json:"needs_you"`
}

// Nav has one entry per Deployments item the caller may read. An
// unreadable kind is absent, never zero.
type Nav struct {
	Items    map[string]NavItem `json:"items"`
	NeedsYou int                `json:"needs_you"`
}

// DeploymentsFor is the Deployments nav set: a subset of the scopes set.
func (s *Service) DeploymentsFor(tenant string) bool {
	return s.EnabledFor(tenant) && s.deployments.Contains(tenant)
}

// EnableDeployments installs the nav set and whether R1 orders the page.
// While live is false R1 runs in shadow: its cards sit in Changed with the
// same facts, and each firing is logged for the owner's review.
func (s *Service) EnableDeployments(instances projects.Instances, live bool) {
	s.deployments, s.rulesLive = maps.Clone(instances), live
}

func asleep(kind, status string) bool {
	return (kind == "sandbox" || kind == "app" || kind == "worker") &&
		slices.Contains([]string{"stopped", "stopping", "sleeping", "suspended"}, status)
}

// Overview builds the cards for one verified person. It reads the stored
// last visit and never moves it; POST /v1/hosting/me/visit does.
func (s *Service) Overview(ctx context.Context, tenant, person string) (Overview, error) {
	return s.overview(ctx, tenant, person, true)
}

func (s *Service) overview(ctx context.Context, tenant, person string, logShadow bool) (Overview, error) {
	if !s.DeploymentsFor(tenant) || s.store == nil || person == "" {
		return Overview{}, ErrNotFound
	}
	kinds, can, grant := s.readableAccess(ctx, tenant)
	if !can.Read {
		return Overview{}, ErrNotFound
	}
	cell := ""
	if slices.Contains(kinds, "bucket") {
		cell = bucketCell(ctx)
	}
	things, err := s.store.DeploymentThings(ctx, tenant, cell, grant)
	if err != nil {
		return Overview{}, err
	}
	previous, err := s.lastVisit(ctx, tenant, person)
	if err != nil {
		return Overview{}, err
	}
	now := time.Now().UTC()
	out := Overview{Now: now, LastVisit: previous, Since: now.Add(-window), Truncated: things.Truncated,
		projects: things.Projects, kinds: kinds, Cards: []Card{}}
	if previous != nil {
		out.Since = previous.UTC()
	}
	events, err := s.store.DeploymentEvents(ctx, tenant, out.Since, cell, grant)
	if err != nil {
		return Overview{}, err
	}
	traffic, err := s.traffic(ctx, tenant, things.Items, now)
	if err != nil {
		return Overview{}, err
	}
	authors := map[string]string{}
	for _, t := range things.Items {
		if t.LatestActor != "" {
			authors[t.LatestActor] = ""
		}
	}
	if len(authors) > 0 {
		authors = s.store.ActorNames(ctx, tenant, slices.Collect(maps.Keys(authors)))
	}
	// The newest event per placed thing, by project and component.
	latest := map[string]projects.DeploymentEvent{}
	for _, e := range events {
		key := e.ProjectID + "/" + e.ComponentID
		if _, seen := latest[key]; !seen {
			latest[key] = e
		}
	}
	for _, t := range things.Items {
		if !slices.Contains(kinds, t.Kind) {
			continue
		}
		c := s.card(t, traffic, now)
		if c.Rule == RuleFailing || c.Rule == RuleReleaseFailed {
			if logShadow {
				s.shadow(tenant, t, c, now)
			}
			if s.rulesLive {
				c.Group = GroupNeedsYou
				c.New = previous != nil && c.onset.After(*previous)
			} else {
				c.Group = GroupChanged
			}
		} else if e, ok := latest[t.ProjectID+"/"+t.ComponentID]; ok && t.ComponentID != "" && changedAction(e.Action) {
			at := e.OccurredAt
			c.Group, c.Rule, c.At, c.Actor, c.Variable, c.onset = GroupChanged, changedRule(e.Action), &at, e.ActorName, e.VariableName, at
			if e.Action == "release_served" && e.ReleaseID != "" {
				c.Release = &Release{ID: e.ReleaseID, At: at}
			}
		} else if rule, at, actor := quietChange(t, out.Since, authors); rule != "" {
			c.Group, c.Rule, c.At, c.Actor, c.onset = GroupChanged, rule, &at, actor, at
		}
		out.Cards = append(out.Cards, c)
	}
	order := map[string]int{GroupNeedsYou: 0, GroupChanged: 1, GroupQuiet: 2}
	slices.SortStableFunc(out.Cards, func(a, b Card) int {
		if d := order[a.Group] - order[b.Group]; d != 0 {
			return d
		}
		if a.Group == GroupQuiet {
			return strings.Compare(strings.ToLower(a.Thing.Name), strings.ToLower(b.Thing.Name))
		}
		return b.onset.Compare(a.onset)
	})
	return out, nil
}

func changedAction(action string) bool {
	switch action {
	case "release_served", "variable_changed", "resource_added", "database_linked", "database_unlinked":
		return true
	}
	return false
}

func changedRule(action string) string {
	switch action {
	case "release_served":
		return RuleShipped
	case "variable_changed":
		return RuleVariableChanged
	case "resource_added":
		return RuleAdded
	case "database_linked":
		return RuleLinked
	default:
		return RuleUnlinked
	}
}

// quietChange finds a change with no activity row: a thing created, an app
// outside any project that shipped, a site published. Placed apps say
// they shipped through their activity rows.
func quietChange(t projects.Thing, since time.Time, authors map[string]string) (string, time.Time, string) {
	if t.Kind == "site" && t.Site != nil && t.Site.LastPublishedAt != nil && t.Site.LastPublishedAt.After(since) {
		return RulePublished, *t.Site.LastPublishedAt, ""
	}
	if (t.Kind == "app" || t.Kind == "worker") && t.ProjectID == "" && t.ServingRelease != "" &&
		t.ServingRelease == t.LatestRelease && t.ServingSince != nil && t.ServingSince.After(since) {
		return RuleShipped, *t.ServingSince, authors[t.LatestActor]
	}
	if t.ProjectID == "" && t.CreatedAt.After(since) {
		return RuleCreated, t.CreatedAt, ""
	}
	return "", time.Time{}, ""
}

func (s *Service) card(t projects.Thing, traffic map[string]appTraffic, now time.Time) Card {
	c := Card{Group: GroupQuiet, Status: t.Status, Asleep: asleep(t.Kind, t.Status), onset: t.CreatedAt,
		Thing: ThingRef{Kind: t.Kind, ID: t.ID, Name: t.Name, Image: imageName(t.Image), Framework: frameworkName(t.Framework)}}
	if t.ProjectID != "" {
		c.Thing.Project = &Named{ID: t.ProjectID, Slug: t.ProjectSlug, Name: t.ProjectName}
		c.Thing.Environment = t.EnvironmentName
		c.Thing.Preview = t.EnvironmentKind != "" && t.EnvironmentKind != "production"
	}
	switch {
	case t.ProjectID != "" || t.Kind == "bucket":
		c.nav = "projects"
	case t.Kind == "sandbox":
		c.nav = "sandboxes"
	case t.Kind == "site":
		c.nav = "sites"
	case t.Kind == "function":
		c.nav = "functions"
	}
	switch t.Kind {
	case "bucket":
		c.Bytes, c.Objects = &t.Bytes, &t.Objects
	case "site":
		if t.Site != nil {
			c.Files, c.Bytes, c.PublishedAt = &t.Site.FileCount, &t.Site.TotalBytes, t.Site.LastPublishedAt
		}
	case "app", "worker":
		if t.ServingRelease != "" && t.ServingSince != nil {
			c.Release = &Release{ID: t.ServingRelease, At: t.ServingSince.UTC()}
			if t.Preview {
				c.PreviewRelease = t.ServingRelease
			}
		}
		tr, ok := traffic[t.ID]
		if ok {
			c.LastHour, c.Day = &tr.lastHour, &tr.day
		}
		// R1, newest release failed: a newer live release ends it.
		if t.LatestState == "failed" && t.LatestRelease != t.ServingRelease && t.LatestAt != nil {
			at := t.LatestAt.UTC()
			c.Rule, c.At, c.onset = RuleReleaseFailed, &at, at
			c.Release = &Release{ID: t.LatestRelease, At: at}
			c.PreviewRelease = ""
			return c
		}
		// R1, requests failing since the serving release went live.
		if ok && c.Release != nil && now.Sub(c.Release.At) <= window && tr.sinceRelease.Failed >= failingFloor &&
			float64(tr.sinceRelease.Failed) >= failingFraction*float64(tr.sinceRelease.Requests) &&
			(now.Sub(c.Release.At) < failingCalm ||
				float64(tr.lastHour.Failed) >= failingFraction*float64(tr.lastHour.Requests) && tr.lastHour.Failed > 0) {
			since := tr.sinceRelease
			c.Rule, c.SinceRelease, c.onset = RuleFailing, &since, c.Release.At
			at := c.Release.At
			c.At = &at
		}
	}
	return c
}

// imageName keeps only the image's repository name (ubuntu, node), never
// a registry host, tag or digest.
func imageName(image string) string {
	for i := len(image) - 1; i >= 0; i-- {
		if image[i] == '/' {
			image = image[i+1:]
			break
		}
	}
	for i, r := range image {
		if r == ':' || r == '@' {
			return image[:i]
		}
	}
	if len(image) > 40 {
		return ""
	}
	return image
}

// frameworkName passes a framework label (next, vite, node.js) only when it
// is a short plain word; anything else in the free-form label is dropped.
func frameworkName(label string) string {
	if label == "" || len(label) > 24 {
		return ""
	}
	for _, r := range label {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-') {
			return ""
		}
	}
	return strings.ToLower(label)
}

// shadow logs one R1 firing without tenant or resource ids: the owner
// matches the short reference against the console during review.
func (s *Service) shadow(tenant string, t projects.Thing, c Card, now time.Time) {
	sum := sha256.Sum256([]byte(tenant + "/" + t.ID))
	key := c.Rule + "/" + hex.EncodeToString(sum[:])
	s.mu.Lock()
	if s.shadowed == nil {
		s.shadowed = map[string]time.Time{}
	}
	last, seen := s.shadowed[key]
	if !seen || now.Sub(last) >= time.Hour {
		s.shadowed[key] = now
	}
	for k, at := range s.shadowed {
		if now.Sub(at) >= 2*time.Hour {
			delete(s.shadowed, k)
		}
	}
	s.mu.Unlock()
	if seen && now.Sub(last) < time.Hour {
		return
	}
	args := []any{"rule", c.Rule, "live", s.rulesLive, "kind", t.Kind, "ref", hex.EncodeToString(sum[:4]),
		"onset_minutes", int(now.Sub(c.onset).Minutes())}
	if c.SinceRelease != nil {
		args = append(args, "requests", c.SinceRelease.Requests, "failed", c.SinceRelease.Failed)
	}
	slog.Info("deployments: needs-you rule fired", args...)
}

type appTraffic struct {
	lastHour, day, sinceRelease Requests
}

// traffic counts requests per app or worker machine. Minute precision comes
// from request minutes, which are kept two hours; older spans come from the
// 15 minute series. Counts are not private (plan 5.2): the project
// overview shows them to every reader today.
func (s *Service) traffic(ctx context.Context, tenant string, things []projects.Thing, now time.Time) (map[string]appTraffic, error) {
	var ids, placements []string
	var dayFrom, releaseFrom []time.Time
	var placementIDs []string
	var placementFrom []time.Time
	for _, t := range things {
		if t.Kind != "app" && t.Kind != "worker" {
			continue
		}
		ids = append(ids, t.ID)
		dayFrom = append(dayFrom, now.Add(-window))
		from := now.Add(-window)
		if t.ServingSince != nil && t.ServingSince.After(from) {
			from = t.ServingSince.UTC()
		}
		releaseFrom = append(releaseFrom, from)
		if t.PlacementID != "" {
			placementIDs = append(placementIDs, t.PlacementID)
			placementFrom = append(placementFrom, from)
			placements = append(placements, t.ID)
		}
	}
	out := make(map[string]appTraffic, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	type row struct {
		ID       string  `db:"id"`
		Requests float64 `db:"requests"`
		Failed   float64 `db:"failed"`
	}
	series := func(from []time.Time) ([]row, error) {
		var rows []row
		err := s.db.SelectContext(ctx, &rows, `SELECT x.id,
 COALESCE(sum(r.value) FILTER (WHERE r.metric='requests'),0) AS requests,
 COALESCE(sum(r.value) FILTER (WHERE r.metric='failed_requests'),0) AS failed
 FROM unnest($2::text[],$3::timestamptz[]) x(id,since)
 JOIN hosting_resource_series r ON r.tenant_id=$1 AND r.kind IN ('app','worker') AND r.resource_id=x.id
  AND r.bucket>=date_bin('15 minutes',x.since,`+binOrigin+`)
 GROUP BY x.id`, tenant, pq.Array(ids), pq.Array(from))
		return rows, err
	}
	minutes := func(from []time.Time) ([]row, error) {
		var rows []row
		if len(placementIDs) == 0 {
			return nil, nil
		}
		err := s.db.SelectContext(ctx, &rows, `SELECT x.id::text AS id,COALESCE(sum(m.requests),0)::float8 AS requests,
 COALESCE(sum(m.failed_requests),0)::float8 AS failed
 FROM unnest($2::uuid[],$3::timestamptz[]) x(id,since)
 JOIN hosting_request_minutes m ON m.tenant_id=$1 AND m.placement_id=x.id AND m.minute>=date_trunc('minute',x.since)
 GROUP BY x.id`, tenant, pq.Array(placementIDs), pq.Array(from))
		return rows, err
	}
	day, err := series(dayFrom)
	if err != nil {
		return nil, err
	}
	for _, r := range day {
		tr := out[r.ID]
		tr.day = Requests{int64(r.Requests), int64(r.Failed)}
		out[r.ID] = tr
	}
	sinceRelease, err := series(releaseFrom)
	if err != nil {
		return nil, err
	}
	for _, r := range sinceRelease {
		tr := out[r.ID]
		tr.sinceRelease = Requests{int64(r.Requests), int64(r.Failed)}
		out[r.ID] = tr
	}
	// Minute precision where it exists, for the release span inside two
	// hours and for the last hour.
	byPlacement := map[string]string{}
	recentFrom := make([]time.Time, len(placementIDs))
	hourFrom := make([]time.Time, len(placementIDs))
	for i, p := range placementIDs {
		byPlacement[p] = placements[i]
		recentFrom[i] = placementFrom[i]
		hourFrom[i] = now.Add(-time.Hour)
	}
	recent, err := minutes(recentFrom)
	if err != nil {
		return nil, err
	}
	for _, r := range recent {
		id := byPlacement[r.ID]
		for i, p := range placementIDs {
			if p == r.ID && now.Sub(placementFrom[i]) <= seriesWindow-seriesBucket {
				tr := out[id]
				tr.sinceRelease = Requests{int64(r.Requests), int64(r.Failed)}
				out[id] = tr
			}
		}
	}
	hour, err := minutes(hourFrom)
	if err != nil {
		return nil, err
	}
	for _, r := range hour {
		id := byPlacement[r.ID]
		tr := out[id]
		tr.lastHour = Requests{int64(r.Requests), int64(r.Failed)}
		out[id] = tr
	}
	return out, nil
}

// NavCounts are the counts per Deployments item and the Needs you badges,
// from the same cards the entry shows.
func (s *Service) NavCounts(ctx context.Context, tenant, person string) (Nav, error) {
	o, err := s.overview(ctx, tenant, person, false)
	if err != nil {
		return Nav{}, err
	}
	nav := Nav{Items: map[string]NavItem{"projects": {Count: o.projects}}}
	item := map[string]string{"sandbox": "sandboxes", "function": "functions", "site": "sites", "bucket": "storage"}
	for kind, name := range item {
		if slices.Contains(o.kinds, kind) {
			nav.Items[name] = NavItem{}
		}
	}
	for _, c := range o.Cards {
		if name, ok := item[c.Thing.Kind]; ok {
			if it, ok := nav.Items[name]; ok {
				it.Count++
				nav.Items[name] = it
			}
		}
		if c.Group != GroupNeedsYou {
			continue
		}
		nav.NeedsYou++
		if it, ok := nav.Items[c.nav]; ok && c.nav != "" {
			it.NeedsYou++
			nav.Items[c.nav] = it
		}
	}
	return nav, nil
}
