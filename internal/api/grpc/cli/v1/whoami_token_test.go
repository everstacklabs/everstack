package v1

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	clipb "github.com/everstacklabs/everstack/pkg/grpc/everstack/cli/v1"
	"github.com/jmoiron/sqlx"
)

func TestWhoamiFallsBackToVerifiedDeviceIdentity(t *testing.T) {
	db, m, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tokens, err := deviceauth.NewTokenManager([]byte("01234567890123456789012345678901"), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := tokens.Issue(deviceauth.Identity{UserID: "user", OrganizationID: "org", ClientID: "evs-cli", Email: "member@example.org", OrganizationSlug: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	m.ExpectQuery("SELECT email FROM users").WithArgs("user").WillReturnError(sql.ErrNoRows)
	m.ExpectQuery("SELECT slug FROM organizations").WithArgs("org").WillReturnError(sql.ErrNoRows)
	req := connect.NewRequest(&clipb.WhoamiRequest{})
	req.Header().Set("Authorization", "Bearer "+tok)
	got, err := NewCLIServer(sqlx.NewDb(db, "sqlmock"), tokens).Whoami(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if got.Msg.Email != "member@example.org" || got.Msg.OrgSlug != "acme" {
		t.Fatalf("missing verified identity: %v", got.Msg)
	}
	if err := m.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
