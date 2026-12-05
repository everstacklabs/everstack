package settings

import (
	"errors"
	"os"
	"testing"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/pkg/tenant"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
)

// Use only a disposable test database. This verifies the actual migration,
// membership checks, transaction/audit behavior and concurrent compare-and-swap.
func TestPostgresRetentionPolicy(t *testing.T) {
	dsn := os.Getenv("EVS_RETENTION_TEST_DSN")
	if dsn == "" {
		t.Skip("EVS_RETENTION_TEST_DSN is not set")
	}
	db, err := sqlx.ConnectContext(t.Context(), "pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	migration, err := os.ReadFile("../../database/migrations/sql/postgres/data_retention_policies_20261130000000/up.sql")
	if err != nil {
		t.Fatal(err)
	}
	cloudMigration, err := os.ReadFile("../../../services/cloud/internal/database/migrations/postgres/data_retention_policies_20261130000001/up.sql")
	if err != nil {
		t.Fatal(err)
	}
	// Both binaries can apply their distinct, idempotent migrations to one DB.
	for _, ddl := range [][]byte{migration, cloudMigration} {
		if _, err := db.ExecContext(t.Context(), string(ddl)); err != nil {
			t.Fatal(err)
		}
	}
	_, err = db.ExecContext(t.Context(), `CREATE TABLE everstack.organization_members (organization_id UUID, user_id UUID, role TEXT, PRIMARY KEY(organization_id,user_id));
	INSERT INTO everstack.organization_members VALUES
	('00000000-0000-0000-0000-000000000001','00000000-0000-0000-0000-000000000011','owner'),
	('00000000-0000-0000-0000-000000000001','00000000-0000-0000-0000-000000000012','member');`)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(db, nil, true)
	ctx := tenant.WithConfig(t.Context(), &tenant.Config{OrganizationID: "00000000-0000-0000-0000-000000000001", InstanceID: "instance-a"})
	ctx = contextkeys.WithUserID(ctx, "00000000-0000-0000-0000-000000000011")
	initial, err := store.Settings(ctx)
	if err != nil || initial.Enabled() || !initial.CanManage {
		t.Fatalf("initial %+v %v", initial, err)
	}
	on, err := store.Update(ctx, true, true, 0)
	if err != nil || !on.Enabled() || on.Organization.Version != 1 {
		t.Fatalf("enable %+v %v", on, err)
	}
	otherInstance := tenant.WithConfig(ctx, &tenant.Config{OrganizationID: on.Scope.OrganizationID, InstanceID: "instance-b"})
	replica := NewStore(db, nil, true)
	if enabled, err := replica.Resolve(otherInstance); err != nil || !enabled {
		t.Fatalf("inheritance %v %v", enabled, err)
	}
	otherOrg := tenant.WithConfig(ctx, &tenant.Config{OrganizationID: "00000000-0000-0000-0000-000000000002", InstanceID: "other"})
	if enabled, err := replica.Resolve(otherOrg); err != nil || enabled {
		t.Fatalf("isolation %v %v", enabled, err)
	}
	if result, err := store.Update(ctx, false, false, 0); err != nil || !result.Enabled() {
		t.Fatalf("instance weakened organization: %+v %v", result, err)
	}
	if _, err := store.Update(ctx, true, false, 0); !errors.Is(err, ErrVersion) {
		t.Fatalf("stale update %v", err)
	}
	member := contextkeys.WithUserID(ctx, "00000000-0000-0000-0000-000000000012")
	member = contextkeys.WithUserRole(member, "owner")
	if _, err := store.Update(member, true, false, 1); !errors.Is(err, ErrOwner) {
		t.Fatalf("member update %v", err)
	}
	if result, err := store.Update(ctx, true, false, 1); err != nil || result.Enabled() {
		t.Fatalf("disable %+v %v", result, err)
	}
	if result, err := store.Update(otherInstance, false, true, 0); err != nil || !result.Enabled() {
		t.Fatalf("instance opt in %+v %v", result, err)
	}
	if enabled, err := replica.Resolve(ctx); err != nil || enabled {
		t.Fatalf("instance policy crossed boundary %v %v", enabled, err)
	}
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() { _, err := store.Update(ctx, true, true, 2); results <- err }()
	}
	wins, conflicts := 0, 0
	for i := 0; i < 2; i++ {
		err := <-results
		if err == nil {
			wins++
		} else if errors.Is(err, ErrVersion) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if wins != 1 || conflicts != 1 {
		t.Fatalf("wins=%d conflicts=%d", wins, conflicts)
	}
	var audits int
	if err := db.GetContext(ctx, &audits, `SELECT count(*) FROM everstack.data_retention_audit`); err != nil || audits != 5 {
		t.Fatalf("audits=%d err=%v", audits, err)
	}

	// The auth service has no instance in scope: it names the organization
	// and the signed-in person. Its writes land on the row a gateway request
	// for any instance of that organization resolves.
	const (
		org       = "00000000-0000-0000-0000-000000000001"
		owner     = "00000000-0000-0000-0000-000000000011"
		memberID  = "00000000-0000-0000-0000-000000000012"
		strangerA = "00000000-0000-0000-0000-000000000099"
	)
	bare := t.Context()
	current, err := store.OrganizationSettings(bare, org, owner)
	if err != nil || !current.Organization.Enabled || !current.CanManage {
		t.Fatalf("organization read %+v %v", current, err)
	}
	off, err := store.UpdateOrganization(bare, org, owner, false, current.Organization.Version)
	if err != nil || off.Organization.Enabled {
		t.Fatalf("organization disable %+v %v", off, err)
	}
	if enabled, err := replica.Resolve(ctx); err != nil || enabled {
		t.Fatalf("gateway still protected after the organization turned it off: %v %v", enabled, err)
	}
	on, err = store.UpdateOrganization(bare, org, owner, true, off.Organization.Version)
	if err != nil || !on.Organization.Enabled {
		t.Fatalf("organization enable %+v %v", on, err)
	}
	if enabled, err := replica.Resolve(ctx); err != nil || !enabled {
		t.Fatalf("gateway did not pick up the organization policy: %v %v", enabled, err)
	}
	if _, err := store.UpdateOrganization(bare, org, owner, false, off.Organization.Version); !errors.Is(err, ErrVersion) {
		t.Fatalf("stale organization update %v", err)
	}
	for _, actor := range []string{memberID, strangerA, ""} {
		if _, err := store.UpdateOrganization(bare, org, actor, false, on.Organization.Version); !errors.Is(err, ErrOwner) {
			t.Fatalf("actor %q changed the organization policy: %v", actor, err)
		}
	}
	if view, err := store.OrganizationSettings(bare, org, memberID); err != nil || view.CanManage || !view.Organization.Enabled {
		t.Fatalf("member read %+v %v", view, err)
	}
	if _, err := store.OrganizationSettings(bare, org, strangerA); !errors.Is(err, ErrMember) {
		t.Fatalf("non-member read %v", err)
	}
	if _, err := store.OrganizationSettings(bare, "", owner); !errors.Is(err, ErrScope) {
		t.Fatalf("read without an organization %v", err)
	}
	if err := db.GetContext(ctx, &audits, `SELECT count(*) FROM everstack.data_retention_audit`); err != nil || audits != 7 {
		t.Fatalf("audits after organization writes=%d err=%v", audits, err)
	}
}
