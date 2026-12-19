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
	"github.com/everstacklabs/everstack/internal/sandbox"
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
	// window bounds R1: only a release that went live in the last 24 hours
	// can be failing. The page's time range never moves it, so the sidebar
	// badge and the page always agree.
	window = 24 * time.Hour
)

// Range is the page's time range: it bounds every card's request count
// and, on a first visit, the Changed group. Only these three exist.
type Range string

const (
	Range6h  Range = "6h"
	Range24h Range = "24h"
	Range7d  Range = "7d"
)

// Span is the length of the range; anything unknown is the default 24h.
func (w Range) Span() time.Duration {
	switch w {
	case Range6h:
		return 6 * time.Hour
	case Range7d:
		return 7 * 24 * time.Hour
	}
	return 24 * time.Hour
}

// ParseRange accepts exactly the three ranges.
func ParseRange(v string) (Range, bool) {
	switch w := Range(v); w {
	case Range6h, Range24h, Range7d:
		return w, true
	}
	return "", false
}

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
	// EnvironmentID names the environment in the thing page's address. It
	// is sent only where the project and thing pages are on.
	EnvironmentID string `json:"environment_id,omitempty"`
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
	// Restricted is set on a private machine's card for a caller without the
	// private right: only its name, kind and status are given.
	Restricted bool `json:"restricted,omitempty"`
	// At, Actor and Variable describe the event behind Rule.
	At       *time.Time `json:"at,omitempty"`
	Actor    string     `json:"actor,omitempty"`
	Variable string     `json:"variable,omitempty"`
	Release  *Release   `json:"release,omitempty"`
	// SinceRelease counts requests since Release went live (R1).
	SinceRelease *Requests `json:"since_release,omitempty"`
	// LastHour and Day count requests for apps and workers. Day covers the
	// page's time range (Overview.Window), not always 24 hours.
	LastHour *Requests `json:"last_hour,omitempty"`
	Day      *Requests `json:"day,omitempty"`
	// PreviewRelease names the release whose stored screenshot the console
	// may fetch from the sandbox-owned preview route.
	PreviewRelease string `json:"preview_release,omitempty"`
	// IconRelease names the release whose stored app icon the console may
	// fetch the same way; without it the card shows the framework logo.
	IconRelease string `json:"icon_release,omitempty"`
	// Copies is how many machines the serving release asks to serve it.
	Copies      int        `json:"copies,omitempty"`
	Bytes       *int64     `json:"bytes,omitempty"`
	Objects     *int64     `json:"objects,omitempty"`
	Files       *int32     `json:"files,omitempty"`
	PublishedAt *time.Time `json:"published_at,omitempty"`

	nav   string
	onset time.Time
}

type Overview struct {
	Now time.Time `json:"now"`
	// LastVisit is the visit before this one; nil on the first ever, when
	// Changed covers the time range instead.
	LastVisit *time.Time `json:"last_visit"`
	Since     time.Time  `json:"since"`
	// Window is the time range the counts cover: 6h, 24h or 7d.
	Window    Range  `json:"window"`
	Cards     []Card `json:"cards"`
	Truncated bool   `json:"truncated,omitempty"`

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

// PagesFor is the project and thing pages set: a subset of the nav set.
func (s *Service) PagesFor(tenant string) bool {
	return s.DeploymentsFor(tenant) && s.pages.Contains(tenant)
}

// EnablePages installs the project and thing pages set. Set once before
// serving; an instance outside the nav set never gets the pages.
func (s *Service) EnablePages(instances projects.Instances) {
	s.pages = maps.Clone(instances)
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

// Machines tells whether the caller holds the tenant-wide right to private
// machines (CanAccessMachine's grant). The sandbox apps service provides it.
type Machines interface {
	AllMachines(ctx context.Context, tenant string) bool
}

// SetMachines installs the private machine check. Without it every private
// machine outside a project is withheld, which fails closed.
func (s *Service) SetMachines(m Machines) { s.machines = m }

// Overview builds the cards for one verified person. It reads the stored
// last visit and never moves it; POST /v1/hosting/me/visit does.
func (s *Service) Overview(ctx context.Context, tenant, person string) (Overview, error) {
	return s.overview(ctx, tenant, person, Range24h, true)
}

// OverviewIn is Overview over another time range.
func (s *Service) OverviewIn(ctx context.Context, tenant, person string, w Range) (Overview, error) {
	if _, ok := ParseRange(string(w)); !ok {
		w = Range24h
	}
	return s.overview(ctx, tenant, person, w, true)
}

// readSet is what both the entry and the nav counts read: the caller's
// kinds and things, and which lone machines are private to them.
type readSet struct {
	kinds   []string
	cell    string
	grant   projects.ProductAccess
	things  projects.Things
	private map[string]bool
	// unknown are kinds whose access check failed, not kinds refused.
	unknown []string
}

// read takes the machine facts the caller needs; private is false only
// where no card or badge depends on a private machine's facts.
func (s *Service) read(ctx context.Context, tenant, person string, facts projects.ThingFacts, private bool) (readSet, error) {
	return s.readThings(ctx, tenant, person, private, func(r readSet) (projects.Things, error) {
		return s.store.DeploymentThingsFor(ctx, tenant, r.cell, r.grant, facts)
	})
}

// readThings is read over the things list gives for the decided access.
func (s *Service) readThings(ctx context.Context, tenant, person string, private bool, list func(readSet) (projects.Things, error)) (readSet, error) {
	if !s.DeploymentsFor(tenant) || s.store == nil || person == "" {
		return readSet{}, ErrNotFound
	}
	kinds, can, grant, unknown := s.accessKinds(ctx, tenant)
	if !can.Read {
		return readSet{}, ErrNotFound
	}
	r := readSet{kinds: kinds, grant: grant, unknown: unknown}
	if slices.Contains(kinds, "bucket") {
		r.cell = bucketCell(ctx)
	}
	var err error
	if r.things, err = list(r); err != nil {
		return readSet{}, err
	}
	if private {
		if r.private, err = s.privateLone(ctx, tenant, r.things.Items); err != nil {
			return readSet{}, err
		}
	}
	return r, nil
}

// privateLone finds the machines outside any project whose current
// incarnation is private, for a caller without the private right. Master's
// per-machine routes answer 404 for them and its inventory gives only the
// name, kind and status; their cards say no more. Placed machines follow
// the environment overview, which shows their facts to every reader.
func (s *Service) privateLone(ctx context.Context, tenant string, things []projects.Thing) (map[string]bool, error) {
	if s.machines != nil && s.machines.AllMachines(ctx, tenant) {
		return nil, nil
	}
	var ids []string
	for _, t := range things {
		if t.ProjectID == "" && (t.Kind == "app" || t.Kind == "worker" || t.Kind == "sandbox") {
			ids = append(ids, t.ID)
		}
	}
	return sandbox.PrivateMachines(ctx, s.db, ids)
}

// privatePools finds the serving releases with any wanted copy on a private
// machine (the same current-incarnation marker as PrivateMachines), for a
// caller without the private right. Plan R5 hides copy readiness of a
// restricted pool, so those cards carry no copy count.
func (s *Service) privatePools(ctx context.Context, tenant string, things []projects.Thing) (map[string]bool, error) {
	if s.machines != nil && s.machines.AllMachines(ctx, tenant) {
		return nil, nil
	}
	var releases []string
	for _, t := range things {
		if t.Copies > 0 && t.ServingRelease != "" {
			releases = append(releases, t.ServingRelease)
		}
	}
	out := map[string]bool{}
	if len(releases) == 0 {
		return out, nil
	}
	var found []string
	// The releases come from this tenant's own app rows above.
	if err := s.db.SelectContext(ctx, &found, `SELECT DISTINCT t.release_id FROM sandbox_app_targets t
 JOIN sandbox_app_private_machines p ON p.sandbox_id=t.sandbox_id
 JOIN sandbox_instances m ON m.id=p.sandbox_id AND m.workspace_incarnation=p.incarnation
 WHERE t.release_id=ANY($1::text[]) AND t.wanted`, pq.Array(releases)); err != nil {
		return nil, err
	}
	for _, id := range found {
		out[id] = true
	}
	return out, nil
}

// withheld keeps only what master's inventory shows for a private machine.
func withheld(c Card) Card {
	return Card{Group: GroupQuiet, Status: c.Status, Asleep: c.Asleep, Restricted: true, nav: c.nav, onset: c.onset,
		Thing: ThingRef{Kind: c.Thing.Kind, ID: c.Thing.ID, Name: c.Thing.Name}}
}

func needsYou(c Card) bool { return c.Rule == RuleFailing || c.Rule == RuleReleaseFailed }

func (s *Service) overview(ctx context.Context, tenant, person string, w Range, logShadow bool) (Overview, error) {
	r, err := s.read(ctx, tenant, person, projects.FactsCards, true)
	if err != nil {
		return Overview{}, err
	}
	previous, err := s.lastVisit(ctx, tenant, person)
	if err != nil {
		return Overview{}, err
	}
	pools, err := s.privatePools(ctx, tenant, r.things.Items)
	if err != nil {
		return Overview{}, err
	}
	now := time.Now().UTC()
	out := Overview{Now: now, LastVisit: previous, Since: now.Add(-w.Span()), Window: w, Truncated: r.things.Truncated,
		projects: r.things.Projects, kinds: r.kinds, Cards: []Card{}}
	if previous != nil {
		out.Since = previous.UTC()
	}
	events, err := s.store.DeploymentEvents(ctx, tenant, out.Since, r.cell, r.grant)
	if err != nil {
		return Overview{}, err
	}
	traffic, err := s.traffic(ctx, tenant, r.things.Items, now, w.Span())
	if err != nil {
		return Overview{}, err
	}
	authors := map[string]string{}
	for _, t := range r.things.Items {
		if t.LatestActor != "" && !r.private[t.ID] {
			authors[t.LatestActor] = ""
		}
	}
	if len(authors) > 0 {
		authors = s.store.ActorNames(ctx, tenant, slices.Collect(maps.Keys(authors)))
	}
	// The newest change per placed thing, by project, environment and
	// component: a preview's change is never Production's. Events that are
	// not changes (a removal) never hide an older change.
	latest := map[string]projects.DeploymentEvent{}
	for _, e := range events {
		if !changedAction(e.Action) {
			continue
		}
		key := e.ProjectID + "/" + e.EnvironmentID + "/" + e.ComponentID
		if _, seen := latest[key]; !seen {
			latest[key] = e
		}
	}
	// In shadow a failed release sits under Changed, so only one that
	// failed since the last visit; live, it stays until a newer release.
	failedFrom := time.Time{}
	if !s.rulesLive {
		failedFrom = out.Since
	}
	for _, t := range r.things.Items {
		if !slices.Contains(r.kinds, t.Kind) {
			continue
		}
		c := s.card(t, traffic, now, failedFrom)
		if c.Thing.Project != nil && s.PagesFor(tenant) {
			c.Thing.EnvironmentID = t.EnvironmentID
		}
		if pools[t.ServingRelease] {
			c.Copies = 0
		}
		if r.private[t.ID] {
			out.Cards = append(out.Cards, withheld(c))
			continue
		}
		if needsYou(c) {
			if logShadow {
				s.shadow(tenant, t, c, now)
			}
			if s.rulesLive {
				c.Group = GroupNeedsYou
				c.New = previous != nil && c.onset.After(*previous)
			} else {
				c.Group = GroupChanged
			}
		} else if e, ok := latest[t.ProjectID+"/"+t.EnvironmentID+"/"+t.ComponentID]; ok && t.ComponentID != "" {
			at := e.OccurredAt
			c.Group, c.Rule, c.At, c.Actor, c.Variable, c.onset = GroupChanged, changedRule(e.Action), &at, actorName(e.ActorName), e.VariableName, at
			if e.Action == "release_served" && e.ReleaseID != "" {
				c.Release = &Release{ID: e.ReleaseID, At: at}
			}
		} else if rule, at, actor := quietChange(t, out.Since, authors); rule != "" {
			c.Group, c.Rule, c.At, c.Actor, c.onset = GroupChanged, rule, &at, actorName(actor), at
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

// actorName drops the placeholder the activity reader gives an actor it
// cannot name, so the card says what happened instead of "Unknown shipped".
func actorName(name string) string {
	if name == "Unknown" {
		return ""
	}
	return name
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

// card builds one thing's card and runs R1. failedFrom bounds how old a
// failed release may be to count (zero: any age).
func (s *Service) card(t projects.Thing, traffic map[string]appTraffic, now, failedFrom time.Time) Card {
	c := Card{Group: GroupQuiet, Status: t.Status, Asleep: asleep(t.Kind, t.Status), onset: t.CreatedAt,
		Thing: ThingRef{Kind: t.Kind, ID: t.ID, Name: t.Name, Image: imageName(t.Image), Framework: frameworkName(t.Framework)}}
	if t.Copies > 0 {
		c.Copies = t.Copies
	}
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
			if t.Icon {
				c.IconRelease = t.ServingRelease
			}
		}
		tr, ok := traffic[t.ID]
		if ok {
			c.LastHour, c.Day = &tr.lastHour, &tr.day
		}
		// R1, newest release failed: a newer live release ends it.
		if t.LatestState == "failed" && t.LatestRelease != t.ServingRelease && t.LatestAt != nil && t.LatestAt.After(failedFrom) {
			at := t.LatestAt.UTC()
			c.Rule, c.At, c.onset = RuleReleaseFailed, &at, at
			c.Release = &Release{ID: t.LatestRelease, At: at}
			c.PreviewRelease, c.Copies = "", 0
			return c
		}
		// R1, requests failing since the serving release went live.
		if ok && c.Release != nil && now.Sub(c.Release.At) <= window && tr.failing(now, c.Release.At) {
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
	// precise is true when request minutes cover the whole release span.
	precise bool
	// minutes is true when the thing has a placement, so minutes exist.
	minutes bool
	// fired is the first minute the release's running failures reached the
	// floor and the fraction; bad is the newest minute at or over the
	// fraction. Both are minutes since the release went live.
	fired, bad *time.Time
}

// failing is R1's request rule with its own exit: it fires when failures
// since the release reach 20 and 2% of requests, and leaves only after 60
// minutes under 2%. Without minute data (a machine outside any project) the
// counts since the release decide, in its first hour only.
func (tr appTraffic) failing(now, release time.Time) bool {
	calm := func(last time.Time) bool { return now.Sub(last.Add(time.Minute)) >= failingCalm }
	if tr.precise {
		if tr.fired == nil {
			return false
		}
		last := *tr.fired
		if tr.bad != nil && tr.bad.After(last) {
			last = *tr.bad
		}
		return !calm(last)
	}
	since := tr.sinceRelease
	if since.Failed < failingFloor || float64(since.Failed) < failingFraction*float64(since.Requests) {
		return false
	}
	if tr.minutes {
		return tr.bad != nil && !calm(*tr.bad)
	}
	return now.Sub(release) < failingCalm
}

// bucketCeil is the first series bucket that starts at or after t, so a
// bucket that straddles a release start never counts for it.
func bucketCeil(t time.Time) time.Time {
	b := t.Truncate(seriesBucket)
	if b.Before(t) {
		b = b.Add(seriesBucket)
	}
	return b
}

// traffic counts requests per app or worker machine. Minute precision comes
// from request minutes, which are kept two hours; older spans come from the
// 15 minute series, counted from the first whole bucket after the release.
// Counts are not private (plan 5.2): the project overview shows them to
// every reader today.
// The range's counts are read only for the entry (span above zero); the
// nav needs only what R1 reads. The series keeps 8 days, so 7d is whole.
func (s *Service) traffic(ctx context.Context, tenant string, things []projects.Thing, now time.Time, span time.Duration) (map[string]appTraffic, error) {
	var ids []string
	var dayFrom, releaseFrom []time.Time
	var placementIDs, placements []string
	var placementFrom []time.Time
	for _, t := range things {
		if t.Kind != "app" && t.Kind != "worker" {
			continue
		}
		from := now.Add(-window)
		if t.ServingSince != nil && t.ServingSince.After(from) {
			from = t.ServingSince.UTC()
		}
		ids = append(ids, t.ID)
		dayFrom = append(dayFrom, now.Add(-span))
		releaseFrom = append(releaseFrom, bucketCeil(from))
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
	if span > 0 {
		rows, err := series(dayFrom)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			tr := out[r.ID]
			tr.day = Requests{int64(r.Requests), int64(r.Failed)}
			out[r.ID] = tr
		}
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
	if len(placementIDs) == 0 {
		return out, nil
	}
	// One pass over the minutes: the release span (from the release's own
	// time, so the minute it went live inside is not counted), the last
	// hour, and when R1 fired and last saw a bad minute.
	var minutes []struct {
		ID           string     `db:"id"`
		Requests     float64    `db:"requests"`
		Failed       float64    `db:"failed"`
		HourRequests float64    `db:"hour_requests"`
		HourFailed   float64    `db:"hour_failed"`
		Fired        *time.Time `db:"fired"`
		Bad          *time.Time `db:"bad"`
	}
	hourFrom := now.Add(-time.Hour).Truncate(time.Minute)
	err = s.db.SelectContext(ctx, &minutes, `WITH m AS (
 SELECT x.id,x.since,m.minute,sum(m.requests)::float8 AS r,sum(m.failed_requests)::float8 AS f
 FROM unnest($2::uuid[],$3::timestamptz[]) x(id,since)
 JOIN hosting_request_minutes m ON m.tenant_id=$1 AND m.placement_id=x.id AND m.minute>=LEAST(x.since,$4::timestamptz)
 GROUP BY x.id,x.since,m.minute),
 c AS (SELECT id,since,minute,r,f,
  sum(r) FILTER (WHERE minute>=since) OVER w AS cr,
  sum(f) FILTER (WHERE minute>=since) OVER w AS cf
 FROM m WINDOW w AS (PARTITION BY id ORDER BY minute))
 SELECT id::text AS id,
 COALESCE(sum(r) FILTER (WHERE minute>=since),0) AS requests,
 COALESCE(sum(f) FILTER (WHERE minute>=since),0) AS failed,
 COALESCE(sum(r) FILTER (WHERE minute>=$4),0) AS hour_requests,
 COALESCE(sum(f) FILTER (WHERE minute>=$4),0) AS hour_failed,
 min(minute) FILTER (WHERE minute>=since AND cf>=$5 AND cf>=$6*cr) AS fired,
 max(minute) FILTER (WHERE minute>=since AND f>0 AND f>=$6*r) AS bad
 FROM c GROUP BY id`, tenant, pq.Array(placementIDs), pq.Array(placementFrom), hourFrom, failingFloor, failingFraction)
	if err != nil {
		return nil, err
	}
	found := make(map[string]int, len(minutes))
	for i, m := range minutes {
		found[m.ID] = i
	}
	for i, p := range placementIDs {
		id := placements[i]
		tr := out[id]
		tr.minutes = true
		// Minutes cover the release span: no rows means no requests.
		tr.precise = now.Sub(placementFrom[i]) <= seriesWindow-seriesBucket
		if tr.precise {
			tr.sinceRelease = Requests{}
		}
		if j, ok := found[p]; ok {
			m := minutes[j]
			tr.lastHour = Requests{int64(m.HourRequests), int64(m.HourFailed)}
			tr.fired, tr.bad = m.Fired, m.Bad
			if tr.precise {
				tr.sinceRelease = Requests{int64(m.Requests), int64(m.Failed)}
			}
		}
		out[id] = tr
	}
	return out, nil
}

// NavCounts are the counts per Deployments item and the Needs you badges.
// They follow the entry's cards for the same caller, but read only what a
// count needs: in shadow, things without any release fact (Needs you is
// empty); live, what R1 reads, the private check and traffic. Never the last
// visit, activity, names, pictures or copies. Nothing is kept between calls
// or callers.
func (s *Service) NavCounts(ctx context.Context, tenant, person string) (Nav, error) {
	facts := projects.FactsCount
	if s.rulesLive {
		facts = projects.FactsRules
	}
	r, err := s.read(ctx, tenant, person, facts, s.rulesLive)
	if err != nil {
		return Nav{}, err
	}
	now := time.Now().UTC()
	var traffic map[string]appTraffic
	if s.rulesLive {
		if traffic, err = s.traffic(ctx, tenant, r.things.Items, now, 0); err != nil {
			return Nav{}, err
		}
	}
	nav := Nav{Items: map[string]NavItem{"projects": {Count: r.things.Projects}}}
	item := map[string]string{"sandbox": "sandboxes", "function": "functions", "site": "sites", "bucket": "storage"}
	for kind, name := range item {
		if slices.Contains(r.kinds, kind) {
			nav.Items[name] = NavItem{}
		}
	}
	for _, t := range r.things.Items {
		if !slices.Contains(r.kinds, t.Kind) {
			continue
		}
		if name, ok := item[t.Kind]; ok {
			if it, ok := nav.Items[name]; ok {
				it.Count++
				nav.Items[name] = it
			}
		}
		if !s.rulesLive || r.private[t.ID] {
			continue
		}
		c := s.card(t, traffic, now, time.Time{})
		if !needsYou(c) {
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
