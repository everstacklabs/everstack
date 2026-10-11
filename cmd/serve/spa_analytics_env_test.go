package serve

import (
	"database/sql"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/auth/sessionlive/sessionlivetest"
	"github.com/everstacklabs/everstack/ui"
	"github.com/jmoiron/sqlx"
)

// The instance console's analytics key reaches the SPA through the runtime
// env the gateway injects into index.html. This drives the production chain
// (session middleware, then the SPA handler) for the cookie a managed
// instance actually receives. It previously checked for `es_tenant_session`,
// a cookie instance auth stopped setting in May 2026, so no real user ever
// received the key and instances recorded no analytics.
func TestSPAShell_AnalyticsEnvFollowsVerifiedSession(t *testing.T) {
	dist := t.TempDir()
	if err := os.WriteFile(filepath.Join(dist, "index.html"), []byte("<html><head></head><body></body></html>"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EVS_UI_DIST", dist)
	t.Setenv("EVS_UI_PROXY_URL", "")
	t.Setenv("EVS_POSTHOG_KEY", "phc_cloud_project")
	t.Setenv("EVS_POSTHOG_HOST", "https://ph.everstack.ai")

	const userID = "00000000-0000-0000-0000-000000000009"

	serve := func(t *testing.T, cookie *http.Cookie, expect func(sqlmock.Sqlmock)) string {
		t.Helper()
		db, mock, err := sqlmock.New()
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		expect(mock)
		h := cookieSessionAuthMiddleware(func() *sqlx.DB { return sqlx.NewDb(db, "sqlmock") })(ui.NewSPAHandler())
		req := httptest.NewRequest(http.MethodGet, "https://"+host+"/observability/traces", nil)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d", rec.Code)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(rec.Body)
		return string(body)
	}
	hostRow := func(mock sqlmock.Sqlmock) {
		mock.ExpectQuery(`FROM everstack\.tenant_config AS tc`).
			WithArgs("prod-3fa6c9").
			WillReturnRows(sqlmock.NewRows([]string{"instance_id", "organization_id", "organization_slug"}).
				AddRow("instance-1", "org-1", "everstack"))
	}

	t.Run("member with the cloud session cookie", func(t *testing.T) {
		got := serve(t, &http.Cookie{Name: "es_everstack_session", Value: "cookie-token"}, func(mock sqlmock.Sqlmock) {
			mock.ExpectQuery(sessionlivetest.QueryPattern).
				WithArgs("cookie-token").
				WillReturnRows(sessionlivetest.LegacyRows(userID, time.Now().Add(time.Hour)))
			hostRow(mock)
			mock.ExpectQuery(`SELECT COALESCE\(role, ''\) FROM everstack\.organization_members`).
				WithArgs(userID, "org-1").
				WillReturnRows(sqlmock.NewRows([]string{"role"}).AddRow("member"))
		})
		for _, want := range []string{`"POSTHOG_KEY":"phc_cloud_project"`, `"ORGANIZATION_ID":"org-1"`, `"INSTANCE_ID":"instance-1"`} {
			if !strings.Contains(got, want) {
				t.Errorf("shell missing %s: %s", want, got)
			}
		}
	})

	t.Run("anonymous visitor", func(t *testing.T) {
		got := serve(t, nil, hostRow)
		for _, leaked := range []string{"POSTHOG_KEY", "ORGANIZATION_ID", "INSTANCE_ID", "org-1"} {
			if strings.Contains(got, leaked) {
				t.Errorf("anonymous shell leaked %s: %s", leaked, got)
			}
		}
	})

	t.Run("spoofed legacy cookie", func(t *testing.T) {
		// The gateway still reads the legacy name as a session alias, so an
		// unverifiable value is looked up, rejected, and earns nothing.
		got := serve(t, &http.Cookie{Name: "es_tenant_session", Value: "x"}, func(mock sqlmock.Sqlmock) {
			mock.ExpectQuery(sessionlivetest.QueryPattern).WithArgs("x").WillReturnError(sql.ErrNoRows)
		})
		if strings.Contains(got, "POSTHOG_KEY") {
			t.Errorf("legacy cookie must not unlock the key: %s", got)
		}
	})
}
