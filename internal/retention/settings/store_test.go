package settings

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/pkg/tenant"
	"github.com/jmoiron/sqlx"
)

func policyStore(t *testing.T) (*Store, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return NewStore(sqlx.NewDb(db, "sqlmock"), nil, true), mock
}

func TestPolicyInheritanceAndIsolation(t *testing.T) {
	s, mock := policyStore(t)
	for _, tc := range []struct {
		org, instance       string
		orgOn, instOn, want bool
	}{
		{"org-a", "a1", true, false, true},
		{"org-a", "a2", true, false, true},
		{"org-b", "b1", false, true, true},
		{"org-b", "b2", false, false, false},
	} {
		mock.ExpectQuery("SELECT instance_id, enabled, version").WithArgs(tc.org, tc.instance).
			WillReturnRows(sqlmock.NewRows([]string{"instance_id", "enabled", "version"}).AddRow("", tc.orgOn, 1).AddRow(tc.instance, tc.instOn, 2))
		ctx := tenant.WithConfig(t.Context(), &tenant.Config{OrganizationID: tc.org, InstanceID: tc.instance})
		got, err := s.Resolve(ctx)
		if err != nil || got != tc.want {
			t.Fatalf("%s/%s: enabled=%v err=%v", tc.org, tc.instance, got, err)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestNoPolicyDefaultsToStandardButDatabaseErrorsPropagate(t *testing.T) {
	s, mock := policyStore(t)
	ctx := tenant.WithConfig(t.Context(), &tenant.Config{OrganizationID: "org", InstanceID: "instance"})
	mock.ExpectQuery("SELECT instance_id, enabled, version").WithArgs("org", "instance").WillReturnRows(sqlmock.NewRows([]string{"instance_id", "enabled", "version"}))
	if enabled, err := s.Resolve(ctx); enabled || err != nil {
		t.Fatalf("default: %v %v", enabled, err)
	}
	mock.ExpectQuery("SELECT instance_id, enabled, version").WillReturnError(errors.New("database unavailable"))
	if _, err := s.Resolve(ctx); err == nil {
		t.Fatal("database failure became an off policy")
	}
	if _, err := s.Scope(t.Context()); !errors.Is(err, ErrScope) {
		t.Fatal("unscoped request accepted")
	}
}

func TestOnlyFreshDatabaseOwnerCanWrite(t *testing.T) {
	for _, role := range []string{"admin", "member", "viewer", ""} {
		t.Run(role, func(t *testing.T) {
			s, mock := policyStore(t)
			ctx := tenant.WithConfig(t.Context(), &tenant.Config{OrganizationID: "org-a", InstanceID: "a1"})
			ctx = contextkeys.WithUserID(ctx, "user")
			ctx = contextkeys.WithUserRole(ctx, "owner") // Stale/forged role must not suffice.
			mock.ExpectBegin()
			q := mock.ExpectQuery("SELECT role.*FOR SHARE").WithArgs("org-a", "user")
			if role == "" {
				q.WillReturnError(sql.ErrNoRows)
			} else {
				q.WillReturnRows(sqlmock.NewRows([]string{"role"}).AddRow(role))
			}
			mock.ExpectRollback()
			if _, err := s.Update(ctx, true, true, 0); !errors.Is(err, ErrOwner) {
				t.Fatalf("got %v", err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestOwnerUpdateIsVersionedAuditedAndScoped(t *testing.T) {
	for i, organization := range []bool{false, true, false, true} {
		s, mock := policyStore(t)
		ctx := tenant.WithConfig(t.Context(), &tenant.Config{OrganizationID: "org-a", InstanceID: "a1"})
		if i < 2 {
			ctx = contextkeys.WithUserID(ctx, "owner")
		} else {
			// Managed dashboard sessions carry only the cloud user ID; it
			// must authorize the write and become the audit actor.
			ctx = contextkeys.WithCloudUserID(ctx, "owner")
		}
		instance := "a1"
		if organization {
			instance = ""
		}
		mock.ExpectBegin()
		mock.ExpectQuery("SELECT role.*FOR SHARE").WithArgs("org-a", "owner").WillReturnRows(sqlmock.NewRows([]string{"role"}).AddRow("owner"))
		mock.ExpectQuery("INSERT INTO everstack.data_retention_policies").WithArgs("org-a", instance, true, "owner", int64(0)).WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow(1))
		mock.ExpectExec("INSERT INTO everstack.data_retention_audit").WithArgs("org-a", instance, true, int64(1), "owner").WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectCommit()
		mock.ExpectQuery("SELECT role").WithArgs("org-a", "owner").WillReturnRows(sqlmock.NewRows([]string{"role"}).AddRow("owner"))
		mock.ExpectQuery("SELECT instance_id, enabled, version").WithArgs("org-a", "a1").WillReturnRows(sqlmock.NewRows([]string{"instance_id", "enabled", "version"}).AddRow(instance, true, 1))
		out, err := s.Update(ctx, organization, true, 0)
		if err != nil || !out.Enabled() || !out.CanManage {
			t.Fatalf("got %+v %v", out, err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStaleVersionCannotOverwritePolicy(t *testing.T) {
	s, mock := policyStore(t)
	ctx := tenant.WithConfig(t.Context(), &tenant.Config{OrganizationID: "org-a", InstanceID: "a1"})
	ctx = contextkeys.WithUserID(ctx, "owner")
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT role.*FOR SHARE").WillReturnRows(sqlmock.NewRows([]string{"role"}).AddRow("owner"))
	mock.ExpectQuery("INSERT INTO everstack.data_retention_policies").WillReturnError(sql.ErrNoRows)
	mock.ExpectQuery("UPDATE everstack.data_retention_policies").WithArgs("org-a", "a1", false, "owner", int64(2)).WillReturnError(sql.ErrNoRows)
	mock.ExpectRollback()
	if _, err := s.Update(ctx, false, false, 2); !errors.Is(err, ErrVersion) {
		t.Fatalf("got %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestMissingPlatformDatabaseNeverUsesAnEmptyTenantPolicy(t *testing.T) {
	s := NewStore(nil, nil, true)
	ctx := tenant.WithConfig(t.Context(), &tenant.Config{OrganizationID: "org", InstanceID: "instance"})
	if _, err := s.Resolve(ctx); err == nil {
		t.Fatal("missing platform accepted as default off")
	}
	if _, err := s.Settings(ctx); err == nil {
		t.Fatal("settings read accepted")
	}
	if _, err := s.Update(ctx, false, false, 0); err == nil {
		t.Fatal("settings update accepted")
	}
	if _, err := s.AnyEnabled(ctx); err == nil {
		t.Fatal("unscoped logs fail open")
	}
}

func TestOrganizationGatewayIdentityResolvesWithoutAnInstance(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		s, mock := policyStore(t)
		ctx := contextkeys.WithTenantID(t.Context(), "org-a")
		mock.ExpectQuery("SELECT organization_id::text FROM everstack.managed_instances").WithArgs("org-a").WillReturnError(sql.ErrNoRows)
		mock.ExpectQuery("SELECT id::text FROM everstack.organizations").WithArgs("org-a").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("org-a"))
		mock.ExpectQuery("SELECT EXISTS.*organization_id = ").WithArgs("org-a").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(enabled))
		got, err := s.Resolve(ctx)
		if err != nil || got != enabled {
			t.Fatalf("enabled=%v got=%v err=%v", enabled, got, err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOrganizationIdentityCannotWriteAnUnscopedInstancePolicy(t *testing.T) {
	s, mock := policyStore(t)
	ctx := contextkeys.WithUserID(contextkeys.WithTenantID(t.Context(), "org-a"), "owner")
	mock.ExpectQuery("SELECT organization_id::text FROM everstack.managed_instances").WithArgs("org-a").WillReturnError(sql.ErrNoRows)
	mock.ExpectQuery("SELECT id::text FROM everstack.organizations").WithArgs("org-a").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("org-a"))
	if _, err := s.Update(ctx, false, true, 0); !errors.Is(err, ErrScope) {
		t.Fatalf("got %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestAPIKeyCannotManagePolicyEvenWithAnOwnerUserInContext(t *testing.T) {
	s, mock := policyStore(t)
	ctx := tenant.WithConfig(t.Context(), &tenant.Config{OrganizationID: "org-a", InstanceID: "a1"})
	ctx = contextkeys.WithAuthenticatedAPIKeyID(ctx, "a1", "key-hash", "key-id")
	ctx = contextkeys.WithUserID(ctx, "owner")
	ctx = contextkeys.WithCloudUserID(ctx, "owner")
	if _, err := s.Settings(ctx); !errors.Is(err, ErrMember) {
		t.Fatalf("read: %v", err)
	}
	if _, err := s.Update(ctx, true, true, 0); !errors.Is(err, ErrOwner) {
		t.Fatalf("write: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestOrganizationSettingsReportConservativeEffectivePolicy(t *testing.T) {
	s, mock := policyStore(t)
	mock.ExpectQuery("SELECT instance_id, enabled, version").WithArgs("org-a", "").WillReturnRows(sqlmock.NewRows([]string{"instance_id", "enabled", "version"}).AddRow("", false, 2).AddRow("a1", true, 1))
	result, err := s.Read(t.Context(), Scope{OrganizationID: "org-a"})
	if err != nil || !result.Enabled() || result.Organization.Enabled || result.Instance.Enabled {
		t.Fatalf("got %+v %v", result, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
