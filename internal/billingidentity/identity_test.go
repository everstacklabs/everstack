package billingidentity

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
)

func TestResolveActiveOrganizationUsesActiveInstanceQuery(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("create sqlmock: %v", err)
	}
	defer db.Close()

	const (
		organizationID = "11111111-1111-1111-1111-111111111111"
		instanceID     = "22222222-2222-2222-2222-222222222222"
	)
	mock.ExpectQuery(`managed_instances AS mi ON mi[.]organization_id = o[.]id AND mi[.]deleted_at IS NULL`).
		WithArgs(instanceID).
		WillReturnRows(sqlmock.NewRows([]string{"organization_id", "plan_tier"}).
			AddRow(organizationID, "basic"))

	organization, err := ResolveActiveOrganization(context.Background(), sqlx.NewDb(db, "sqlmock"), instanceID)
	if err != nil {
		t.Fatalf("resolve active organization: %v", err)
	}
	if organization.ID != organizationID || organization.Tier != "basic" {
		t.Fatalf("organization = %#v", organization)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
