package serve

import (
	"context"
	"database/sql"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
	"github.com/everstacklabs/everstack/internal/enterprise"
	"github.com/jmoiron/sqlx"
)

type logRetentionMonitor struct {
	enterprise.LicenseMonitor
	state enterprise.LicenseState
}

func TestSandboxLogRetention(t *testing.T) {
	for _, tc := range []struct {
		name    string
		monitor enterprise.LicenseMonitor
		config  validator.SandboxLogHistoryConfig
		want    int
	}{
		{name: "community", want: 1},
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
			if !known || days != tc.want {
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
