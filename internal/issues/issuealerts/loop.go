// Package issuealerts runs issue alerts: issue.new, issue.regressed and
// issue.spike. They are event-driven, so the polling alert evaluator skips
// them (alerts.isEventDrivenMetric); this loop finds the events, claims an
// alert event for each, and only then notifies.
//
// Exactly once:
//   - "New" comes from the first-seen registry (issue_groups): a group is new
//     when its INSERT ... ON CONFLICT DO NOTHING RETURNING returned it, which
//     happens once per tenant and fingerprint however many loops run. The
//     alert events for it are claimed in that same transaction, so a crash
//     leaves neither the registry row nor the claim.
//   - Every notification is claimed first: alert_events has a unique index
//     on (rule, subject) for keyed subjects, and the claim is an insert with
//     ON CONFLICT DO NOTHING. Only the inserting loop notifies.
//   - One loop runs at a time (a Postgres advisory lock per tick), which
//     saves the duplicate ClickHouse reads; correctness does not depend on it.
//
// Delivery is at most once: a loop that dies between its claim and the send
// leaves the event with no notification rather than sending twice.
package issuealerts

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	"github.com/everstacklabs/everstack/internal/alerts"
	"github.com/everstacklabs/everstack/internal/issues"
	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// AlertStore is what the loop needs from the alerts store.
type AlertStore interface {
	ListEnabledRulesByMetricPrefix(ctx context.Context, tenantID, prefix string) ([]*alerts.AlertRuleRecord, error)
	RecordDelivery(ctx context.Context, eventID string, delivered int, metricValue float64) error
}

// Notifier delivers a details notification to a rule's targets and returns
// how many targets took it.
type Notifier interface {
	NotifyDetails(ctx context.Context, rule *alerts.AlertRuleRecord, d alerts.Details) int
}

// Gate reports whether a tenant has the alerts feature. An error means the
// answer is unknown (a plan lookup failed): the tenant is skipped this pass.
type Gate func(ctx context.Context, tenantID string) (bool, error)

// ErrNotLeader means another loop holds the lock this tick.
var ErrNotLeader = errors.New("issuealerts: not the leader")

// Defaults.
const (
	DefaultInterval = 60 * time.Second
	// DefaultLookback is how far back each pass reads for new groups and
	// regressions, on top of the ingest lag.
	DefaultLookback = 15 * time.Minute
	// DefaultIngestLag covers spans that arrive after the pass that should
	// have seen them.
	DefaultIngestLag = 2 * time.Minute
	// DefaultTickTimeout bounds a pass, so the lock is never held for long.
	DefaultTickTimeout = 50 * time.Second
	// DefaultMaxPerRule caps individual notifications per rule per pass;
	// the rest go out as one summary.
	DefaultMaxPerRule = 20
	// LockKey names the advisory lock.
	LockKey = "issues-alerts-loop"
	// maxSpikeWindow keeps the window and the one before it well inside
	// the trace store's retention.
	maxSpikeWindow = 7 * 24 * time.Hour
	minSpikeWindow = 5 * time.Minute
)

// Loop is the issue alerts loop.
type Loop struct {
	db       *sqlx.DB
	svc      *issues.Service
	alerts   AlertStore
	notifier Notifier
	gate     Gate
	// consoleURL is the console's public base URL, or "" for no links
	// (managed gateways, or none configured).
	consoleURL string

	Now         func() time.Time
	Interval    time.Duration
	Lookback    time.Duration
	IngestLag   time.Duration
	TickTimeout time.Duration
	MaxPerRule  int
	// DisableLeaderLock runs every tick without the advisory lock. Tests
	// use it to prove the claims alone keep notifications exactly once.
	DisableLeaderLock bool
}

// New builds a loop. consoleURL is used as given; pass
// issues.NormalizeConsoleURL of the configured URL.
func New(db *sqlx.DB, svc *issues.Service, store AlertStore, notifier Notifier, gate Gate, consoleURL string) *Loop {
	return &Loop{
		db: db, svc: svc, alerts: store, notifier: notifier, gate: gate,
		consoleURL:  strings.TrimRight(consoleURL, "/"),
		Now:         time.Now,
		Interval:    DefaultInterval,
		Lookback:    DefaultLookback,
		IngestLag:   DefaultIngestLag,
		TickTimeout: DefaultTickTimeout,
		MaxPerRule:  DefaultMaxPerRule,
	}
}

// Run ticks until ctx ends.
func (l *Loop) Run(ctx context.Context) {
	logger.Info("issues: alerts loop started")
	ticker := time.NewTicker(l.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := l.Tick(ctx); err != nil && !errors.Is(err, ErrNotLeader) && ctx.Err() == nil {
				logger.WithError(err).Warn("issues: alerts pass failed")
			}
		}
	}
}

// Tick runs one pass under the leader lock: a transaction-scoped advisory
// lock (the sandbox reconciler's mechanism), held until the pass ends and
// released when the transaction does, even if the pass fails.
func (l *Loop) Tick(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, l.TickTimeout)
	defer cancel()
	if !l.DisableLeaderLock {
		tx, err := l.db.BeginTxx(ctx, nil)
		if err != nil {
			return fmt.Errorf("issuealerts: begin: %w", err)
		}
		defer func() { _ = tx.Rollback() }()
		var locked bool
		if err := tx.GetContext(ctx, &locked, `SELECT pg_try_advisory_xact_lock(hashtext($1))`, LockKey); err != nil {
			return fmt.Errorf("issuealerts: lock: %w", err)
		}
		if !locked {
			return ErrNotLeader
		}
	}
	return l.RunOnce(ctx)
}

// RunOnce runs one pass over every tenant with recent errors, without the
// lock.
func (l *Loop) RunOnce(ctx context.Context) error {
	now := l.Now().UTC()
	from := now.Add(-l.Lookback - l.IngestLag)
	tenants, err := l.svc.CH().TenantsWithErrors(ctx, from, now)
	if err != nil {
		return err
	}
	var firstErr error
	for _, tenantID := range tenants {
		if err := l.processTenant(ctx, tenantID, now); err != nil {
			logger.WithFields("tenant", tenantID).WithError(err).Warn("issues: alerts pass failed for tenant")
			if firstErr == nil {
				firstErr = err
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return firstErr
}

// pending is one claimed notification to send.
type pending struct {
	rule    *alerts.AlertRuleRecord
	eventID string
	kind    string // issue.new, issue.regressed, issue.spike
	group   issues.GroupSeen
	// window is what group.Count covers, for the message.
	window time.Duration
}

func (l *Loop) processTenant(ctx context.Context, tenantID string, now time.Time) error {
	allowed, err := l.gate(ctx, tenantID)
	if err != nil {
		return fmt.Errorf("feature check: %w", err)
	}
	if !allowed {
		// Not on a plan with alerts: no registry upkeep either. When the
		// tenant comes back the gap re-seeds the registry silently.
		return nil
	}
	ch, pg := l.svc.CH(), l.svc.PG()

	rules, err := l.alerts.ListEnabledRulesByMetricPrefix(ctx, tenantID, alerts.IssueMetricPrefix)
	if err != nil {
		return fmt.Errorf("rules: %w", err)
	}
	byMetric := map[string][]*alerts.AlertRuleRecord{}
	for _, r := range rules {
		if r.TenantID != tenantID {
			continue // never act on another tenant's rule
		}
		byMetric[r.Metric] = append(byMetric[r.Metric], r)
	}

	window := l.Lookback + l.IngestLag
	from := now.Add(-window)
	groups, err := ch.ScanGroups(ctx, tenantID, from, from, now, true, issues.MaxScanGroups)
	if err != nil {
		return err
	}
	states, err := pg.GetStates(ctx, tenantID, fingerprints(groups))
	if err != nil {
		return fmt.Errorf("states: %w", err)
	}

	var out []pending

	// New: register the window's groups. A tenant's first pass seeds the
	// registry from the whole retention instead and notifies nothing, so a
	// tenant's backlog never arrives as a flood of "new" alerts.
	scannedTo, err := pg.RegistryScannedTo(ctx, tenantID)
	if err != nil {
		return fmt.Errorf("registry: %w", err)
	}
	if scannedTo == nil {
		// First pass for this tenant: seed from the whole retention.
		retention := now.Add(-issues.Retention)
		seed, err := ch.ScanGroups(ctx, tenantID, retention, retention, now, false, issues.MaxSeedGroups)
		if err != nil {
			return err
		}
		// The window's deduplicated groups too, in case the seed hit its cap.
		if err := pg.SeedRegistry(ctx, tenantID, append(seed, groups...), now); err != nil {
			return fmt.Errorf("seed registry: %w", err)
		}
		logger.WithFields("tenant", tenantID, "groups", len(seed)).
			Info("issues: first-seen registry seeded without notifying")
	} else {
		// A gap: the last pass ended before this window starts. A tenant
		// that was quiet (no visit without errors), skipped by the gate, or
		// a stopped loop all look alike here. Register what happened in the
		// unread stretch silently, since it is not news any more; groups
		// first seen in the current window still notify.
		if scannedTo.Before(from) {
			gapFrom := scannedTo.Add(-l.IngestLag)
			if retention := now.Add(-issues.Retention); gapFrom.Before(retention) {
				gapFrom = retention
			}
			gap, err := ch.ScanGroups(ctx, tenantID, gapFrom, gapFrom, from, false, issues.MaxSeedGroups)
			if err != nil {
				return err
			}
			if len(gap) > 0 {
				if err := pg.SeedRegistry(ctx, tenantID, gap, *scannedTo); err != nil {
					return fmt.Errorf("fill registry gap: %w", err)
				}
				logger.WithFields("tenant", tenantID, "groups", len(gap), "since", scannedTo.UTC()).
					Info("issues: registry gap filled without notifying")
			}
		}
		claimed, err := l.registerAndClaimNew(ctx, tenantID, now, groups, states, byMetric[alerts.IssueMetricNew], window)
		if err != nil {
			return err
		}
		out = append(out, claimed...)
	}

	// Regressed: a resolved issue with an occurrence after it was resolved,
	// once per regression episode (fingerprint and resolved_at).
	for _, rule := range byMetric[alerts.IssueMetricRegressed] {
		for _, g := range groups {
			st, ok := states[g.Fingerprint]
			if !ok || st.Status != issues.StatusResolved || st.ResolvedAt == nil ||
				!g.LastSeen.After(*st.ResolvedAt) || issues.Muted(&st, now) {
				continue
			}
			p, ok, err := l.claim(ctx, l.db, rule, alerts.IssueSubjectRegressed(g.Fingerprint, *st.ResolvedAt), g, window, now)
			if err != nil {
				return err
			}
			if ok {
				out = append(out, p)
			}
		}
	}

	// Spike: the list's spike rule over the rule's window, at most once an
	// hour per issue.
	spikes, err := l.claimSpikes(ctx, tenantID, now, byMetric[alerts.IssueMetricSpike])
	if err != nil {
		return err
	}
	out = append(out, spikes...)

	l.deliver(ctx, tenantID, now, out)
	return nil
}

// registerAndClaimNew inserts the window's groups into the registry and,
// in the same transaction, claims an issue.new event per new group and
// enabled rule.
func (l *Loop) registerAndClaimNew(ctx context.Context, tenantID string, now time.Time, groups []issues.GroupSeen,
	states map[string]issues.IssueState, rules []*alerts.AlertRuleRecord, window time.Duration) ([]pending, error) {
	tx, err := l.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	newFps, err := issues.RegisterGroups(ctx, tx, tenantID, groups)
	if err != nil {
		return nil, fmt.Errorf("register groups: %w", err)
	}
	isNew := make(map[string]bool, len(newFps))
	for _, fp := range newFps {
		isNew[fp] = true
	}
	var out []pending
	for _, rule := range rules {
		for _, g := range groups { // busiest first
			if !isNew[g.Fingerprint] {
				continue
			}
			if st, ok := states[g.Fingerprint]; ok && issues.Muted(&st, now) {
				continue
			}
			p, ok, err := l.claim(ctx, tx, rule, alerts.IssueSubjectNew(g.Fingerprint), g, window, now)
			if err != nil {
				return nil, err
			}
			if ok {
				out = append(out, p)
			}
		}
	}
	if err := issues.AdvanceRegistry(ctx, tx, tenantID, now); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

// spikeWindow is a spike rule's window: its duration, default an hour,
// clamped to [5 minutes, 7 days].
func spikeWindow(rule *alerts.AlertRuleRecord) time.Duration {
	d := time.Duration(rule.DurationSeconds) * time.Second
	if d <= 0 {
		d = alerts.DefaultSpikeWindowSeconds * time.Second
	}
	if d < minSpikeWindow {
		d = minSpikeWindow
	}
	if d > maxSpikeWindow {
		d = maxSpikeWindow
	}
	return d
}

func (l *Loop) claimSpikes(ctx context.Context, tenantID string, now time.Time, rules []*alerts.AlertRuleRecord) ([]pending, error) {
	if len(rules) == 0 {
		return nil, nil
	}
	ch, pg := l.svc.CH(), l.svc.PG()
	type read struct {
		groups []issues.GroupSeen
		states map[string]issues.IssueState
		first  map[string]time.Time
	}
	reads := map[time.Duration]read{}
	var out []pending
	for _, rule := range rules {
		d := spikeWindow(rule)
		r, ok := reads[d]
		if !ok {
			groups, err := ch.ScanGroups(ctx, tenantID, now.Add(-2*d), now.Add(-d), now, true, issues.MaxScanGroups)
			if err != nil {
				return nil, err
			}
			fps := fingerprints(groups)
			states, err := pg.GetStates(ctx, tenantID, fps)
			if err != nil {
				return nil, err
			}
			first, err := pg.RegistryFirstSeen(ctx, tenantID, fps)
			if err != nil {
				return nil, err
			}
			r = read{groups, states, first}
			reads[d] = r
		}
		for _, g := range r.groups {
			firstSeen := g.FirstSeen
			if t, ok := r.first[g.Fingerprint]; ok && t.Before(firstSeen) {
				firstSeen = t
			}
			isNew := !firstSeen.Before(now.Add(-d))
			if !issues.SpikeAlert(g.Count, g.PreviousCount, int64(rule.Threshold), isNew) {
				continue
			}
			if st, ok := r.states[g.Fingerprint]; ok && issues.Muted(&st, now) {
				continue
			}
			p, ok, err := l.claim(ctx, l.db, rule, alerts.IssueSubjectSpike(g.Fingerprint, now), g, d, now)
			if err != nil {
				return nil, err
			}
			if ok {
				out = append(out, p)
			}
		}
	}
	return out, nil
}

// claim inserts the one-shot alert event for a subject. Issue events are
// stored resolved: they record a notification, nothing later resolves them,
// and they must not count as firing (see GetAlertsSummary).
func (l *Loop) claim(ctx context.Context, q sqlx.QueryerContext, rule *alerts.AlertRuleRecord, subject string,
	g issues.GroupSeen, window time.Duration, now time.Time) (pending, bool, error) {
	ev := &alerts.AlertEventRecord{
		ID:          uuid.New().String(),
		TenantID:    rule.TenantID,
		AlertRuleID: rule.ID,
		Status:      "resolved",
		MetricValue: float64(g.Count),
		Threshold:   rule.Threshold,
		FiredAt:     now,
		Subject:     subject,
	}
	ev.ResolvedAt.Time, ev.ResolvedAt.Valid = now, true
	ok, err := alerts.ClaimAlertEventWith(ctx, q, ev)
	if err != nil {
		return pending{}, false, fmt.Errorf("claim %s: %w", subject, err)
	}
	return pending{rule: rule, eventID: ev.ID, kind: rule.Metric, group: g, window: window}, ok, nil
}

// deliver sends the claimed notifications: individually up to MaxPerRule
// per rule, the rest as one summary per rule. Each individual notification
// that reached a target is written to the issue's timeline.
func (l *Loop) deliver(ctx context.Context, tenantID string, now time.Time, out []pending) {
	if len(out) == 0 {
		return
	}
	users := l.users(ctx, tenantID, now, out)
	sent := map[string]int{}
	overflow := map[string][]pending{}
	for _, p := range out {
		if sent[p.rule.ID] >= l.MaxPerRule {
			overflow[p.rule.ID] = append(overflow[p.rule.ID], p)
			continue
		}
		sent[p.rule.ID]++
		u, hasUsers := users[p.group.Fingerprint]
		delivered := l.notifier.NotifyDetails(ctx, p.rule, l.details(p, u, hasUsers))
		if err := l.alerts.RecordDelivery(ctx, p.eventID, delivered, float64(p.group.Count)); err != nil {
			logger.WithError(err).Warn("issues: could not record an alert delivery")
		}
		if delivered == 0 {
			continue
		}
		if err := l.svc.PG().InsertActivity(ctx, tenantID, p.group.Fingerprint, issues.IssueActivity{
			Actor: "system", Action: timelineAction(p.kind), Note: p.rule.Name,
		}); err != nil {
			logger.WithError(err).Warn("issues: could not write the alert to the timeline")
		}
		if p.kind == alerts.IssueMetricNew {
			if err := l.svc.PG().MarkFirstNotified(ctx, tenantID, p.group.Fingerprint); err != nil {
				logger.WithError(err).Warn("issues: could not mark an issue notified")
			}
		}
	}
	for _, rest := range overflow {
		rule := rest[0].rule
		d := alerts.Details{
			Headline: fmt.Sprintf("%d more %s", len(rest), pluralKind(rest[0].kind, len(rest))),
			Data:     map[string]any{"kind": rest[0].kind, "more": len(rest)},
		}
		if l.consoleURL != "" {
			d.Link = l.consoleURL + "/observability/issues"
			d.Data["url"] = d.Link
		}
		l.notifier.NotifyDetails(ctx, rule, d)
	}
}

// users reads users per notified group, over the longest window among
// them. It is one extra read and only runs when something is sent; a
// failure leaves users out.
func (l *Loop) users(ctx context.Context, tenantID string, now time.Time, out []pending) map[string]int64 {
	var longest time.Duration
	set := map[string]bool{}
	for _, p := range out {
		set[p.group.Fingerprint] = true
		if p.window > longest {
			longest = p.window
		}
	}
	fps := make([]string, 0, len(set))
	for fp := range set {
		fps = append(fps, fp)
	}
	sort.Strings(fps)
	m, err := l.svc.GroupUsersIn(ctx, tenantID, now.Add(-longest), now, fps)
	if err != nil {
		return nil
	}
	return m
}

func (l *Loop) details(p pending, users int64, hasUsers bool) alerts.Details {
	g := p.group
	title := issues.NotificationText(g.Title)
	if title == "" {
		title = issues.NotificationText(g.Signature)
	}
	d := alerts.Details{Subject: title}
	switch p.kind {
	case alerts.IssueMetricNew:
		d.Headline = "New issue"
	case alerts.IssueMetricRegressed:
		d.Headline = "Issue regressed"
	case alerts.IssueMetricSpike:
		d.Headline = "Issue spiking"
	default:
		d.Headline = "Issue alert"
	}
	events := strconv.FormatInt(g.Count, 10) + " in the last " + formatWindow(p.window)
	d.Fields = append(d.Fields, alerts.DetailField{Name: "Events", Value: events})
	if p.kind == alerts.IssueMetricSpike {
		d.Fields = append(d.Fields, alerts.DetailField{Name: "Window before", Value: strconv.FormatInt(g.PreviousCount, 10)})
	}
	if hasUsers {
		d.Fields = append(d.Fields, alerts.DetailField{Name: "Users", Value: strconv.FormatInt(users, 10)})
	}
	if g.Provider != "" {
		d.Fields = append(d.Fields, alerts.DetailField{Name: "Provider", Value: issues.NotificationText(g.Provider)})
	}
	if g.Model != "" {
		d.Fields = append(d.Fields, alerts.DetailField{Name: "Model", Value: issues.NotificationText(g.Model)})
	}
	data := map[string]any{
		"kind":           p.kind,
		"fingerprint":    g.Fingerprint,
		"title":          title,
		"events":         g.Count,
		"window_seconds": int64(p.window / time.Second),
	}
	if p.kind == alerts.IssueMetricSpike {
		data["previous_events"] = g.PreviousCount
	}
	if hasUsers {
		data["users"] = users
	}
	if g.Provider != "" {
		data["provider"] = issues.NotificationText(g.Provider)
	}
	if g.Model != "" {
		data["model"] = issues.NotificationText(g.Model)
	}
	if l.consoleURL != "" {
		d.Link = l.consoleURL + "/observability/issues/" + g.Fingerprint
		data["url"] = d.Link
	}
	d.Data = data
	return d
}

func timelineAction(kind string) string {
	switch kind {
	case alerts.IssueMetricRegressed:
		return issues.ActionAlertRegressed
	case alerts.IssueMetricSpike:
		return issues.ActionAlertSpike
	default:
		return issues.ActionAlertNew
	}
}

func pluralKind(kind string, n int) string {
	noun := "issues"
	if n == 1 {
		noun = "issue"
	}
	switch kind {
	case alerts.IssueMetricNew:
		return "new " + noun
	case alerts.IssueMetricRegressed:
		return "regressed " + noun
	case alerts.IssueMetricSpike:
		return "spiking " + noun
	}
	return noun
}

func formatWindow(d time.Duration) string {
	switch {
	case d >= 24*time.Hour && d%(24*time.Hour) == 0:
		n := int(d / (24 * time.Hour))
		if n == 1 {
			return "day"
		}
		return strconv.Itoa(n) + " days"
	case d >= time.Hour && d%time.Hour == 0:
		n := int(d / time.Hour)
		if n == 1 {
			return "hour"
		}
		return strconv.Itoa(n) + " hours"
	default:
		return strconv.Itoa(int(d.Round(time.Minute)/time.Minute)) + " minutes"
	}
}

func fingerprints(groups []issues.GroupSeen) []string {
	out := make([]string, 0, len(groups))
	for _, g := range groups {
		out = append(out, g.Fingerprint)
	}
	return out
}
