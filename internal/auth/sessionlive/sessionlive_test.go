package sessionlive_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"

	"github.com/everstacklabs/everstack/internal/auth/sessionlive"
	"github.com/everstacklabs/everstack/internal/auth/sessionlive/sessionlivetest"
)

func ns(s string) sql.NullString { return sql.NullString{String: s, Valid: true} }

func TestCheck_LinkShapes(t *testing.T) {
	// No query may run for these shapes: sqlmock fails on any unexpected one.
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer rawDB.Close()
	cases := []struct {
		name string
		link sessionlive.Link
		want sessionlive.Status
	}{
		{"legacy", sessionlive.Link{}, sessionlive.Live},
		{"unknown provider", sessionlive.Link{Provider: ns("some-idp"), SessionID: ns("x")}, sessionlive.Revoked},
		{"provider without id", sessionlive.Link{Provider: ns(sessionlive.BetterAuthProvider)}, sessionlive.Revoked},
		{"id without provider", sessionlive.Link{SessionID: ns("x")}, sessionlive.Revoked},
		{"blank id", sessionlive.Link{Provider: ns(sessionlive.BetterAuthProvider), SessionID: ns("  ")}, sessionlive.Revoked},
	}
	for _, c := range cases {
		got, err := sessionlive.Check(context.Background(), rawDB, c.link)
		if err != nil || got != c.want {
			t.Errorf("%s: got (%v, %v), want (%v, nil)", c.name, got, err, c.want)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestCheck_StoreErrorFailsClosed(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer rawDB.Close()
	mock.ExpectQuery(`FROM identity\.session`).WillReturnError(errors.New("connection reset"))
	got, err := sessionlive.Check(context.Background(), rawDB,
		sessionlive.Link{Provider: ns(sessionlive.BetterAuthProvider), SessionID: ns("s1")})
	if got != sessionlive.Revoked || !errors.Is(err, sessionlive.ErrUnavailable) {
		t.Fatalf("got (%v, %v), want (Revoked, ErrUnavailable)", got, err)
	}
	if sessionlive.IsRejected(err) {
		t.Fatal("a store error must not read as a caller rejection")
	}
}

func TestLookup_NilDBFailsClosed(t *testing.T) {
	if _, err := sessionlive.Lookup(context.Background(), nil, "tok"); !errors.Is(err, sessionlive.ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
}

func TestLookup_Platform(t *testing.T) {
	e := sessionlivetest.NewPlatform(t)
	ctx := context.Background()

	t.Run("live linked session", func(t *testing.T) {
		_, token := e.LinkedSession(t, time.Hour)
		s, err := sessionlive.Lookup(ctx, e.DB, token)
		if err != nil || s.UserID != e.UserID.String() {
			t.Fatalf("got (%+v, %v)", s, err)
		}
	})
	t.Run("signed out", func(t *testing.T) {
		id, token := e.LinkedSession(t, time.Hour)
		e.RevokeIdentitySession(t, id)
		if _, err := sessionlive.Lookup(ctx, e.DB, token); !errors.Is(err, sessionlive.ErrRevoked) {
			t.Fatalf("err = %v, want ErrRevoked", err)
		}
	})
	t.Run("identity session expired", func(t *testing.T) {
		id, token := e.LinkedSession(t, time.Hour)
		e.ExpireIdentitySession(t, id)
		if _, err := sessionlive.Lookup(ctx, e.DB, token); !errors.Is(err, sessionlive.ErrRevoked) {
			t.Fatalf("err = %v, want ErrRevoked", err)
		}
	})
	t.Run("legacy row", func(t *testing.T) {
		token := e.LegacySession(t)
		if _, err := sessionlive.Lookup(ctx, e.DB, token); err != nil {
			t.Fatalf("legacy row rejected: %v", err)
		}
	})
	t.Run("unknown token", func(t *testing.T) {
		if _, err := sessionlive.Lookup(ctx, e.DB, "nope"); !errors.Is(err, sessionlive.ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
	})
	t.Run("mirror expired", func(t *testing.T) {
		_, token := e.LinkedSession(t, time.Hour)
		e.Exec(t, `UPDATE everstack.sessions SET expires_at = now() - interval '1 second' WHERE token = $1`, token)
		if _, err := sessionlive.Lookup(ctx, e.DB, token); !errors.Is(err, sessionlive.ErrExpired) {
			t.Fatalf("err = %v, want ErrExpired", err)
		}
	})
	t.Run("identity unreachable fails closed", func(t *testing.T) {
		_, token := e.LinkedSession(t, time.Hour)
		restore := e.BreakIdentity(t)
		defer restore()
		_, err := sessionlive.Lookup(ctx, e.DB, token)
		if !errors.Is(err, sessionlive.ErrUnavailable) {
			t.Fatalf("err = %v, want ErrUnavailable", err)
		}
	})
	t.Run("half pair is revoked", func(t *testing.T) {
		// sessions_identity_pair does NOT stop this: with one side NULL its
		// second branch evaluates to NULL, and a NULL CHECK passes. A half
		// link must therefore never be read as legacy.
		token := "half_" + uuid.NewString()
		e.Exec(t, `INSERT INTO everstack.sessions (user_id, token, expires_at, identity_provider)
		           VALUES ($1, $2, now() + interval '1 hour', 'better-auth')`, e.UserID, token)
		if _, err := sessionlive.Lookup(ctx, e.DB, token); !errors.Is(err, sessionlive.ErrRevoked) {
			t.Fatalf("err = %v, want ErrRevoked", err)
		}
	})
}

func TestLookup_CEDatabase(t *testing.T) {
	e := sessionlivetest.NewCE(t)
	token := e.LegacySession(t)
	s, err := sessionlive.Lookup(context.Background(), e.DB, token)
	if err != nil || s.UserID != e.UserID.String() {
		t.Fatalf("CE legacy session: got (%+v, %v)", s, err)
	}
}

func TestLookup_InconsistentPlatformFailsClosed(t *testing.T) {
	// identity.session exists but everstack.sessions lacks the link columns:
	// treating rows as legacy here would fail open, so it is an error.
	e := sessionlivetest.NewCE(t)
	token := e.LegacySession(t)
	e.Exec(t, `CREATE SCHEMA identity`)
	e.Exec(t, `CREATE TABLE identity.session (id text PRIMARY KEY, "expiresAt" timestamptz NOT NULL)`)
	if _, err := sessionlive.Lookup(context.Background(), e.DB, token); !errors.Is(err, sessionlive.ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
}
