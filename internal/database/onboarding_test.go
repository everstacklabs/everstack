package database

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/onboarding/onboardingtest"
	"github.com/jmoiron/sqlx"
)

func TestOnboardingAgentCreatedProjection(t *testing.T) {
	recorder := onboardingtest.Install(t)
	raw, mock, err := sqlmock.New(sqlmock.ValueConverterOption(functionArrayConverter{}))
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	pm := &ProjectionManager{db: sqlx.NewDb(raw, "sqlmock")}
	mock.ExpectExec(`INSERT INTO agent_definitions`).WillReturnResult(sqlmock.NewResult(0, 1))
	event := projectionUpdateEvent(t, "agent.created", map[string]interface{}{"id": "agent", "tenant_id": "tenant"})
	if err := pm.handleAgentCreated(context.Background(), event); err != nil {
		t.Fatal(err)
	}
	recorder.Want(t, "tenant", "a1")
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
