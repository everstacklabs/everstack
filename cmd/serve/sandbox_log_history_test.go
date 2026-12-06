package serve

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
	"github.com/everstacklabs/everstack/internal/enterprise"
	"github.com/jmoiron/sqlx"
)

type logRetentionMonitor struct {
	enterprise.LicenseMonitor
	state    enterprise.LicenseState
	unloaded bool
}

func (m logRetentionMonitor) GetLicenseState() *enterprise.LicenseState {
	if m.unloaded {
		return nil
	}
	return &m.state
}

func TestSandboxLogRetention(t *testing.T) {
	for _, tc := range []struct {
		name    string
		monitor enterprise.LicenseMonitor
		config  validator.SandboxLogHistoryConfig
		want    int
	}{
		{name: "community", want: 1},
		{name: "community no-op monitor", monitor: enterprise.LicenseMonitorFromContext(context.Background()), want: 1},
		{name: "explicitly unlicensed", monitor: logRetentionMonitor{state: enterprise.LicenseState{Status: "unlicensed"}}, want: 1},
		{name: "license not loaded", monitor: logRetentionMonitor{unloaded: true}},
		{name: "spend limits loaded before license", monitor: logRetentionMonitor{}},
		{name: "older Build license", monitor: logRetentionMonitor{state: enterprise.LicenseState{Active: true, Tier: "basic"}}, want: 30},
		{
			name: "limit delivered by the license monitor",
			monitor: logRetentionMonitor{state: enterprise.LicenseState{
				Active: true, Tier: "pro",
				UsageLimits: []enterprise.UsageLimit{{Type: enterprise.UsageTypeSandboxLogRetention, Limit: 75}},
			}},
			want: 75,
		},
		{
			name:    "Enterprise config override",
			monitor: logRetentionMonitor{state: enterprise.LicenseState{Active: true, Tier: "enterprise"}},
			config:  validator.SandboxLogHistoryConfig{EnterpriseRetentionDays: 120},
			want:    120,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			days, known := sandboxLogRetention(false, nil, tc.monitor, tc.config)(context.Background(), "sandbox-owner")
			if known != (tc.want > 0) || days != tc.want {
				t.Fatalf("got days=%d known=%v, want %d days", days, known, tc.want)
			}
		})
	}
}

func TestManagedSandboxLogRetentionUsesCurrentTenantTier(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	daysFor := sandboxLogRetention(true, sqlx.NewDb(db, "sqlmock"), nil, validator.SandboxLogHistoryConfig{})
	query := `SELECT .* FROM everstack\.organizations`
	for _, tc := range []struct {
		tenant, tier string
		days         int
	}{
		{"instance-a", "pro", 90},
		{"instance-b", "basic", 30},
		{"instance-a", "free", 1},
		{"instance-a", "starter", 1},
		{"instance-b", " BUILD ", 30},
		{"instance-c", "scale", 90},
		{"instance-d", "future-tier", 0},
	} {
		mock.ExpectQuery(query).WithArgs(tc.tenant).
			WillReturnRows(sqlmock.NewRows([]string{"organization_id", "plan_tier"}).AddRow("org-for-"+tc.tenant, tc.tier))
		if days, known := daysFor(context.Background(), tc.tenant); known != (tc.days > 0) || days != tc.days {
			t.Errorf("%s (%s) got days=%d known=%v, want %d days", tc.tenant, tc.tier, days, known, tc.days)
		}
	}
	mock.ExpectQuery(query).WithArgs("unknown").WillReturnError(sql.ErrNoRows)
	if days, known := daysFor(context.Background(), "unknown"); known || days != 0 {
		t.Fatalf("unresolved plan got days=%d known=%v", days, known)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

type historySchemaTestConn struct {
	driver.Conn
	query func(context.Context, string) driver.Row
}

func (c historySchemaTestConn) QueryRow(ctx context.Context, sql string, _ ...any) driver.Row {
	return c.query(ctx, sql)
}

type historySchemaTestRow struct {
	driver.Row
	exists uint8
	err    error
}

func (r historySchemaTestRow) Scan(dest ...any) error {
	if r.err == nil {
		*dest[0].(*uint8) = r.exists
	}
	return r.err
}

func TestSandboxLogHistoryStartupRequiresSchema(t *testing.T) {
	for _, tc := range []struct {
		name string
		row  historySchemaTestRow
		want bool
	}{
		{name: "present", row: historySchemaTestRow{exists: 1}, want: true},
		{name: "missing"},
		{name: "unreachable", row: historySchemaTestRow{err: errors.New("test database unavailable")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probes := 0
			conn := historySchemaTestConn{query: func(ctx context.Context, sql string) driver.Row {
				probes++
				if _, bounded := ctx.Deadline(); !bounded || !strings.Contains(sql, "sandbox_logs") {
					t.Errorf("expected a bounded probe for sandbox_logs, got %q", sql)
				}
				return tc.row
			}}
			store := sandboxLogHistoryStore(context.Background(), conn)
			if (store != nil) != tc.want || probes != 1 {
				t.Errorf("history enabled=%v after %d schema probes, want enabled=%v after one probe",
					store != nil, probes, tc.want)
			}
		})
	}
}
