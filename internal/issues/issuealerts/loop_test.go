package issuealerts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"

	"github.com/everstacklabs/everstack/internal/alerts"
	"github.com/everstacklabs/everstack/internal/issues"
)

// Integration tests for the issue alerts loop, against ClickHouse and
// PostgreSQL:
//
//	EVS_TEST_POSTGRES_DSN=postgres://postgres:postgres@127.0.0.1:5432/postgres?sslmode=disable \
//	EVS_TRACES_TEST_CLICKHOUSE_DSN=clickhouse://default:@127.0.0.1:9000/default \
//	  go test ./internal/issues/issuealerts/

var pgMigrations = []string{
	"alert_rules_2*",
	"alert_notification_targets_2*",
	"alert_rule_targets_2*",
	"alert_events_2*",
	"alert_destination_credentials_2*",
	"alert_events_subject_*",
	"alert_delivery_limits_*",
	"issue_states_2*",
	"issue_activity_2*",
	"issue_activity_actor_display_*",
	"issue_labels_*",
	"issue_comments_*",
	"issue_github_links_*",
	"issue_groups_*",
}

func migrationsDir(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("no caller")
	}
	return filepath.Join(filepath.Dir(file), "..", "..", "database", "migrations", "sql", "postgres")
}

func openPG(t *testing.T) *sqlx.DB {
	t.Helper()
	dsn := os.Getenv("EVS_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set EVS_TEST_POSTGRES_DSN and EVS_TRACES_TEST_CLICKHOUSE_DSN")
	}
	base, err := sqlx.Connect("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "issuealerts_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := base.Exec(`CREATE SCHEMA ` + schema); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(dsn)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := sqlx.Connect("pgx", u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Close()
		_, _ = base.Exec(`DROP SCHEMA ` + schema + ` CASCADE`)
		base.Close()
	})
	if _, err := db.Exec(`CREATE TABLE channel_configs (id UUID PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	for _, pattern := range pgMigrations {
		matches, err := filepath.Glob(filepath.Join(migrationsDir(t), pattern, "up.sql"))
		if err != nil || len(matches) != 1 {
			t.Fatalf("migration %s: %v %v", pattern, matches, err)
		}
		data, err := os.ReadFile(matches[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(data)); err != nil {
			t.Fatalf("migration %s: %v", pattern, err)
		}
	}
	return db
}

func openCH(t *testing.T) clickhouse.Conn {
	t.Helper()
	dsn := os.Getenv("EVS_TRACES_TEST_CLICKHOUSE_DSN")
	if dsn == "" {
		t.Skip("set EVS_TEST_POSTGRES_DSN and EVS_TRACES_TEST_CLICKHOUSE_DSN")
	}
	ctx := context.Background()
	opts, err := clickhouse.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := clickhouse.Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	db := "issuealerts_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	if err := admin.Exec(ctx, "CREATE DATABASE "+db); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = admin.Exec(context.Background(), "DROP DATABASE IF EXISTS "+db)
		admin.Close()
	})
	for _, ddl := range []string{
		`CREATE TABLE ` + db + `.otel_traces (
			Timestamp DateTime64(9),
			TraceId String,
			SpanId String,
			ParentSpanId String,
			SpanName LowCardinality(String),
			ServiceName LowCardinality(String),
			ResourceAttributes Map(LowCardinality(String), String),
			SpanAttributes Map(LowCardinality(String), String),
			Duration Int64,
			StatusCode LowCardinality(String),
			StatusMessage String
		) ENGINE = MergeTree ORDER BY (ServiceName, Timestamp)`,
		`CREATE TABLE ` + db + `.otel_custom_observations (
			TenantId String,
			ObservationId String,
			TraceId String,
			ParentObservationId String,
			Name String,
			StartTime DateTime64(9),
			Duration Int64,
			Level LowCardinality(String),
			StatusMessage String,
			Model String,
			Metadata String
		) ENGINE = MergeTree ORDER BY StartTime`,
	} {
		if err := admin.Exec(ctx, ddl); err != nil {
			t.Fatal(err)
		}
	}
	opts.Auth.Database = db
	conn, err := clickhouse.Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

// sent is one notification the fake notifier took.
type sent struct {
	tenant, rule, metric, headline, title, fingerprint string
}

type fakeNotifier struct {
	mu   sync.Mutex
	sent []sent
}

func (f *fakeNotifier) NotifyDetails(_ context.Context, rule *alerts.AlertRuleRecord, d alerts.Details) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	fp, _ := d.Data["fingerprint"].(string)
	f.sent = append(f.sent, sent{tenant: rule.TenantID, rule: rule.ID, metric: rule.Metric, headline: d.Headline, title: d.Subject, fingerprint: fp})
	return 1
}

func (f *fakeNotifier) take() []sent {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.sent
	f.sent = nil
	return out
}

type env struct {
	t        *testing.T
	ch       clickhouse.Conn
	db       *sqlx.DB
	svc      *issues.Service
	store    *alerts.PostgresStore
	notifier *fakeNotifier
	now      time.Time
	allowed  map[string]bool
	mu       sync.Mutex
}

func newEnv(t *testing.T) *env {
	ch, db := openCH(t), openPG(t)
	return &env{
		t: t, ch: ch, db: db,
		svc:      issues.NewService(ch, db),
		store:    alerts.NewPostgresStore(db),
		notifier: &fakeNotifier{},
		// Half past an hour, an hour ago: spike hour buckets are stable.
		now:     time.Now().UTC().Truncate(time.Hour).Add(-30 * time.Minute),
		allowed: map[string]bool{},
	}
}

func (e *env) gate(_ context.Context, tenantID string) (bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.allowed[tenantID], nil
}

func (e *env) allow(tenant string, ok bool) {
	e.mu.Lock()
	e.allowed[tenant] = ok
	e.mu.Unlock()
}

// loop builds a loop at e.now plus offset, without the leader lock.
func (e *env) loop(offset time.Duration) *Loop {
	l := New(e.db, e.svc, e.store, e.notifier, e.gate, "https://console.example.com")
	at := e.now.Add(offset)
	l.Now = func() time.Time { return at }
	l.DisableLeaderLock = true
	return l
}

func (e *env) run(offset time.Duration) {
	e.t.Helper()
	if err := e.loop(offset).RunOnce(context.Background()); err != nil {
		e.t.Fatal(err)
	}
}

// span writes one error span. spanTenant is the span attribute, resTenant
// the resource attribute; either may be empty.
func (e *env) span(ts time.Time, spanTenant, resTenant, msg string) {
	e.t.Helper()
	sa := map[string]string{"llm.provider": "openai", "llm.model": "gpt-4o"}
	if spanTenant != "" {
		sa["tenant.id"] = spanTenant
	}
	ra := map[string]string{}
	if resTenant != "" {
		ra["tenant.id"] = resTenant
	}
	b, err := e.ch.PrepareBatch(context.Background(), `INSERT INTO otel_traces
		(Timestamp, TraceId, SpanId, ParentSpanId, SpanName, ServiceName, ResourceAttributes, SpanAttributes, Duration, StatusCode, StatusMessage)`)
	if err != nil {
		e.t.Fatal(err)
	}
	if err := b.Append(ts, uuid.NewString(), uuid.NewString()[:16], "", "provider.call", "gw", ra, sa, int64(1e9), "STATUS_CODE_ERROR", msg); err != nil {
		e.t.Fatal(err)
	}
	if err := b.Send(); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) errs(tenant, msg string, at time.Time, n int) {
	e.t.Helper()
	for i := 0; i < n; i++ {
		e.span(at.Add(time.Duration(i)*time.Second), tenant, "", msg)
	}
}

// sdkError writes one ERROR-level SDK observation.
func (e *env) sdkError(ts time.Time, tenant, msg string) {
	e.t.Helper()
	b, err := e.ch.PrepareBatch(context.Background(), `INSERT INTO otel_custom_observations
		(TenantId, ObservationId, TraceId, ParentObservationId, Name, StartTime, Duration, Level, StatusMessage, Model, Metadata)`)
	if err != nil {
		e.t.Fatal(err)
	}
	if err := b.Append(tenant, uuid.NewString(), uuid.NewString(), "", "app.handler", ts, int64(1e6), "ERROR", msg, "", "{}"); err != nil {
		e.t.Fatal(err)
	}
	if err := b.Send(); err != nil {
		e.t.Fatal(err)
	}
}

// enable switches a tenant's issue rule on and returns it.
func (e *env) enable(tenant, metric string) *alerts.AlertRuleRecord {
	e.t.Helper()
	ctx := context.Background()
	if _, err := alerts.EnsureIssueRules(ctx, e.store, tenant); err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.db.Exec(`UPDATE alert_rules SET enabled = true WHERE tenant_id = $1 AND metric = $2`, tenant, metric); err != nil {
		e.t.Fatal(err)
	}
	var id string
	if err := e.db.Get(&id, `SELECT id::text FROM alert_rules WHERE tenant_id = $1 AND metric = $2`, tenant, metric); err != nil {
		e.t.Fatal(err)
	}
	r, err := e.store.GetAlertRule(ctx, id, tenant)
	if err != nil || r == nil {
		e.t.Fatal(err)
	}
	return r
}

func titles(s []sent) []string {
	out := make([]string, 0, len(s))
	for _, x := range s {
		out = append(out, x.tenant+"|"+x.metric+"|"+x.title)
	}
	sort.Strings(out)
	return out
}

func (e *env) fingerprintOf(tenant, title string) string {
	e.t.Helper()
	var fp string
	if err := e.db.Get(&fp, `SELECT fingerprint FROM issue_groups WHERE tenant_id = $1 AND title = $2`, tenant, title); err != nil {
		e.t.Fatalf("no registry row for %s %q: %v", tenant, title, err)
	}
	return fp
}

func (e *env) count(q string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.db.Get(&n, q, args...); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// The first pass seeds historical issues and notifies for the current window.
// Subsequent passes notify each new group once, even
// with two loops running the same pass at once (no leader lock).
func TestLoop_BackfillThenNewExactlyOnce(t *testing.T) {
	e := newEnv(t)
	e.allow("tA", true)
	rule := e.enable("tA", alerts.IssueMetricNew)
	for i := 0; i < 5; i++ {
		e.errs("tA", fmt.Sprintf("old failure %c", 'a'+i), e.now.Add(-48*time.Hour), 1)
	}
	for i := 0; i < 3; i++ {
		e.errs("tA", fmt.Sprintf("recent failure %c", 'a'+i), e.now.Add(-5*time.Minute), 2)
	}

	e.run(0)
	if got := titles(e.notifier.take()); strings.Join(got, ",") != "tA|issue.new|recent failure a,tA|issue.new|recent failure b,tA|issue.new|recent failure c" {
		t.Fatalf("first pass = %v", got)
	}
	if n := e.count(`SELECT count(*) FROM issue_groups WHERE tenant_id = 'tA'`); n != 8 {
		t.Fatalf("registry rows after the backfill = %d, want 8", n)
	}
	if n := e.count(`SELECT count(*) FROM alert_events`); n != 3 {
		t.Fatalf("the backfill claimed events: %d", n)
	}

	// Two new failures, and an old one again.
	e.errs("tA", "brand new failure x", e.now.Add(30*time.Second), 3)
	e.errs("tA", "brand new failure y", e.now.Add(40*time.Second), 1)
	e.errs("tA", "old failure a", e.now.Add(45*time.Second), 1)

	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- e.loop(time.Minute).RunOnce(context.Background())
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	got := e.notifier.take()
	want := []string{"tA|issue.new|brand new failure x", "tA|issue.new|brand new failure y"}
	if strings.Join(titles(got), ",") != strings.Join(want, ",") {
		t.Fatalf("new notifications = %v, want %v", titles(got), want)
	}
	for _, s := range got {
		if s.rule != rule.ID || s.headline != "New issue" {
			t.Fatalf("notification %+v", s)
		}
	}
	if n := e.count(`SELECT count(*) FROM alert_events WHERE alert_rule_id = $1 AND status = 'resolved' AND subject LIKE 'new:%'`, rule.ID); n != 5 {
		t.Fatalf("claimed events = %d, want 5", n)
	}
	// The summary does not count them as firing.
	sum, err := e.store.GetAlertsSummary(context.Background(), "tA")
	if err != nil || sum.FiringCount != 0 {
		t.Fatalf("summary firing = %+v %v", sum, err)
	}
	// Each one is on its issue's timeline, under the rule's name.
	fpX := e.fingerprintOf("tA", "brand new failure x")
	acts, err := e.svc.PG().ListActivity(context.Background(), "tA", fpX, 10)
	if err != nil || len(acts) != 1 || acts[0].Action != issues.ActionAlertNew || acts[0].Note != rule.Name {
		t.Fatalf("timeline for x = %+v %v", acts, err)
	}
	if n := e.count(`SELECT count(*) FROM issue_groups WHERE first_notified_at IS NOT NULL`); n != 5 {
		t.Fatalf("first_notified_at set on %d groups, want 5", n)
	}

	// Later passes find nothing new.
	e.run(2 * time.Minute)
	if got := e.notifier.take(); len(got) != 0 {
		t.Fatalf("renotified: %v", titles(got))
	}
}

// A tenant that goes quiet is not visited (the loop only visits tenants
// erroring now), so its registry falls behind. Its next new issue must still
// notify: the gap is not a reason to stay silent about the current window.
func TestLoop_QuietTenantStillGetsNewAlerts(t *testing.T) {
	e := newEnv(t)
	e.allow("tA", true)
	e.enable("tA", alerts.IssueMetricNew)
	e.errs("tA", "warm up", e.now.Add(-time.Minute), 1)
	e.run(0)
	e.notifier.take() // discard current-window startup alerts
	// An hour with no errors at all, then one new failure.
	e.errs("tA", "first failure after a quiet hour", e.now.Add(60*time.Minute), 1)
	e.run(61 * time.Minute)
	if got := titles(e.notifier.take()); len(got) != 1 || got[0] != "tA|issue.new|first failure after a quiet hour" {
		t.Fatalf("after a quiet hour: %v", got)
	}
	e.run(62 * time.Minute)
	if got := e.notifier.take(); len(got) != 0 {
		t.Fatalf("renotified: %v", titles(got))
	}
}

// A gap the loop did not read (the loop was down, or the tenant was skipped)
// is registered silently: groups first seen in the unread stretch are not
// news any more. Groups first seen in the current window still notify.
func TestLoop_GapIsRegisteredSilently(t *testing.T) {
	e := newEnv(t)
	e.allow("tA", true)
	e.enable("tA", alerts.IssueMetricNew)
	e.errs("tA", "warm up", e.now.Add(-time.Minute), 1)
	e.run(0)
	e.notifier.take() // discard current-window startup alerts

	// The loop stops for an hour; failures arrive meanwhile, and one of
	// them keeps happening into the current window.
	e.errs("tA", "during the gap", e.now.Add(20*time.Minute), 2)
	e.errs("tA", "started in the gap", e.now.Add(30*time.Minute), 1)
	e.errs("tA", "started in the gap", e.now.Add(58*time.Minute), 1)
	e.errs("tA", "new in the current window", e.now.Add(59*time.Minute), 1)
	e.run(time.Hour)
	if got := titles(e.notifier.take()); len(got) != 1 || got[0] != "tA|issue.new|new in the current window" {
		t.Fatalf("after the gap: %v", got)
	}
	e.fingerprintOf("tA", "during the gap")
	e.fingerprintOf("tA", "started in the gap")

	// Back to normal: the next new group notifies.
	e.errs("tA", "after the gap", e.now.Add(61*time.Minute), 1)
	e.run(62 * time.Minute)
	if got := titles(e.notifier.take()); len(got) != 1 || got[0] != "tA|issue.new|after the gap" {
		t.Fatalf("after the gap: %v", got)
	}
}

// A resolved issue that happens again notifies once per regression episode.
func TestLoop_RegressedOncePerEpisode(t *testing.T) {
	e := newEnv(t)
	e.allow("tA", true)
	rule := e.enable("tA", alerts.IssueMetricRegressed)
	e.errs("tA", "flaky upstream", e.now.Add(-3*time.Hour), 1)
	e.errs("tA", "fixed for good", e.now.Add(-3*time.Hour), 1)
	e.errs("tA", "warm up", e.now.Add(-time.Minute), 1)
	e.run(0)
	ctx := context.Background()
	resolve := func(title string, at time.Time) {
		t.Helper()
		fp := e.fingerprintOf("tA", title)
		if err := e.svc.PG().UpsertState(ctx, &issues.IssueState{TenantID: "tA", Fingerprint: fp, Status: issues.StatusResolved, ResolvedAt: &at}); err != nil {
			t.Fatal(err)
		}
	}
	resolve("flaky upstream", e.now.Add(-2*time.Hour))
	resolve("fixed for good", e.now.Add(-2*time.Hour))

	// It happens again after it was resolved.
	e.errs("tA", "flaky upstream", e.now.Add(30*time.Second), 2)
	for i := 1; i <= 3; i++ {
		e.run(time.Duration(i) * time.Minute)
	}
	got := e.notifier.take()
	if len(got) != 1 || got[0].title != "flaky upstream" || got[0].headline != "Issue regressed" || got[0].rule != rule.ID {
		t.Fatalf("regressions = %+v", got)
	}

	// Resolved again, and it comes back again: a second episode.
	resolve("flaky upstream", e.now.Add(4*time.Minute))
	e.errs("tA", "flaky upstream", e.now.Add(5*time.Minute), 1)
	e.run(6 * time.Minute)
	e.run(7 * time.Minute)
	if got := titles(e.notifier.take()); len(got) != 1 || got[0] != "tA|issue.regressed|flaky upstream" {
		t.Fatalf("second episode: %v", got)
	}
	if n := e.count(`SELECT count(*) FROM alert_events WHERE subject LIKE 'regressed:%'`); n != 2 {
		t.Fatalf("regression events = %d, want 2", n)
	}
	fp := e.fingerprintOf("tA", "flaky upstream")
	acts, _ := e.svc.PG().ListActivity(ctx, "tA", fp, 50)
	alertsOnTimeline := 0
	for _, a := range acts {
		if a.Action == issues.ActionAlertRegressed {
			alertsOnTimeline++
		}
	}
	if alertsOnTimeline != 2 {
		t.Fatalf("timeline regression alerts = %d, want 2", alertsOnTimeline)
	}
}

// A spike notifies at most once an hour per issue; a group without 3 times
// the previous window, or a new one, does not spike.
func TestLoop_SpikeAtMostHourly(t *testing.T) {
	e := newEnv(t)
	e.allow("tA", true)
	e.enable("tA", alerts.IssueMetricSpike)
	// Spiking: 2 in the hour before, 30 in the last hour.
	e.errs("tA", "spiking failure", e.now.Add(-90*time.Minute), 2)
	e.errs("tA", "spiking failure", e.now.Add(-50*time.Minute), 30)
	// Busy but steady: 20 before, 30 now.
	e.errs("tA", "steady failure", e.now.Add(-100*time.Minute), 20)
	e.errs("tA", "steady failure", e.now.Add(-40*time.Minute), 30)
	// New this hour: nothing to spike from.
	e.errs("tA", "fresh failure", e.now.Add(-20*time.Minute), 30)
	// Older than the previous window but quiet in it: a spike from zero.
	e.errs("tA", "woke up failure", e.now.Add(-5*time.Hour), 1)
	e.errs("tA", "woke up failure", e.now.Add(-40*time.Minute), 12)
	// Only tenants erroring in the last few minutes are visited.
	e.errs("tA", "warm up", e.now.Add(-time.Minute), 1)

	e.run(0)
	want := []string{"tA|issue.spike|spiking failure", "tA|issue.spike|woke up failure"}
	if got := titles(e.notifier.take()); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("spikes = %v, want %v", got, want)
	}
	// Same hour: nothing more, though both still meet the rule (the tenant
	// keeps erroring, so every pass evaluates them).
	e.errs("tA", "warm up", e.now.Add(15*time.Minute), 1)
	e.run(time.Minute)
	e.run(20 * time.Minute)
	if n := e.count(`SELECT count(*) FROM alert_events WHERE subject LIKE 'spike:%'`); n != 2 {
		t.Fatalf("spike events = %d, want 2", n)
	}
	if got := e.notifier.take(); len(got) != 0 {
		t.Fatalf("spiked twice in an hour: %v", titles(got))
	}
	// The next hour, still spiking against the hour before.
	e.errs("tA", "spiking failure", e.now.Add(40*time.Minute), 100)
	e.run(45 * time.Minute)
	if got := titles(e.notifier.take()); len(got) != 1 || got[0] != "tA|issue.spike|spiking failure" {
		t.Fatalf("next hour: %v", got)
	}
}

// Ignored issues, issues snoozed into the future and disabled rules never
// notify; a snooze that has passed does not hold anything back.
func TestLoop_IgnoredSnoozedAndDisabledAreSkipped(t *testing.T) {
	e := newEnv(t)
	e.allow("tA", true)
	e.enable("tA", alerts.IssueMetricSpike)
	e.enable("tA", alerts.IssueMetricNew) // regressed stays disabled
	ctx := context.Background()
	for _, m := range []string{"ignored one", "snoozed one", "snooze over", "plain one", "resolved one"} {
		e.errs("tA", m, e.now.Add(-5*time.Hour), 1)
	}
	e.errs("tA", "warm up", e.now.Add(-time.Minute), 1)
	e.run(0)
	e.notifier.take() // discard current-window startup alerts
	future, past := e.now.Add(24*time.Hour), e.now.Add(-time.Hour)
	resolvedAt := e.now.Add(-2 * time.Hour)
	for title, st := range map[string]issues.IssueState{
		"ignored one":  {Status: issues.StatusIgnored},
		"snoozed one":  {Status: issues.StatusUnresolved, SnoozeUntil: &future},
		"snooze over":  {Status: issues.StatusUnresolved, SnoozeUntil: &past},
		"resolved one": {Status: issues.StatusResolved, ResolvedAt: &resolvedAt},
	} {
		st.TenantID, st.Fingerprint = "tA", e.fingerprintOf("tA", title)
		if err := e.svc.PG().UpsertState(ctx, &st); err != nil {
			t.Fatal(err)
		}
	}
	// All of them spike (quiet before, 15 now); "resolved one" also regresses.
	for _, m := range []string{"ignored one", "snoozed one", "snooze over", "plain one", "resolved one"} {
		e.errs("tA", m, e.now.Add(30*time.Second), 15)
	}
	e.run(time.Minute)
	want := []string{"tA|issue.spike|plain one", "tA|issue.spike|resolved one", "tA|issue.spike|snooze over"}
	if got := titles(e.notifier.take()); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v, want %v (regressed is disabled)", got, want)
	}

	// New groups: the snoozed and ignored ones are skipped too. A snoozed
	// or ignored new group has state before it was ever seen when a
	// fingerprint was triaged from the API ahead of time.
	e.errs("tA", "new but ignored", e.now.Add(90*time.Second), 1)
	e.errs("tA", "new and fine", e.now.Add(90*time.Second), 1)
	// Compute the fingerprint the way the store does: seed it from a scan.
	groups, err := e.svc.CH().ScanGroups(ctx, "tA", e.now, e.now, e.now.Add(2*time.Minute), true, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range groups {
		if g.Title == "new but ignored" {
			if err := e.svc.PG().UpsertState(ctx, &issues.IssueState{TenantID: "tA", Fingerprint: g.Fingerprint, Status: issues.StatusIgnored}); err != nil {
				t.Fatal(err)
			}
		}
	}
	e.run(2 * time.Minute)
	if got := titles(e.notifier.take()); len(got) != 1 || got[0] != "tA|issue.new|new and fine" {
		t.Fatalf("new: %v", got)
	}

	// Switching the new rule off silences it.
	if _, err := e.db.Exec(`UPDATE alert_rules SET enabled = false WHERE metric = 'issue.new'`); err != nil {
		t.Fatal(err)
	}
	e.errs("tA", "new while off", e.now.Add(150*time.Second), 1)
	e.run(3 * time.Minute)
	if got := e.notifier.take(); len(got) != 0 {
		t.Fatalf("a disabled rule notified: %v", titles(got))
	}
}

// Tenants without the alerts feature are skipped entirely: no registry, no
// events, no notifications. When they gain it, the first pass seeds
// silently instead of sending their backlog.
func TestLoop_GatedTenantsAreSkipped(t *testing.T) {
	e := newEnv(t)
	e.allow("tPro", true)
	e.allow("tFree", false)
	e.enable("tPro", alerts.IssueMetricNew)
	e.enable("tFree", alerts.IssueMetricNew)
	e.enable("tFree", alerts.IssueMetricSpike)
	e.errs("tPro", "warm up", e.now.Add(-time.Minute), 1)
	e.errs("tFree", "warm up", e.now.Add(-time.Minute), 1)
	e.run(0)
	e.notifier.take() // discard current-window startup alerts
	e.errs("tPro", "pro failure", e.now.Add(30*time.Second), 1)
	e.errs("tFree", "free failure", e.now.Add(30*time.Second), 40)
	e.run(time.Minute)
	if got := titles(e.notifier.take()); len(got) != 1 || got[0] != "tPro|issue.new|pro failure" {
		t.Fatalf("got %v", got)
	}
	if n := e.count(`SELECT count(*) FROM issue_groups WHERE tenant_id = 'tFree'`); n != 0 {
		t.Fatalf("a gated tenant got registry rows: %d", n)
	}
	if n := e.count(`SELECT count(*) FROM alert_events WHERE tenant_id = 'tFree'`); n != 0 {
		t.Fatalf("a gated tenant got events: %d", n)
	}
	// Upgraded: the first pass seeds and sends nothing for the backlog,
	// except a spike, which is a current condition and not a backlog.
	if _, err := e.db.Exec(`UPDATE alert_rules SET enabled = false WHERE tenant_id = 'tFree' AND metric = 'issue.spike'`); err != nil {
		t.Fatal(err)
	}
	e.allow("tFree", true)
	e.run(2 * time.Minute)
	if got := titles(e.notifier.take()); strings.Join(got, ",") != "tFree|issue.new|free failure,tFree|issue.new|warm up" {
		t.Fatalf("first enabled window after upgrade: %v", got)
	}
	if n := e.count(`SELECT count(*) FROM issue_groups WHERE tenant_id = 'tFree'`); n != 2 {
		t.Fatalf("registry rows after the upgrade = %d, want 2", n)
	}
}

// Each span counts for exactly one tenant, by the bridge rule: the span
// attribute, else the resource attribute. A tenant's rules and events only
// ever see that tenant's issues.
func TestLoop_TenantIsolation(t *testing.T) {
	e := newEnv(t)
	e.allow("tA", true)
	e.allow("tB", true)
	ruleA := e.enable("tA", alerts.IssueMetricNew)
	ruleB := e.enable("tB", alerts.IssueMetricNew)
	e.errs("tA", "warm a", e.now.Add(-time.Minute), 1)
	e.errs("tB", "warm b", e.now.Add(-time.Minute), 1)
	e.run(0)
	e.notifier.take() // discard current-window startup alerts

	at := e.now.Add(30 * time.Second)
	e.span(at, "tA", "tB", "alpha: span says A, resource says B")
	e.span(at, "", "tB", "beta: resource only, B")
	e.span(at, "", "", "gamma: no tenant at all")
	e.span(at, "tB", "", "epsilon: span says B")
	e.sdkError(at, "tA", "delta: SDK error for A")
	e.sdkError(at, "", "zeta: SDK error with no tenant")

	tenants, err := e.svc.CH().TenantsWithErrors(context.Background(), e.now.Add(-time.Hour), e.now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(tenants, ",") != "tA,tB" {
		t.Fatalf("tenants = %v", tenants)
	}

	e.run(time.Minute)
	want := []string{
		"tA|issue.new|alpha: span says A, resource says B",
		"tA|issue.new|delta: SDK error for A",
		"tB|issue.new|beta: resource only, B",
		"tB|issue.new|epsilon: span says B",
	}
	got := e.notifier.take()
	if strings.Join(titles(got), ",") != strings.Join(want, ",") {
		t.Fatalf("notifications = %v, want %v", titles(got), want)
	}
	for _, s := range got {
		wantRule := map[string]string{"tA": ruleA.ID, "tB": ruleB.ID}[s.tenant]
		if s.rule != wantRule {
			t.Fatalf("%q went out through another tenant's rule", s.title)
		}
	}
	// Events and registry rows carry their own tenant only.
	if n := e.count(`SELECT count(*) FROM alert_events e JOIN alert_rules r ON r.id = e.alert_rule_id WHERE e.tenant_id <> r.tenant_id`); n != 0 {
		t.Fatalf("%d events under another tenant's rule", n)
	}
	var regA, regB []string
	_ = e.db.Select(&regA, `SELECT title FROM issue_groups WHERE tenant_id = 'tA' ORDER BY title`)
	_ = e.db.Select(&regB, `SELECT title FROM issue_groups WHERE tenant_id = 'tB' ORDER BY title`)
	if strings.Join(regA, ",") != "alpha: span says A, resource says B,delta: SDK error for A,warm a" {
		t.Fatalf("tenant A registry = %v", regA)
	}
	if strings.Join(regB, ",") != "beta: resource only, B,epsilon: span says B,warm b" {
		t.Fatalf("tenant B registry = %v", regB)
	}
	if n := e.count(`SELECT count(*) FROM issue_groups WHERE tenant_id = ''`); n != 0 {
		t.Fatal("rows registered for an empty tenant")
	}
}

// Only the lock holder runs a pass.
func TestLoop_LeaderLock(t *testing.T) {
	e := newEnv(t)
	e.allow("tA", true)
	e.errs("tA", "warm up", e.now.Add(-time.Minute), 1)
	held, err := e.db.Beginx()
	if err != nil {
		t.Fatal(err)
	}
	var locked bool
	if err := held.Get(&locked, `SELECT pg_try_advisory_xact_lock(hashtext($1))`, LockKey); err != nil || !locked {
		t.Fatalf("lock: %v %v", locked, err)
	}
	l := e.loop(0)
	l.DisableLeaderLock = false
	if err := l.Tick(context.Background()); !errors.Is(err, ErrNotLeader) {
		t.Fatalf("Tick with the lock held elsewhere = %v, want ErrNotLeader", err)
	}
	if n := e.count(`SELECT count(*) FROM issue_registry_tenants`); n != 0 {
		t.Fatal("a non-leader ran the pass")
	}
	_ = held.Rollback()
	if err := l.Tick(context.Background()); err != nil {
		t.Fatalf("Tick as leader: %v", err)
	}
	if n := e.count(`SELECT count(*) FROM issue_registry_tenants`); n != 1 {
		t.Fatal("the leader did not run the pass")
	}
}

// Run the production loop and webhook router in two independent processes
// against the same database. Both may scan; the receiver should see each
// episode once even without the leader lock.
func TestLoop_TwoProcessesDeliverToWebhook(t *testing.T) {
	const clockEnv = "EVS_ISSUE_ALERT_TEST_TIME"
	if raw := os.Getenv(clockEnv); raw != "" {
		now, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			t.Fatal(err)
		}
		db, err := sqlx.Connect("pgx", os.Getenv("EVS_TEST_POSTGRES_DSN"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		opts, err := clickhouse.ParseDSN(os.Getenv("EVS_TRACES_TEST_CLICKHOUSE_DSN"))
		if err != nil {
			t.Fatal(err)
		}
		ch, err := clickhouse.Open(opts)
		if err != nil {
			t.Fatal(err)
		}
		defer ch.Close()
		store := alerts.NewPostgresStore(db)
		loop := New(db, issues.NewService(ch, db), store, alerts.NewNotificationRouter(store, nil, ""), func(context.Context, string) (bool, error) { return true, nil }, "")
		loop.Now = func() time.Time { return now }
		if err := loop.RunOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
		return
	}
	e := newEnv(t)
	var mu sync.Mutex
	counts := map[string]int{}
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Details struct {
				Kind  string
				Title string
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			http.Error(w, "bad payload", 400)
			return
		}
		mu.Lock()
		counts[body.Details.Kind+"|"+body.Details.Title]++
		mu.Unlock()
	}))
	defer hook.Close()
	for _, metric := range []string{alerts.IssueMetricNew, alerts.IssueMetricRegressed, alerts.IssueMetricSpike} {
		r := e.enable("tenant", metric)
		id := uuid.NewString()
		if _, err := e.db.Exec(`INSERT INTO alert_notification_targets(id,tenant_id,name,target_type,webhook_url,min_severity) VALUES($1,'tenant','receiver','webhook',$2,'info')`, id, hook.URL); err != nil {
			t.Fatal(err)
		}
		if _, err := e.db.Exec(`INSERT INTO alert_rule_targets(alert_rule_id,target_id) VALUES($1,$2)`, r.ID, id); err != nil {
			t.Fatal(err)
		}
	}
	e.errs("tenant", "historic regression", e.now.Add(-4*time.Hour), 1)
	e.errs("tenant", "historic spike", e.now.Add(-4*time.Hour), 1)
	e.errs("tenant", "historic spike", e.now.Add(-time.Minute), 12)
	e.errs("tenant", "historic regression", e.now.Add(-time.Minute), 1)
	e.errs("tenant", "first new failure", e.now.Add(-time.Minute), 1)
	groups, err := e.svc.CH().ScanGroups(context.Background(), "tenant", e.now.Add(-5*time.Hour), e.now.Add(-5*time.Hour), e.now, true, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range groups {
		if g.Title == "historic regression" {
			at := e.now.Add(-time.Hour)
			if err := e.svc.PG().UpsertState(context.Background(), &issues.IssueState{TenantID: "tenant", Fingerprint: g.Fingerprint, Status: issues.StatusResolved, ResolvedAt: &at}); err != nil {
				t.Fatal(err)
			}
		}
	}
	var schema, database string
	if err := e.db.Get(&schema, "SELECT current_schema()"); err != nil {
		t.Fatal(err)
	}
	if err := e.ch.QueryRow(context.Background(), "SELECT currentDatabase()").Scan(&database); err != nil {
		t.Fatal(err)
	}
	pg, err := url.Parse(os.Getenv("EVS_TEST_POSTGRES_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	params := pg.Query()
	params.Set("search_path", schema)
	pg.RawQuery = params.Encode()
	ch, err := url.Parse(os.Getenv("EVS_TRACES_TEST_CLICKHOUSE_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	ch.Path = "/" + database
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() {
			cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestLoop_TwoProcessesDeliverToWebhook$")
			cmd.Env = append(os.Environ(), "EVS_TEST_POSTGRES_DSN="+pg.String(), "EVS_TRACES_TEST_CLICKHOUSE_DSN="+ch.String(), clockEnv+"="+e.now.Format(time.RFC3339Nano))
			out, err := cmd.CombinedOutput()
			if err != nil {
				err = fmt.Errorf("%w: %s", err, out)
			}
			results <- err
		}()
	}
	for i := 0; i < 2; i++ {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	want := map[string]int{"issue.new|first new failure": 1, "issue.regressed|historic regression": 1, "issue.spike|historic spike": 1}
	if !reflect.DeepEqual(counts, want) {
		t.Fatalf("webhook deliveries = %v, want %v", counts, want)
	}
}

// A burst includes only the busiest individual events and one summary. A
// slow request may finish after the pass expires. A subsequent worker
// drains the rest, including a failed delivery for a now-quiet tenant.
func TestLoop_BurstSurvivesTimeoutAndRestart(t *testing.T) {
	e := newEnv(t)
	e.allow("A", true)
	r := e.enable("A", alerts.IssueMetricNew)
	l := e.loop(0)
	l.MaxPerRule = 2
	for _, msg := range []string{"first failure", "second failure", "third failure", "fourth failure"} {
		e.errs("A", msg, e.now.Add(-time.Minute), 1)
	}
	if err := l.processTenant(context.Background(), "A", e.now); err != nil {
		t.Fatal(err)
	}
	if got := e.count(`SELECT count(*) FROM alert_events WHERE subject LIKE 'new:%'`); got != 2 {
		t.Fatal("individual events", got)
	}
	if got := e.count(`SELECT count(*) FROM issue_groups`); got != 4 {
		t.Fatal("registered groups", got)
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	mu := sync.Mutex{}
	success := map[string]int{}
	requests := 0
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		requests++
		if requests == 1 {
			stop()
			time.Sleep(80 * time.Millisecond)
		}
		if requests == 2 {
			http.Error(w, "retry", 503)
			return
		}
		var body struct {
			Details struct {
				Fingerprint string
				More        int
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		key := body.Details.Fingerprint
		if key == "" {
			key = fmt.Sprintf("summary:%d", body.Details.More)
		}
		success[key]++
	}))
	defer hook.Close()
	id := uuid.NewString()
	if _, err := e.db.Exec(`INSERT INTO alert_notification_targets(id,tenant_id,name,target_type,webhook_url,min_severity) VALUES($1,'A','slow','webhook',$2,'info')`, id, hook.URL); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`INSERT INTO alert_rule_targets(alert_rule_id,target_id) VALUES($1,$2)`, r.ID, id); err != nil {
		t.Fatal(err)
	}
	l.notifier = alerts.NewNotificationRouter(e.store, nil, "")
	if err := l.deliver(ctx, "A"); err != nil {
		t.Fatal(err)
	}
	if got := e.count(`SELECT count(*) FROM alert_events WHERE notification_count=1`); got != 1 {
		t.Fatal("lost receipt at pass deadline", got)
	}
	next := e.loop(2 * time.Hour)
	next.notifier = l.notifier
	if err := next.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := e.count(`SELECT count(*) FROM alert_events WHERE notification_count=0 AND delivery_attempts=1`); got != 1 {
		t.Fatal("failed delivery", got)
	}
	if _, err := e.db.Exec(`UPDATE alert_events SET last_notified_at=NOW()-INTERVAL '1 minute' WHERE notification_count=0`); err != nil {
		t.Fatal(err)
	}
	if err := next.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(success) != 3 || success["summary:2"] != 1 || requests != 4 {
		t.Fatalf("requests=%d successful deliveries=%v", requests, success)
	}
	for key, count := range success {
		if count != 1 {
			t.Fatalf("%s received %d times", key, count)
		}
	}
}

func TestLoop_FirstEverErrorNotifies(t *testing.T) {
	e := newEnv(t)
	e.allow("fresh", true)
	e.enable("fresh", alerts.IssueMetricNew)
	e.errs("fresh", "first ever", e.now.Add(-time.Second), 1)
	e.run(0)
	e.run(time.Minute)
	if got := titles(e.notifier.take()); !reflect.DeepEqual(got, []string{"fresh|issue.new|first ever"}) {
		t.Fatal(got)
	}
}
