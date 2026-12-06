// Package entryaccesstest sets up platform policy fixtures for entry-site tests.
package entryaccesstest

import (
	"context"
	"os"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/jmoiron/sqlx"
)

// StartGateway runs the real initial policy refresh on the test pool before
// request expectations are installed. No organizations opt into enforcement.
func StartGateway(db *sqlx.DB, mock sqlmock.Sqlmock) {
	floor, set := os.LookupEnv("EVS_ACCESS_ENTRY_MODE")
	if !set {
		floor = os.Getenv("MF_ACCESS_ENTRY_MODE")
	}
	if entryaccess.ParseMode(floor) != entryaccess.Shadow {
		return
	}
	mock.ExpectQuery("SELECT o.id::text FROM everstack.organizations").WillReturnRows(sqlmock.NewRows([]string{"id"}))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	entryaccess.WatchEnforcingOrganizations(ctx, db)
}

// NewShadowPool returns a separate platform policy pool with a completed startup refresh.
func NewShadowPool(t *testing.T) *sqlx.DB {
	t.Helper()
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	db := sqlx.NewDb(raw, "sqlmock")
	StartGateway(db, mock)
	return db
}
