package deviceauth

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jmoiron/sqlx"
)

const revocationQuery = `SELECT revoked_at FROM everstack\.user_credential_revocations`
const banQuery = `FROM everstack\.user_bans`

func newRevocationMock(t *testing.T) (*sqlx.DB, sqlmock.Sqlmock) {
	t.Helper()
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("unmet SQL expectations: %v", err)
		}
		_ = raw.Close()
	})
	return sqlx.NewDb(raw, "sqlmock"), mock
}

func TestCredentialsRevokedBannedUserRefusedWhateverTheIssueTime(t *testing.T) {
	db, mock := newRevocationMock(t)
	mock.ExpectQuery(revocationQuery).WithArgs("u1").WillReturnError(sql.ErrNoRows)
	mock.ExpectQuery(banQuery).WithArgs("u1").
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))

	revoked, err := CredentialsRevoked(context.Background(), db, "u1", time.Now())
	if err != nil || !revoked {
		t.Fatalf("CredentialsRevoked() = %v, %v; want true, nil", revoked, err)
	}
}

func TestCredentialsRevokedStampSkipsBanLookup(t *testing.T) {
	db, mock := newRevocationMock(t)
	stamp := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	mock.ExpectQuery(revocationQuery).WithArgs("u1").
		WillReturnRows(sqlmock.NewRows([]string{"revoked_at"}).AddRow(stamp))

	revoked, err := CredentialsRevoked(context.Background(), db, "u1", stamp.Add(-time.Minute))
	if err != nil || !revoked {
		t.Fatalf("CredentialsRevoked() = %v, %v; want true, nil", revoked, err)
	}
}

// Code ahead of the bans migration: a missing user_bans is "nobody banned",
// and the revocation stamp keeps deciding.
func TestCredentialsRevokedMissingBansTableIsNotBanned(t *testing.T) {
	for _, code := range []string{"42P01", "3F000"} {
		t.Run(code, func(t *testing.T) {
			db, mock := newRevocationMock(t)
			mock.ExpectQuery(revocationQuery).WithArgs("u1").
				WillReturnRows(sqlmock.NewRows([]string{"revoked_at"}).AddRow(nil))
			mock.ExpectQuery(banQuery).WithArgs("u1").WillReturnError(&pgconn.PgError{Code: code})

			revoked, err := CredentialsRevoked(context.Background(), db, "u1", time.Now())
			if err != nil || revoked {
				t.Fatalf("CredentialsRevoked() = %v, %v; want false, nil", revoked, err)
			}
		})
	}
}

func TestCredentialsRevokedMissingRevocationsTableStillChecksBans(t *testing.T) {
	db, mock := newRevocationMock(t)
	mock.ExpectQuery(revocationQuery).WithArgs("u1").WillReturnError(&pgconn.PgError{Code: "42P01"})
	mock.ExpectQuery(banQuery).WithArgs("u1").
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))

	revoked, err := CredentialsRevoked(context.Background(), db, "u1", time.Now())
	if err != nil || !revoked {
		t.Fatalf("CredentialsRevoked() = %v, %v; want true, nil", revoked, err)
	}
}

// Any other read failure is an error, which every caller answers by refusing.
func TestCredentialsRevokedBanReadErrorIsReturned(t *testing.T) {
	db, mock := newRevocationMock(t)
	mock.ExpectQuery(revocationQuery).WithArgs("u1").WillReturnError(sql.ErrNoRows)
	readErr := errors.New("connection reset")
	mock.ExpectQuery(banQuery).WithArgs("u1").WillReturnError(readErr)

	revoked, err := CredentialsRevoked(context.Background(), db, "u1", time.Now())
	if !errors.Is(err, readErr) || revoked {
		t.Fatalf("CredentialsRevoked() = %v, %v; want false, %v", revoked, err, readErr)
	}
}
