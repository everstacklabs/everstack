package billingmeter

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

// Only local gateway tables exist here. Cloud billing and license services are
// neither configured nor reachable through this fixture.
func localKeyDB(t *testing.T) *sqlx.DB {
	t.Helper()
	dsn := os.Getenv("EVS_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("EVS_TEST_PG_DSN not set")
	}
	admin, err := sqlx.Connect("pgx", dsn)
	require.NoError(t, err)
	schema := "local_keys_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = admin.Exec("CREATE SCHEMA " + schema)
	require.NoError(t, err)
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := sqlx.Connect("pgx", u.String())
	require.NoError(t, err)
	db.SetMaxOpenConns(8)
	t.Cleanup(func() { db.Close(); admin.Exec("DROP SCHEMA " + schema + " CASCADE"); admin.Close() })
	_, err = db.Exec(`CREATE TABLE api_keys(id TEXT PRIMARY KEY, org_id TEXT, instance_id TEXT, revoked BOOLEAN DEFAULT false);
      INSERT INTO api_keys(id,org_id,instance_id) VALUES ('key-a','org-a','instance-a'),('key-b','org-a','instance-a'),('key-c','org-c','');`)
	require.NoError(t, err)
	up, err := os.ReadFile(filepath.Join(repoRoot(t), "internal/database/migrations/sql/postgres/api_key_local_spend_20261130170000/up.sql"))
	require.NoError(t, err)
	_, err = db.Exec(string(up))
	require.NoError(t, err)
	return db
}

func localLimits(t *testing.T, db *sqlx.DB, tenant, key string, daily, monthly *int64, at time.Time) {
	t.Helper()
	tx, err := db.BeginTxx(context.Background(), nil)
	require.NoError(t, err)
	defer tx.Rollback()
	require.NoError(t, lockLocalKey(context.Background(), tx, tenant, key, true))
	require.NoError(t, UpdateLocalKeyLimits(context.Background(), tx, tenant, key, &LocalKeyLimits{DailyMicros: daily, MonthlyMicros: monthly}, at))
	require.NoError(t, tx.Commit())
}

func TestLocalKeyLimitsValidation(t *testing.T) {
	for _, n := range []int64{-1, 1, 999999, 100000000001} {
		require.Error(t, (&LocalKeyLimits{DailyMicros: &n}).Validate())
	}
	for _, n := range []int64{0, 1000000, 100000000000} {
		require.NoError(t, (&LocalKeyLimits{MonthlyMicros: &n}).Validate())
	}
	require.Error(t, (&LocalKeyLimits{}).Validate())
	require.NoError(t, (*LocalKeyLimits)(nil).Validate())
}

func TestLocalKeyConcurrentAdmissionSurvivesRestartAndSettlement(t *testing.T) {
	db := localKeyDB(t)
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	limit := int64(1000000)
	localLimits(t, db, "instance-a", "key-a", &limit, nil, now)
	// Independent meters model gateway replicas sharing a local database.
	meters := []*LocalKeyMeter{NewLocalKeyMeter(db), NewLocalKeyMeter(db)}
	for _, m := range meters {
		m.now = func() time.Time { return now }
	}
	var accepted, blocked atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := meters[i%2].AcquireSpend(context.Background(), SpendAttempt{AttemptID: uuid.NewString(), OrgID: "instance-a", APIKeyID: "key-a", EstimateMicros: 250000})
			switch {
			case err == nil:
				accepted.Add(1)
			case connect.CodeOf(err) == connect.CodeResourceExhausted:
				blocked.Add(1)
			default:
				t.Errorf("unexpected admission: %v", err)
			}
		}(i)
	}
	wg.Wait()
	require.Equal(t, int64(4), accepted.Load())
	require.Equal(t, int64(26), blocked.Load())
	restarted := NewLocalKeyMeter(db)
	restarted.now = meters[0].now
	_, err := restarted.AcquireSpend(context.Background(), SpendAttempt{AttemptID: uuid.NewString(), OrgID: "instance-a", APIKeyID: "key-a", EstimateMicros: 1})
	require.Equal(t, connect.CodeResourceExhausted, connect.CodeOf(err))
	var id string
	require.NoError(t, db.Get(&id, `SELECT id::text FROM api_key_local_spend_attempts LIMIT 1`))
	cost := int64(300000)
	unit := SettleUnit{ID: id, OrgID: "instance-a", Attempt: &AttemptRecord{APIKeyID: "key-a", EstCostMicros: &cost, InputTokens: 123, OutputTokens: 45}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	restarted.Settle(ctx, unit) // Disconnecting cannot discard usage.
	cost = 990000
	restarted.Settle(context.Background(), unit) // Duplicate settlement must not change it.
	usage, err := restarted.ReadSpend(context.Background(), "instance-a", []string{"key-a"})
	require.NoError(t, err)
	require.Equal(t, LocalKeyWindow{SpentMicros: 300000, PendingMicros: 750000, InputTokens: 123, OutputTokens: 45, Attempts: 4}, usage["key-a"].Today)
	require.Equal(t, usage["key-a"].Today, usage["key-a"].Month)
	// The authoritative tables must also survive a migration rollback/reapply.
	for _, file := range []string{"down.sql", "up.sql"} {
		sql, err := os.ReadFile(filepath.Join(repoRoot(t), "internal/database/migrations/sql/postgres/api_key_local_spend_20261130170000", file))
		require.NoError(t, err)
		_, err = db.Exec(string(sql))
		require.NoError(t, err)
	}
	after, err := restarted.ReadSpend(context.Background(), "instance-a", []string{"key-a"})
	require.NoError(t, err)
	require.Equal(t, usage, after)
}

func TestLocalKeyWindowsEditsAndTenantIsolation(t *testing.T) {
	db := localKeyDB(t)
	now := time.Date(2026, 11, 29, 23, 59, 59, 0, time.UTC)
	m := NewLocalKeyMeter(db)
	m.now = func() time.Time { return now }
	daily, monthly := int64(1000000), int64(2000000)
	localLimits(t, db, "instance-a", "key-a", &daily, &monthly, now)
	admit := func(tenant, key string, estimate int64, unpriced bool) error {
		_, err := m.AcquireSpend(context.Background(), SpendAttempt{AttemptID: uuid.NewString(), OrgID: tenant, APIKeyID: key, EstimateMicros: estimate, Unpriced: unpriced})
		return err
	}
	require.NoError(t, admit("instance-a", "key-a", 1000000, false))
	require.Equal(t, connect.CodeResourceExhausted, connect.CodeOf(admit("instance-a", "key-a", 1, false)))
	require.NoError(t, admit("instance-a", "key-b", 9000000, true))
	require.NoError(t, admit("org-c", "key-c", 9000000, true)) // Empty instance_id falls back to org.
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(admit("org-c", "key-a", 1, false)))
	foreign, err := m.ReadSpend(context.Background(), "org-c", []string{"key-a"})
	require.NoError(t, err)
	require.Empty(t, foreign)
	now = now.Add(time.Second) // Midnight UTC resets only the daily window.
	usage, err := m.ReadSpend(context.Background(), "instance-a", []string{"key-a"})
	require.NoError(t, err)
	require.Zero(t, usage["key-a"].Today.PendingMicros)
	require.Equal(t, int64(1000000), usage["key-a"].Month.PendingMicros)
	require.NoError(t, admit("instance-a", "key-a", 1000000, false))
	zero := int64(0)
	localLimits(t, db, "instance-a", "key-a", &zero, nil, now)
	usage, err = m.ReadSpend(context.Background(), "instance-a", []string{"key-a"})
	require.NoError(t, err)
	require.Zero(t, usage["key-a"].DailyMicros)
	require.Equal(t, monthly, usage["key-a"].MonthlyMicros)
	require.Equal(t, connect.CodeResourceExhausted, connect.CodeOf(admit("instance-a", "key-a", 1, false)))
	now = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	require.NoError(t, admit("instance-a", "key-a", 1500000, false))
	monthly = 1000000
	localLimits(t, db, "instance-a", "key-a", nil, &monthly, now)
	require.Equal(t, connect.CodeResourceExhausted, connect.CodeOf(admit("instance-a", "key-a", 1, false)))
	// Stale updates and edits to the other window cannot reopen the budget.
	localLimits(t, db, "instance-a", "key-a", nil, &zero, now.Add(-time.Second))
	require.Equal(t, connect.CodeResourceExhausted, connect.CodeOf(admit("instance-a", "key-a", 1, false)))
	localLimits(t, db, "instance-a", "key-a", nil, &zero, now.Add(time.Second))
	require.NoError(t, admit("instance-a", "key-a", 1, true))
}

func TestLocalKeyUnpricedRevokedAndUnavailableFailClosed(t *testing.T) {
	db := localKeyDB(t)
	m := NewLocalKeyMeter(db)
	cap := int64(1000000)
	localLimits(t, db, "instance-a", "key-a", &cap, nil, time.Now())
	for _, id := range []string{"", uuid.NewString()} { // Includes optional modality checks without an attempt.
		_, err := m.AcquireSpend(context.Background(), SpendAttempt{AttemptID: id, OrgID: "instance-a", APIKeyID: "key-a", Unpriced: true})
		require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
	}
	id := uuid.NewString()
	_, err := m.AcquireSpend(context.Background(), SpendAttempt{AttemptID: id, OrgID: "instance-a", APIKeyID: "key-a", EstimateMicros: 1000000})
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE api_keys SET revoked=true WHERE id='key-a'`)
	require.NoError(t, err)
	_, err = m.AcquireSpend(context.Background(), SpendAttempt{OrgID: "instance-a", APIKeyID: "key-a"})
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	cost := int64(500000)
	require.NoError(t, m.settle(context.Background(), SettleUnit{ID: id, OrgID: "instance-a", Attempt: &AttemptRecord{APIKeyID: "key-a", EstCostMicros: &cost}}))
	usage, err := m.ReadSpend(context.Background(), "instance-a", []string{"key-a"})
	require.NoError(t, err)
	require.Equal(t, cost, usage["key-a"].Today.SpentMicros)
	_, err = m.AcquireSpend(context.Background(), SpendAttempt{APIKeyID: "key-b"})
	require.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
	require.NoError(t, db.Close())
	_, err = m.AcquireSpend(context.Background(), SpendAttempt{OrgID: "instance-a", APIKeyID: "key-b"})
	require.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
	_, err = m.ReadSpend(context.Background(), "instance-a", []string{"key-b"})
	require.Error(t, err)
	// Dashboard/session inference with no API key does not invent a key budget.
	_, err = m.AcquireSpend(context.Background(), SpendAttempt{})
	require.NoError(t, err)
}

func TestLocalKeySettlementIsAtomicAcrossUTCBoundary(t *testing.T) {
	db := localKeyDB(t)
	now := time.Date(2026, 11, 29, 23, 59, 59, 0, time.UTC)
	m := NewLocalKeyMeter(db)
	m.now = func() time.Time { return now }
	cap := int64(1000000)
	localLimits(t, db, "instance-a", "key-a", &cap, nil, now)
	id := uuid.NewString()
	_, err := m.AcquireSpend(context.Background(), SpendAttempt{AttemptID: id, OrgID: "instance-a", APIKeyID: "key-a", EstimateMicros: 1000000})
	require.NoError(t, err)
	now = now.Add(time.Second)
	cost := int64(800000)
	u := SettleUnit{ID: id, OrgID: "instance-a", Attempt: &AttemptRecord{APIKeyID: "key-a", EstCostMicros: &cost}}
	// A counter failure after the ledger UPDATE must roll back both writes.
	_, err = db.Exec(`CREATE FUNCTION fail_counter_update() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'test counter failure'; END $$;
      CREATE TRIGGER fail_counter BEFORE UPDATE ON api_key_local_spend_daily FOR EACH ROW EXECUTE FUNCTION fail_counter_update();`)
	require.NoError(t, err)
	require.Error(t, m.settle(context.Background(), u))
	var settled bool
	require.NoError(t, db.Get(&settled, `SELECT cost_micros IS NOT NULL FROM api_key_local_spend_attempts WHERE id=$1`, id))
	require.False(t, settled)
	before, err := m.ReadSpend(context.Background(), "instance-a", []string{"key-a"})
	require.NoError(t, err)
	require.Equal(t, int64(1000000), before["key-a"].Month.PendingMicros)
	_, err = db.Exec(`DROP TRIGGER fail_counter ON api_key_local_spend_daily`)
	require.NoError(t, err)
	require.NoError(t, m.settle(context.Background(), u))
	after, err := m.ReadSpend(context.Background(), "instance-a", []string{"key-a"})
	require.NoError(t, err)
	require.Equal(t, int64(800000), after["key-a"].Month.SpentMicros)
	require.Zero(t, after["key-a"].Month.PendingMicros)
	require.Equal(t, LocalKeyWindow{}, after["key-a"].Today, "late settlement belongs to its original UTC day")
}

func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	require.True(t, ok)
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}
