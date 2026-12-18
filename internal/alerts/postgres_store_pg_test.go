package alerts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
)

// Postgres integration tests for the alert events changes:
//
//	EVS_TEST_POSTGRES_DSN=postgres://postgres:postgres@127.0.0.1:5432/postgres?sslmode=disable \
//	  go test -run Postgres ./internal/alerts/

func migrationsDir(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("no caller")
	}
	return filepath.Join(filepath.Dir(file), "..", "database", "migrations", "sql", "postgres")
}

// baseAlertMigrations are the alert tables as the previous release has them.
var baseAlertMigrations = []string{
	"alert_rules_2*",
	"alert_notification_targets_2*",
	"alert_rule_targets_2*",
	"alert_events_2*",
	"alert_destination_credentials_2*",
}

const subjectMigration = "alert_events_subject_*"
const deliveryLimitsMigration = "alert_delivery_limits_*"

func readMigration(t *testing.T, pattern, file string) string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(migrationsDir(t), pattern, file))
	if err != nil || len(matches) != 1 {
		t.Fatalf("migration %s/%s: %v %v", pattern, file, matches, err)
	}
	data, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// execMigration runs a migration file in one transaction, as the migration
// runner does.
func execMigration(t *testing.T, db *sqlx.DB, pattern, file string) {
	t.Helper()
	tx, err := db.Beginx()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(readMigration(t, pattern, file)); err != nil {
		_ = tx.Rollback()
		t.Fatalf("migration %s/%s: %v", pattern, file, err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

// testSchema opens a throwaway schema with the previous release's alert
// tables. withSubject also applies the subject migration.
func testSchema(t *testing.T, withSubject bool) *sqlx.DB {
	t.Helper()
	dsn := os.Getenv("EVS_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set EVS_TEST_POSTGRES_DSN for PostgreSQL integration tests")
	}
	base, err := sqlx.Connect("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "alerts_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := base.Exec(`CREATE SCHEMA ` + schema); err != nil {
		base.Close()
		t.Fatal(err)
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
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
	// alert_notification_targets references channel_configs; only its id
	// matters here.
	if _, err := db.Exec(`CREATE TABLE channel_configs (id UUID PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	for _, m := range baseAlertMigrations {
		execMigration(t, db, m, "up.sql")
	}
	if withSubject {
		execMigration(t, db, subjectMigration, "up.sql")
		execMigration(t, db, deliveryLimitsMigration, "up.sql")
	}
	return db
}

func insertRule(t *testing.T, db *sqlx.DB, tenant, metric string) string {
	t.Helper()
	id := uuid.NewString()
	if _, err := db.Exec(`INSERT INTO alert_rules (id, tenant_id, name, metric, operator, threshold, duration_seconds, severity)
		VALUES ($1, $2, $3, $4, '>', 1, 60, 'warning')`, id, tenant, "rule "+metric, metric); err != nil {
		t.Fatal(err)
	}
	return id
}

func insertEvent(t *testing.T, db *sqlx.DB, tenant, rule, status string, firedAt time.Time) string {
	t.Helper()
	id := uuid.NewString()
	if _, err := db.Exec(`INSERT INTO alert_events (id, tenant_id, alert_rule_id, status, fired_at) VALUES ($1, $2, $3, $4, $5)`,
		id, tenant, rule, status, firedAt); err != nil {
		t.Fatal(err)
	}
	return id
}

func indexExists(t *testing.T, db *sqlx.DB, name string) bool {
	t.Helper()
	var n int
	if err := db.Get(&n, `SELECT count(*) FROM pg_indexes WHERE schemaname = current_schema() AND indexname = $1`, name); err != nil {
		t.Fatal(err)
	}
	return n == 1
}

func columnExists(t *testing.T, db *sqlx.DB, table, column string) bool {
	t.Helper()
	var n int
	if err := db.Get(&n, `SELECT count(*) FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = $1 AND column_name = $2`, table, column); err != nil {
		t.Fatal(err)
	}
	return n == 1
}

// The subject migration resolves duplicate active events (which older
// releases left behind) before it builds the unique index, keeps the newest
// per rule, and its down migration restores the previous shape.
func TestSubjectMigration_UpDownWithDuplicates_Postgres(t *testing.T) {
	db := testSchema(t, false)
	t0 := time.Now().UTC().Add(-time.Hour)
	r1 := insertRule(t, db, "tA", "error_rate")
	r2 := insertRule(t, db, "tA", "eval.regression")
	// r1: three firing events; the newest must survive.
	insertEvent(t, db, "tA", r1, "firing", t0)
	insertEvent(t, db, "tA", r1, "acknowledged", t0.Add(time.Minute))
	keep1 := insertEvent(t, db, "tA", r1, "firing", t0.Add(2*time.Minute))
	old1 := insertEvent(t, db, "tA", r1, "resolved", t0.Add(-time.Hour))
	// r2: two regressions that never resolved.
	insertEvent(t, db, "tA", r2, "firing", t0)
	keep2 := insertEvent(t, db, "tA", r2, "firing", t0.Add(time.Minute))

	execMigration(t, db, subjectMigration, "up.sql")

	var active []string
	if err := db.Select(&active, `SELECT id::text FROM alert_events WHERE status IN ('firing','acknowledged') ORDER BY id`); err != nil {
		t.Fatal(err)
	}
	want := []string{keep1, keep2}
	if want[0] > want[1] {
		want[0], want[1] = want[1], want[0]
	}
	if strings.Join(active, ",") != strings.Join(want, ",") {
		t.Fatalf("active after dedupe = %v, want %v", active, want)
	}
	var resolvedWithTime int
	if err := db.Get(&resolvedWithTime, `SELECT count(*) FROM alert_events WHERE status = 'resolved' AND resolved_at IS NOT NULL`); err != nil {
		t.Fatal(err)
	}
	if resolvedWithTime != 3 {
		t.Fatalf("resolved rows with a resolved_at = %d, want the 3 deduped", resolvedWithTime)
	}
	var oldStatus string
	_ = db.Get(&oldStatus, `SELECT status FROM alert_events WHERE id = $1`, old1)
	if oldStatus != "resolved" {
		t.Fatalf("an already resolved event changed: %s", oldStatus)
	}
	for _, idx := range []string{"uq_alert_events_active_subject", "uq_alert_events_keyed_subject"} {
		if !indexExists(t, db, idx) {
			t.Fatalf("index %s missing after up", idx)
		}
	}
	// The index now holds: a second active event for r1 with subject '' fails.
	if _, err := db.Exec(`INSERT INTO alert_events (tenant_id, alert_rule_id, status) VALUES ('tA', $1, 'firing')`, r1); err == nil {
		t.Fatal("a second active event for the same rule and subject was accepted")
	}
	// A keyed subject is unique whatever the status.
	if _, err := db.Exec(`INSERT INTO alert_events (tenant_id, alert_rule_id, status, subject) VALUES ('tA', $1, 'resolved', 'new:ab')`, r1); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO alert_events (tenant_id, alert_rule_id, status, subject) VALUES ('tA', $1, 'resolved', 'new:ab')`, r1); err == nil {
		t.Fatal("a keyed subject was accepted twice")
	}

	// Up again is a no-op (IF NOT EXISTS everywhere).
	execMigration(t, db, subjectMigration, "up.sql")

	execMigration(t, db, subjectMigration, "down.sql")
	if columnExists(t, db, "alert_events", "subject") {
		t.Fatal("subject column left after down")
	}
	for _, idx := range []string{"uq_alert_events_active_subject", "uq_alert_events_keyed_subject"} {
		if indexExists(t, db, idx) {
			t.Fatalf("index %s left after down", idx)
		}
	}
	// The previous release can insert a second firing event again.
	if _, err := db.Exec(`INSERT INTO alert_events (tenant_id, alert_rule_id, status) VALUES ('tA', $1, 'firing')`, r1); err != nil {
		t.Fatalf("insert after down: %v", err)
	}
	// And up works from there, deduping again.
	execMigration(t, db, subjectMigration, "up.sql")
	var n int
	_ = db.Get(&n, `SELECT count(*) FROM alert_events WHERE alert_rule_id = $1 AND status IN ('firing','acknowledged')`, r1)
	if n != 1 {
		t.Fatalf("active events for r1 after re-up = %d, want 1", n)
	}
}

// previousReleaseEvent is AlertEventRecord as the release before the
// subject column has it.
type previousReleaseEvent struct {
	ID                string         `db:"id"`
	TenantID          string         `db:"tenant_id"`
	AlertRuleID       string         `db:"alert_rule_id"`
	Status            string         `db:"status"`
	MetricValue       float64        `db:"metric_value"`
	Threshold         float64        `db:"threshold"`
	FiredAt           time.Time      `db:"fired_at"`
	AcknowledgedAt    sql.NullTime   `db:"acknowledged_at"`
	AcknowledgedBy    sql.NullString `db:"acknowledged_by"`
	ResolvedAt        sql.NullTime   `db:"resolved_at"`
	LastNotifiedAt    sql.NullTime   `db:"last_notified_at"`
	NotificationCount int32          `db:"notification_count"`
	CreatedAt         time.Time      `db:"created_at"`
	UpdatedAt         time.Time      `db:"updated_at"`
}

// previousReleaseColumns is the explicit list the release before the column
// reads with (commit "read alert events through an explicit column list").
const previousReleaseColumns = `id, tenant_id, alert_rule_id, status, metric_value, threshold,
	fired_at, acknowledged_at, acknowledged_by, resolved_at, last_notified_at,
	notification_count, created_at, updated_at`

// A pod of the previous release keeps reading events after the subject
// column lands, because it lists its columns; SELECT * (what it had before)
// would fail on the column it has no field for.
func TestPreviousReleaseScanSurvivesSubjectColumn_Postgres(t *testing.T) {
	db := testSchema(t, true)
	r := insertRule(t, db, "tA", "error_rate")
	insertEvent(t, db, "tA", r, "firing", time.Now())

	var ev previousReleaseEvent
	if err := db.Get(&ev, `SELECT `+previousReleaseColumns+` FROM alert_events WHERE alert_rule_id = $1 AND status IN ('firing','acknowledged') LIMIT 1`, r); err != nil {
		t.Fatalf("explicit column read failed after the migration: %v", err)
	}
	if err := db.Get(&ev, `SELECT * FROM alert_events WHERE alert_rule_id = $1 LIMIT 1`, r); err == nil ||
		!strings.Contains(err.Error(), "subject") {
		t.Fatalf("SELECT * into the old struct should fail on subject, got %v", err)
	}
	// And this release's reads work too.
	s := NewPostgresStore(db)
	got, err := s.GetActiveEventForRule(context.Background(), r)
	if err != nil || got == nil || got.Subject != "" {
		t.Fatalf("GetActiveEventForRule = %+v, %v", got, err)
	}
	if _, _, err := s.ListAlertEvents(context.Background(), "tA", nil, nil, 10, 0); err != nil {
		t.Fatal(err)
	}
}

// countingHook is a webhook receiver counting deliveries and keeping bodies.
type countingHook struct {
	*httptest.Server
	n      atomic.Int32
	mu     sync.Mutex
	bodies []map[string]any
}

func newCountingHook(t *testing.T) *countingHook {
	t.Helper()
	h := &countingHook{}
	h.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.n.Add(1)
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		h.mu.Lock()
		h.bodies = append(h.bodies, m)
		h.mu.Unlock()
	}))
	t.Cleanup(h.Close)
	return h
}

func linkWebhook(t *testing.T, db *sqlx.DB, tenant, rule, url string) {
	t.Helper()
	target := uuid.NewString()
	if _, err := db.Exec(`INSERT INTO alert_notification_targets (id, tenant_id, name, target_type, webhook_url, min_severity)
		VALUES ($1, $2, 'hook', 'webhook', $3, 'info')`, target, tenant, url); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO alert_rule_targets (alert_rule_id, target_id) VALUES ($1, $2)`, rule, target); err != nil {
		t.Fatal(err)
	}
}

// Two replicas evaluating the same rule at the same moment send one
// notification: for a new firing, for a renotify and for the resolution.
func TestClaimThenNotify_ConcurrentEvaluations_Postgres(t *testing.T) {
	db := testSchema(t, true)
	ctx := context.Background()
	store := NewPostgresStore(db)
	hook := newCountingHook(t)
	ruleID := insertRule(t, db, "tA", "error_rate")
	linkWebhook(t, db, "tA", ruleID, hook.URL+"/hook")
	rule, err := store.GetAlertRule(ctx, ruleID, "tA")
	if err != nil || rule == nil {
		t.Fatal(err)
	}
	replicas := []*Evaluator{
		NewEvaluator(store, nil, NewNotificationRouter(store, nil, "")),
		NewEvaluator(store, nil, NewNotificationRouter(store, nil, "")),
	}
	race := func(value float64) {
		t.Helper()
		var wg sync.WaitGroup
		errs := make(chan error, 8*len(replicas))
		for round := 0; round < 4; round++ {
			for _, ev := range replicas {
				wg.Add(1)
				go func(ev *Evaluator) {
					defer wg.Done()
					if err := ev.applyValue(ctx, rule, value); err != nil {
						errs <- err
					}
				}(ev)
			}
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatal(err)
		}
	}

	race(5) // breached (> 1)
	if n := hook.n.Load(); n != 1 {
		t.Fatalf("firing notifications = %d, want 1", n)
	}
	var count int
	_ = db.Get(&count, `SELECT count(*) FROM alert_events WHERE alert_rule_id = $1`, ruleID)
	if count != 1 {
		t.Fatalf("events = %d, want 1", count)
	}
	var notified int
	_ = db.Get(&notified, `SELECT notification_count FROM alert_events WHERE alert_rule_id = $1`, ruleID)
	if notified != 1 {
		t.Fatalf("notification_count = %d, want 1", notified)
	}

	// Within the renotify interval nothing more is sent.
	race(5)
	if n := hook.n.Load(); n != 1 {
		t.Fatalf("renotified inside the interval: %d", n)
	}
	// Past it, one replica renotifies.
	if _, err := db.Exec(`UPDATE alert_events SET last_notified_at = NOW() - interval '10 minutes' WHERE alert_rule_id = $1`, ruleID); err != nil {
		t.Fatal(err)
	}
	race(5)
	if n := hook.n.Load(); n != 2 {
		t.Fatalf("after the interval: notifications = %d, want 2", n)
	}

	// Recovery: resolved once, announced once.
	race(0)
	if n := hook.n.Load(); n != 3 {
		t.Fatalf("after recovery: notifications = %d, want 3 (one resolution)", n)
	}
	var status string
	_ = db.Get(&status, `SELECT status FROM alert_events WHERE alert_rule_id = $1`, ruleID)
	if status != "resolved" {
		t.Fatalf("status = %s", status)
	}
}

// The polling evaluator never touches an event with a subject: issue and
// eval events are not auto-resolved.
func TestKeyedEventsNeverAutoResolve_Postgres(t *testing.T) {
	db := testSchema(t, true)
	ctx := context.Background()
	store := NewPostgresStore(db)
	ruleID := insertRule(t, db, "tA", "error_rate")
	claimed, err := store.ClaimAlertEvent(ctx, &AlertEventRecord{
		ID: uuid.NewString(), TenantID: "tA", AlertRuleID: ruleID, Status: "firing",
		FiredAt: time.Now(), Subject: IssueSubjectNew("abcd"),
	})
	if err != nil || !claimed {
		t.Fatalf("claim: %v %v", claimed, err)
	}
	if ev, err := store.GetActiveEventForRule(ctx, ruleID); err != nil || ev != nil {
		t.Fatalf("a keyed event was returned as the rule's active event: %+v %v", ev, err)
	}
	rule, _ := store.GetAlertRule(ctx, ruleID, "tA")
	e := NewEvaluator(store, nil, NewNotificationRouter(store, nil, ""))
	if err := e.applyValue(ctx, rule, 0); err != nil {
		t.Fatal(err)
	}
	var status string
	_ = db.Get(&status, `SELECT status FROM alert_events WHERE subject = $1`, IssueSubjectNew("abcd"))
	if status != "firing" {
		t.Fatalf("keyed event status = %s, want firing (untouched)", status)
	}
	var id string
	_ = db.Get(&id, `SELECT id::text FROM alert_events WHERE subject = $1`, IssueSubjectNew("abcd"))
	if ok, err := store.ResolveActiveEvent(ctx, id, "tA"); err != nil || ok {
		t.Fatalf("ResolveActiveEvent resolved a keyed event: %v %v", ok, err)
	}
	// The same episode cannot be claimed twice.
	again, err := store.ClaimAlertEvent(ctx, &AlertEventRecord{
		ID: uuid.NewString(), TenantID: "tA", AlertRuleID: ruleID, Status: "resolved",
		FiredAt: time.Now(), Subject: IssueSubjectNew("abcd"),
	})
	if err != nil || again {
		t.Fatalf("second claim: %v %v", again, err)
	}
}

// Seeding twice at once inserts each built-in once, issue rules off.
func TestSeedBuiltinRules_Concurrent_Postgres(t *testing.T) {
	db := testSchema(t, true)
	ctx := context.Background()
	store := NewPostgresStore(db)
	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for i := 0; i < 3; i++ {
		wg.Add(2)
		go func() { defer wg.Done(); _, err := SeedBuiltinRules(ctx, store, "tA"); errs <- err }()
		go func() { defer wg.Done(); _, err := EnsureIssueRules(ctx, store, "tA"); errs <- err }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	var n int
	_ = db.Get(&n, `SELECT count(*) FROM alert_rules WHERE tenant_id = 'tA'`)
	if n != len(AllBuiltinRules()) {
		t.Fatalf("rules = %d, want %d", n, len(AllBuiltinRules()))
	}
	var on int
	_ = db.Get(&on, `SELECT count(*) FROM alert_rules WHERE tenant_id = 'tA' AND metric LIKE 'issue.%' AND enabled`)
	if on != 0 {
		t.Fatalf("issue rules enabled by seeding: %d", on)
	}
	var off int
	_ = db.Get(&off, `SELECT count(*) FROM alert_rules WHERE tenant_id = 'tA' AND metric NOT LIKE 'issue.%' AND NOT enabled`)
	if off != 0 {
		t.Fatalf("other built-ins seeded disabled: %d", off)
	}
	rules, err := store.ListEnabledRulesByMetricPrefix(ctx, "tA", IssueMetricPrefix)
	if err != nil || len(rules) != 0 {
		t.Fatalf("enabled issue rules = %d, %v", len(rules), err)
	}
	if _, err := db.Exec(`UPDATE alert_rules SET enabled = true WHERE tenant_id = 'tA' AND metric = 'issue.new'`); err != nil {
		t.Fatal(err)
	}
	rules, _ = store.ListEnabledRulesByMetricPrefix(ctx, "tA", IssueMetricPrefix)
	if len(rules) != 1 || rules[0].Metric != IssueMetricNew {
		t.Fatalf("enabled issue rules = %+v", rules)
	}
	if other, _ := store.ListEnabledRulesByMetricPrefix(ctx, "tB", IssueMetricPrefix); len(other) != 0 {
		t.Fatalf("tenant B sees tenant A's rules: %d", len(other))
	}
}

// Acknowledge and resolve find the event by id within the tenant, however
// many newer events there are; another tenant's id is not found.
func TestGetAlertEvent_Postgres(t *testing.T) {
	db := testSchema(t, true)
	ctx := context.Background()
	store := NewPostgresStore(db)
	ruleID := insertRule(t, db, "tA", "error_rate")
	old := insertEvent(t, db, "tA", ruleID, "firing", time.Now().Add(-time.Hour))
	for i := 0; i < 300; i++ {
		if _, err := db.Exec(`INSERT INTO alert_events (tenant_id, alert_rule_id, status, subject) VALUES ('tA', $1, 'resolved', $2)`,
			ruleID, IssueSubjectNew(uuid.NewString()[:8])); err != nil {
			t.Fatal(err)
		}
	}
	ev, err := store.GetAlertEvent(ctx, old, "tA")
	if err != nil || ev == nil || ev.Status != "firing" || ev.AlertRuleName == "" {
		t.Fatalf("GetAlertEvent = %+v, %v", ev, err)
	}
	if ev, err := store.GetAlertEvent(ctx, old, "tB"); err != nil || ev != nil {
		t.Fatalf("another tenant read the event: %+v %v", ev, err)
	}
	if ev, err := store.GetAlertEvent(ctx, "not-a-uuid", "tA"); err != nil || ev != nil {
		t.Fatalf("a malformed id: %+v %v", ev, err)
	}
}

func TestRuleTargetsTenantAndRollback_Postgres(t *testing.T) {
	db := testSchema(t, true)
	ctx := context.Background()
	store := NewPostgresStore(db)
	a, b := insertRule(t, db, "A", "error_rate"), insertRule(t, db, "B", "error_rate")
	linkWebhook(t, db, "A", a, "https://example.test/a")
	linkWebhook(t, db, "B", b, "https://example.test/b")
	ids, err := store.GetRuleTargetIDs(ctx, b)
	if err != nil || len(ids) != 1 {
		t.Fatal(ids, err)
	}
	rule, err := store.GetAlertRule(ctx, a, "A")
	if err != nil {
		t.Fatal(err)
	}
	rule.Name = "bad edit"
	if err := store.UpdateAlertRule(ctx, rule, ids[0]); !errors.Is(err, ErrForeignTarget) {
		t.Fatalf("update: %v", err)
	}
	got, err := store.GetAlertRule(ctx, a, "A")
	if err != nil || got.Name == rule.Name {
		t.Fatalf("partial update: %+v, %v", got, err)
	}
	rule.ID = uuid.NewString()
	if err := store.CreateAlertRule(ctx, rule, ids[0]); !errors.Is(err, ErrForeignTarget) {
		t.Fatalf("create: %v", err)
	}
	if got, err := store.GetAlertRule(ctx, rule.ID, "A"); err != nil || got != nil {
		t.Fatal("partial create", got, err)
	}
	// An association left by an earlier release must be inert on delivery.
	if _, err := db.Exec(`INSERT INTO alert_rule_targets(alert_rule_id,target_id) VALUES($1,$2)`, a, ids[0]); err != nil {
		t.Fatal(err)
	}
	targets, err := store.GetTargetsForRule(ctx, a, "A")
	if err != nil || len(targets) != 1 || targets[0].TenantID != "A" {
		t.Fatal(targets, err)
	}
}

func TestFailedFirstMetricDeliveryRetriesNextTick_Postgres(t *testing.T) {
	db := testSchema(t, true)
	ctx := context.Background()
	store := NewPostgresStore(db)
	id := insertRule(t, db, "A", "error_rate")
	rule, err := store.GetAlertRule(ctx, id, "A")
	if err != nil {
		t.Fatal(err)
	}
	e := NewEvaluator(store, nil, NewNotificationRouter(store, nil, ""))
	if err := e.applyValue(ctx, rule, 5); err != nil {
		t.Fatal(err)
	}
	event, err := store.GetActiveEventForRule(ctx, id)
	if err != nil || event.NotificationCount != 0 {
		t.Fatal(event, err)
	}
	if ok, err := store.ClaimRenotify(ctx, event.ID, renotifyInterval); err != nil || ok {
		t.Fatal("immediate retry", ok, err)
	}
	if _, err := db.Exec(`UPDATE alert_events SET last_notified_at=last_notified_at - INTERVAL '1 minute' WHERE id=$1`, event.ID); err != nil {
		t.Fatal(err)
	}
	hook := newCountingHook(t)
	linkWebhook(t, db, "A", id, hook.URL)
	if err := e.applyValue(ctx, rule, 5); err != nil || hook.n.Load() != 1 {
		t.Fatal("next tick", hook.n.Load(), err)
	}
}

func TestIssueDeliveryBoundsAndRetention_Postgres(t *testing.T) {
	db := testSchema(t, true)
	ctx := context.Background()
	rule := insertRule(t, db, "A", IssueMetricNew)
	makeEvent := func(subject string, age time.Duration) string {
		t.Helper()
		id := insertEvent(t, db, "A", rule, "resolved", time.Now().Add(-age))
		if _, err := db.Exec(`UPDATE alert_events SET subject=$2, issue_payload='{}',created_at=NOW()-make_interval(secs => $3) WHERE id=$1`, id, subject, age.Seconds()); err != nil {
			t.Fatal(err)
		}
		return id
	}
	due := makeEvent("new:fresh", 0)
	makeEvent("new:expired", 2*time.Hour)
	for i := 1; i <= 4; i++ {
		ev, err := NextIssueDelivery(ctx, db, "A")
		if err != nil || ev == nil || ev.ID != due || ev.DeliveryAttempts != int32(i) {
			t.Fatalf("attempt %d: %+v, %v", i, ev, err)
		}
		if second, err := NextIssueDelivery(ctx, db, "A"); err != nil || second != nil {
			t.Fatal("concurrent lease", second, err)
		}
		if _, err := db.Exec(`UPDATE alert_events SET last_notified_at=NOW()-INTERVAL '1 minute' WHERE id=$1`, due); err != nil {
			t.Fatal(err)
		}
	}
	if ev, err := NextIssueDelivery(ctx, db, "A"); err != nil || ev != nil {
		t.Fatal("attempt limit", ev, err)
	}
	expired := makeEvent("issue_summary:old", 31*24*time.Hour)
	keep := makeEvent("eval_run:old", 32*24*time.Hour)
	if err := PruneIssueEvents(ctx, db, 30*24*time.Hour, 1); err != nil {
		t.Fatal(err)
	}
	var ids []string
	if err := db.Select(&ids, `SELECT id FROM alert_events WHERE id IN ($1,$2)`, expired, keep); err != nil || len(ids) != 1 || ids[0] != keep {
		t.Fatal("pruned", ids, err)
	}
}

func TestAcknowledgeOnlyFiringInTenant_Postgres(t *testing.T) {
	db := testSchema(t, true)
	ctx := context.Background()
	store := NewPostgresStore(db)
	id := insertEvent(t, db, "A", insertRule(t, db, "A", "error_rate"), "firing", time.Now())
	if ok, err := store.AcknowledgeEvent(ctx, id, "B", "other"); err != nil || ok {
		t.Fatal(ok, err)
	}
	if ok, err := store.AcknowledgeEvent(ctx, id, "A", "viewer"); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if ok, err := store.AcknowledgeEvent(ctx, id, "A", "again"); err != nil || ok {
		t.Fatal(ok, err)
	}
	if ok, err := store.ResolveEvent(ctx, id, "A"); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if ok, err := store.AcknowledgeEvent(ctx, id, "A", "again"); err != nil || ok {
		t.Fatal(ok, err)
	}
}

func TestEvaluatorSkipsUnlicensedTenants_Postgres(t *testing.T) {
	db := testSchema(t, true)
	ctx := context.Background()
	store := NewPostgresStore(db)
	for _, tenant := range []string{"paid", "free", "free", "unknown"} {
		insertRule(t, db, tenant, "error_rate")
	}
	e := NewEvaluator(store, nil, NewNotificationRouter(store, nil, ""))
	checks := map[string]int{}
	e.SetGate(func(_ context.Context, tenant string) (bool, error) {
		checks[tenant]++
		if tenant == "unknown" {
			return false, errors.New("plan lookup failed")
		}
		return tenant == "paid", nil
	})
	var queried []string
	e.query = func(_ context.Context, r *AlertRuleRecord) (float64, error) {
		queried = append(queried, r.TenantID)
		return 0, nil
	}
	e.evaluateAll(ctx)
	if len(queried) != 1 || queried[0] != "paid" || checks["free"] != 1 || checks["unknown"] != 1 {
		t.Fatal(queried, checks)
	}
}
