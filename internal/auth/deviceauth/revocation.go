package deviceauth

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jmoiron/sqlx"
)

// CredentialsRevoked reports whether every credential of the Everstack user
// was revoked at or after the moment a CLI token was issued, so the token
// must be refused although its signature and expiry are fine.
// everstack.user_credential_revocations is written when an account is
// secured after an email change its owner did not make.
//
// iat has whole-second precision, so a token issued in the same second as
// the revocation is refused too; signing in again issues a fresh one.
//
// A banned user (an active row in everstack.user_bans) is refused whenever
// the token was issued: a ban outlives every token minted after it, which a
// revocation stamp alone does not.
//
// A database without either table (this code deployed ahead of the
// migration that adds it, or a self-hosted gateway with no platform schema)
// has revoked or banned nothing, so that table's answer is false. The two
// are read separately so a missing user_bans table never switches off the
// revocation check.
func CredentialsRevoked(
	ctx context.Context,
	db sqlx.QueryerContext,
	everstackUserID string,
	issuedAt time.Time,
) (bool, error) {
	var revokedAt sql.NullTime
	err := sqlx.GetContext(
		ctx,
		db,
		&revokedAt,
		`SELECT revoked_at FROM everstack.user_credential_revocations WHERE user_id::text = $1`,
		everstackUserID,
	)
	switch {
	case errors.Is(err, sql.ErrNoRows), missingPlatformTable(err):
	case err != nil:
		return false, err
	case revokedAt.Valid && !issuedAt.After(revokedAt.Time):
		return true, nil
	}
	return UserBanned(ctx, db, everstackUserID)
}

// UserBanned reports whether the Everstack user has a ban in force, matched
// by user id or by the email the ban recorded (a ban made against an older
// row for the same address still holds). A database without
// everstack.user_bans has banned nobody.
func UserBanned(ctx context.Context, db sqlx.QueryerContext, everstackUserID string) (bool, error) {
	var banned bool
	err := sqlx.GetContext(
		ctx,
		db,
		&banned,
		`SELECT EXISTS (
		   SELECT 1 FROM everstack.user_bans ban
		    WHERE ban.lifted_at IS NULL
		      AND (ban.user_id::text = $1
		           OR ban.email_lower = (
		                SELECT lower(u.email) FROM everstack.users u WHERE u.id::text = $1))
		 )`,
		everstackUserID,
	)
	if missingPlatformTable(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return banned, nil
}

func missingPlatformTable(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "42P01", // undefined_table
			"3F000": // invalid_schema_name
			return true
		}
	}
	return false
}
