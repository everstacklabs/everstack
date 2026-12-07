package provider_config

import (
	"context"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/onboarding/onboardingtest"
	"github.com/jmoiron/sqlx"
)

func TestOnboardingTenantProvider(t *testing.T) {
	recorder := onboardingtest.Install(t)
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	repo := NewRepository(sqlx.NewDb(raw, "sqlmock"))
	for _, trial := range []bool{false, true} {
		now := time.Now()
		mock.ExpectQuery(`INSERT INTO provider_configurations`).WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at", "last_used_at"}).AddRow("config", now, now, nil))
		err = repo.UpsertForOrg(context.Background(), "11111111-1111-1111-1111-111111111111", &Configuration{ProviderName: "openai", APIKeyEncrypted: "", IsTrial: trial})
		if err != nil {
			t.Fatal(err)
		}
		if !trial {
			recorder.Want(t, "11111111-1111-1111-1111-111111111111", "r3")
		}
		recorder.None(t)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
