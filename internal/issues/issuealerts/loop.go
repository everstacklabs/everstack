// Package issuealerts runs issue alerts: issue.new, issue.regressed and
// issue.spike. They are event-driven, so the polling alert evaluator skips
// them (alerts.isEventDrivenMetric); this loop finds the events, claims an
// alert event for each, and only then notifies.
//
// The registry and queued notifications commit together. Workers lease one
// send at a time. If a worker dies after the receiver accepts the message
// and before the database records delivery, the message may be repeated.
package issuealerts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	alerts.RuleLister
	ListEnabledRulesByMetricPrefix(ctx context.Context, tenantID, prefix string) ([]*alerts.AlertRuleRecord, error)
	GetAlertRule(ctx context.Context, id, tenantID string) (*alerts.AlertRuleRecord, error)
	RecordDelivery(ctx context.Context, eventID string, delivered int, metricValue float64) error
}

// Notifier delivers a details notification to a rule's targets and returns
// how many targets took it.
type Notifier interface {
	NotifyDetails(ctx context.Context, rule *alerts.AlertRuleRecord, d alerts.Details) int
}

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
	// DefaultTickTimeout bounds discovery and delivery separately for each tenant.
	DefaultTickTimeout = 50 * time.Second
	// DefaultMaxPerRule caps individual notifications per rule per pass;
	// the rest go out as one summary.
	DefaultMaxPerRule = 20
	// LockKey names the advisory lock.
	LockKey = "issues-alerts-loop"
	// maxSpikeWindow keeps the window and the one before it well inside
	// the trace store's retention.
	maxSpikeWindow = 24 * time.Hour
	minSpikeWindow = 5 * time.Minute
)

// Loop is the issue alerts loop.
type Loop struct {
	db       *sqlx.DB
	svc      *issues.Service
	alerts   AlertStore
	notifier Notifier
	gate     alerts.TenantGate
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
func New(db *sqlx.DB, svc *issues.Service, store AlertStore, notifier Notifier, gate alerts.TenantGate, consoleURL string) *Loop {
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
	scanCtx, cancel := context.WithTimeout(ctx, l.TickTimeout)
	tenants, scanErr := l.svc.CH().TenantsWithErrors(scanCtx, from, now)
	cancel()
	pendingTenants, queueErr := alerts.PendingIssueTenants(ctx, l.db)
	passErr := errors.Join(scanErr, queueErr, alerts.PruneIssueEvents(ctx, l.db, 30*24*time.Hour, 1000))
	active := map[string]bool{}
	for _, tenant := range pendingTenants {
		active[tenant] = false
	}
	for _, tenant := range tenants {
		active[tenant] = true
	}
	for tenant, scan := range active {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := l.runTenant(ctx, tenant, scan, now); err != nil {
			logger.WithFields("tenant", tenant).WithError(err).Warn("issues: alerts pass failed for tenant")
			passErr = errors.Join(passErr, err)
		}
	}
	return passErr
}

func (l *Loop) runTenant(ctx context.Context, tenant string, scan bool, now time.Time) error {
	ctx = alerts.WithEntitlementPass(ctx)
	scanCtx, cancel := context.WithTimeout(ctx, l.TickTimeout)
	defer cancel()
	allowed, err := l.gate(scanCtx, tenant)
	if err != nil || !allowed {
		return err
	}
	if scan {
		err = l.processTenant(scanCtx, tenant, now)
	}
	cancel()
	// Give delivery its own budget even when the scan exhausted its time.
	sendCtx, stop := context.WithTimeout(ctx, l.TickTimeout)
	defer stop()
	return errors.Join(err, l.deliver(sendCtx, tenant))
}

// activeIssueRules applies the plan selection across all categories before
// selecting the issue metrics used for discovery and queued delivery.
func (l *Loop) activeIssueRules(ctx context.Context, tenantID string) (map[string]*alerts.AlertRuleRecord, error) {
	rules, err := l.alerts.ListEnabledRulesByMetricPrefix(ctx, tenantID, alerts.IssueMetricPrefix)
	if err != nil {
		return nil, err
	}
	byMetric := map[string]*alerts.AlertRuleRecord{}
	for _, r := range rules {
		effective, err := alerts.RuleEffective(ctx, l.alerts, r)
		if err != nil {
			return nil, err
		}
		if !effective {
			continue
		}
		if r.TenantID == tenantID && r.BuiltinKey.Valid && r.BuiltinKey.String == strings.Replace(r.Metric, ".", "_", 1) {
			byMetric[r.Metric] = r
		}
	}
	return byMetric, nil
}

func (l *Loop) processTenant(ctx context.Context, tenantID string, now time.Time) error {
	ch, pg := l.svc.CH(), l.svc.PG()
	byMetric, err := l.activeIssueRules(ctx, tenantID)
	if err != nil {
		return err
	}
	window := l.Lookback + l.IngestLag
	from := now.Add(-window)
	scannedTo, err := pg.RegistryScannedTo(ctx, tenantID)
	if err != nil {
		return err
	}
	tx, err := l.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Seed only history before the live window. Stream every fingerprint
	// before advancing the cursor, including on the tenant's first pass.
	historyFrom := now.Add(-issues.Retention)
	if scannedTo != nil && scannedTo.Add(-l.IngestLag).After(historyFrom) {
		historyFrom = scannedTo.Add(-l.IngestLag)
	}
	if (scannedTo == nil || scannedTo.Before(from)) && historyFrom.Before(from) {
		err := ch.VisitRegistryGroups(ctx, tenantID, historyFrom, from, false, issues.MaxSeedGroups, func(groups []issues.GroupSeen) error {
			return issues.SeedRegistryBatch(ctx, tx, tenantID, groups)
		})
		if err != nil {
			return err
		}
	}

	batch := newDeliveryBatch()
	err = ch.VisitRegistryGroups(ctx, tenantID, from, now, true, issues.MaxScanGroups, func(groups []issues.GroupSeen) error {
		newFPs, err := issues.RegisterGroups(ctx, tx, tenantID, groups)
		if err != nil {
			return err
		}
		if len(byMetric) == 0 {
			return nil
		}
		fresh := map[string]bool{}
		for _, fp := range newFPs {
			fresh[fp] = true
		}
		states, err := issues.ReadStates(ctx, tx, tenantID, fingerprints(groups))
		if err != nil {
			return err
		}
		for _, g := range groups {
			st := states[g.Fingerprint]
			if issues.Muted(&st, now) {
				continue
			}
			if r := byMetric[alerts.IssueMetricNew]; r != nil && fresh[g.Fingerprint] {
				if err := l.queue(ctx, tx, batch, now, r, alerts.IssueSubjectNew(g.Fingerprint), g, window); err != nil {
					return err
				}
			}
			if r := byMetric[alerts.IssueMetricRegressed]; r != nil && st.Status == issues.StatusResolved && st.ResolvedAt != nil && g.LastSeen.After(*st.ResolvedAt) {
				if err := l.queue(ctx, tx, batch, now, r, alerts.IssueSubjectRegressed(g.Fingerprint, *st.ResolvedAt), g, window); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := issues.AdvanceRegistry(ctx, tx, tenantID, now); err != nil {
		return err
	}
	if err := l.finishBatch(ctx, tx, batch, tenantID, window, now); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if rule := byMetric[alerts.IssueMetricSpike]; rule != nil {
		return l.claimSpikes(ctx, rule, now)
	}
	return nil
}

// One batch covers one tenant and time window. Hold details only for
// individual sends so exact user counts take a single ClickHouse query.
type deliveryBatch struct {
	counts     map[*alerts.AlertRuleRecord]int
	individual []queuedIssue
}

type queuedIssue struct {
	id, fingerprint string
	details         alerts.Details
}

func newDeliveryBatch() *deliveryBatch {
	return &deliveryBatch{counts: make(map[*alerts.AlertRuleRecord]int)}
}

func (l *Loop) queue(ctx context.Context, tx *sqlx.Tx, batch *deliveryBatch, now time.Time, rule *alerts.AlertRuleRecord, subject string, g issues.GroupSeen, window time.Duration) error {
	count := batch.counts[rule]
	// A registry row already deduplicates a new issue. Regressions and
	// spikes still need an episode key when included in an overflow summary.
	if rule.Metric == alerts.IssueMetricNew && count >= l.MaxPerRule {
		batch.counts[rule]++
		return nil
	}
	id, err := claim(ctx, tx, rule, subject, float64(g.Count), now)
	if err != nil || id == "" {
		return err
	}
	batch.counts[rule]++
	if count < l.MaxPerRule {
		batch.individual = append(batch.individual, queuedIssue{id: id, fingerprint: g.Fingerprint, details: l.details(rule.Metric, g, window)})
	}
	return nil
}

func (l *Loop) finishBatch(ctx context.Context, tx *sqlx.Tx, batch *deliveryBatch, tenantID string, window time.Duration, now time.Time) error {
	for rule, count := range batch.counts {
		if err := l.queueSummary(ctx, tx, rule, count, now); err != nil {
			return err
		}
	}
	if len(batch.individual) == 0 {
		return nil
	}
	fps := make([]string, 0, len(batch.individual))
	for _, issue := range batch.individual {
		fps = append(fps, issue.fingerprint)
	}
	read, stop := context.WithTimeout(ctx, 2*time.Second)
	users, readErr := l.svc.GroupUsersIn(read, tenantID, now.Add(-window), now, fps)
	stop()
	for _, issue := range batch.individual {
		d := issue.details
		if n, ok := users[issue.fingerprint]; readErr == nil && ok {
			d.Data["users"] = n
			d.Fields = append(d.Fields, alerts.DetailField{Name: "Users", Value: strconv.FormatInt(n, 10)})
		}
		if err := alerts.QueueIssueDelivery(ctx, tx, issue.id, d); err != nil {
			return err
		}
	}
	return nil
}

func (l *Loop) queueSummary(ctx context.Context, tx *sqlx.Tx, rule *alerts.AlertRuleRecord, count int, now time.Time) error {
	more := count - l.MaxPerRule
	if more <= 0 {
		return nil
	}
	d := alerts.Details{Headline: fmt.Sprintf("%d more %s", more, pluralKind(rule.Metric, more)), Data: map[string]any{"kind": rule.Metric, "more": more}}
	if l.consoleURL != "" {
		d.Link = l.consoleURL + "/observability/issues"
		d.Data["url"] = d.Link
	}
	id, err := claim(ctx, tx, rule, "issue_summary:"+uuid.NewString(), float64(more), now)
	if err != nil || id == "" {
		return err
	}
	return alerts.QueueIssueDelivery(ctx, tx, id, d)
}

// spikeWindow is a spike rule's window: its duration, default an hour,
// clamped to [5 minutes, 24 hours].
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

func (l *Loop) claimSpikes(ctx context.Context, rule *alerts.AlertRuleRecord, now time.Time) error {
	tenantID, d := rule.TenantID, spikeWindow(rule)
	groups, err := l.svc.CH().ScanGroups(ctx, tenantID, now.Add(-2*d), now.Add(-d), now, true, issues.MaxScanGroups)
	if err != nil {
		return err
	}
	fps := fingerprints(groups)
	states, err := l.svc.PG().GetStates(ctx, tenantID, fps)
	if err != nil {
		return err
	}
	first, err := l.svc.PG().RegistryFirstSeen(ctx, tenantID, fps)
	if err != nil {
		return err
	}
	tx, err := l.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	batch := newDeliveryBatch()
	for _, g := range groups {
		at := g.FirstSeen
		if earlier, ok := first[g.Fingerprint]; ok && earlier.Before(at) {
			at = earlier
		}
		st := states[g.Fingerprint]
		if issues.Muted(&st, now) || !issues.SpikeAlert(g.Count, g.PreviousCount, int64(rule.Threshold), !at.Before(now.Add(-d))) {
			continue
		}
		if err := l.queue(ctx, tx, batch, now, rule, alerts.IssueSubjectSpike(g.Fingerprint, now), g, d); err != nil {
			return err
		}
	}
	if err := l.finishBatch(ctx, tx, batch, tenantID, d, now); err != nil {
		return err
	}
	return tx.Commit()
}

func claim(ctx context.Context, tx *sqlx.Tx, rule *alerts.AlertRuleRecord, subject string, value float64, now time.Time) (string, error) {
	ev := &alerts.AlertEventRecord{ID: uuid.NewString(), TenantID: rule.TenantID, AlertRuleID: rule.ID, Subject: subject, Status: "resolved", MetricValue: value, Threshold: rule.Threshold, FiredAt: now}
	ev.ResolvedAt.Time, ev.ResolvedAt.Valid = now, true
	ok, err := alerts.ClaimAlertEventWith(ctx, tx, ev)
	if !ok || err != nil {
		return "", err
	}
	return ev.ID, nil
}

func (l *Loop) deliver(ctx context.Context, tenantID string) error {
	for i := 0; i < 3*(l.MaxPerRule+1) && ctx.Err() == nil; i++ {
		ev, err := alerts.NextIssueDelivery(ctx, l.db, tenantID)
		if err != nil || ev == nil {
			return err
		}
		if err := l.send(ctx, tenantID, ev); err != nil {
			return err
		}
	}
	return nil
}

func (l *Loop) send(ctx context.Context, tenantID string, ev *alerts.IssueDelivery) error {
	// Finish this leased attempt even if the tenant's pass ends mid-send.
	attempt, cancel := context.WithTimeout(context.WithoutCancel(ctx), 12*time.Second)
	defer cancel()
	rule, err := l.alerts.GetAlertRule(attempt, ev.AlertRuleID, tenantID)
	if err != nil || rule == nil || !rule.Enabled || (rule.MutedUntil.Valid && rule.MutedUntil.Time.After(l.Now())) {
		return err
	}
	effective, err := alerts.RuleEffective(attempt, l.alerts, rule)
	if err != nil || !effective {
		return err
	}
	var d alerts.Details
	if err := json.Unmarshal(ev.Payload, &d); err != nil {
		return err
	}
	fp := alerts.IssueFingerprintFromSubject(ev.Subject)
	if fp != "" {
		st, err := l.svc.PG().GetState(attempt, tenantID, fp)
		if err != nil || issues.Muted(st, l.Now()) {
			return err
		}

	}
	d.EventID = ev.ID
	delivered := l.notifier.NotifyDetails(attempt, rule, d)
	receipt, stop := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer stop()
	if err := l.alerts.RecordDelivery(receipt, ev.ID, delivered, ev.MetricValue); err != nil {
		return err
	}
	if delivered == 0 || fp == "" {
		return nil
	}
	if err := l.svc.PG().InsertActivity(receipt, tenantID, fp, issues.IssueActivity{Actor: "system", Action: timelineAction(rule.Metric), Note: rule.Name}); err != nil {
		return err
	}
	if rule.Metric == alerts.IssueMetricNew {
		return l.svc.PG().MarkFirstNotified(receipt, tenantID, fp)
	}
	return nil
}

func (l *Loop) details(kind string, g issues.GroupSeen, window time.Duration) alerts.Details {
	title := issues.NotificationText(g.Title)
	if title == "" {
		title = issues.NotificationText(g.Signature)
	}
	d := alerts.Details{Subject: title}
	switch kind {
	case alerts.IssueMetricNew:
		d.Headline = "New issue"
	case alerts.IssueMetricRegressed:
		d.Headline = "Issue regressed"
	case alerts.IssueMetricSpike:
		d.Headline = "Issue spiking"
	default:
		d.Headline = "Issue alert"
	}
	events := strconv.FormatInt(g.Count, 10) + " in the last " + formatWindow(window)
	d.Fields = append(d.Fields, alerts.DetailField{Name: "Events", Value: events})
	if kind == alerts.IssueMetricSpike {
		d.Fields = append(d.Fields, alerts.DetailField{Name: "Window before", Value: strconv.FormatInt(g.PreviousCount, 10)})
	}
	if g.Provider != "" {
		d.Fields = append(d.Fields, alerts.DetailField{Name: "Provider", Value: issues.NotificationText(g.Provider)})
	}
	if g.Model != "" {
		d.Fields = append(d.Fields, alerts.DetailField{Name: "Model", Value: issues.NotificationText(g.Model)})
	}
	data := map[string]any{
		"kind":           kind,
		"fingerprint":    g.Fingerprint,
		"title":          title,
		"events":         g.Count,
		"window_seconds": int64(window / time.Second),
	}
	if kind == alerts.IssueMetricSpike {
		data["previous_events"] = g.PreviousCount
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
