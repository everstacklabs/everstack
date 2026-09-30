package tenantstatus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
)

const (
	pausedID = "11111111-2222-3333-4444-555555a1b2c3" // host dev-a1b2c3
	activeID = "11111111-2222-3333-4444-666666d4e5f6" // host prod-d4e5f6
	loadSQL  = `FROM everstack\.tenant_config`
)

func newChecker(t *testing.T) (*Checker, sqlmock.Sqlmock, *time.Time) {
	t.Helper()
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	c := New(sqlx.NewDb(raw, "sqlmock"), 30*time.Second)
	now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	c.SetClock(func() time.Time { return now })
	return c, mock, &now
}

func table(pausedStatus, pausedReason string) *sqlmock.Rows {
	return sqlmock.NewRows([]string{"instance_id", "slug", "org_slug", "status", "paused_reason", "custom_domain", "custom_domain_status"}).
		AddRow(pausedID, "dev", "acme", pausedStatus, pausedReason, "api.acme.com", "active").
		AddRow(activeID, "prod", "acme", "active", "", "", "")
}

func TestActive_OneSnapshotPerTTL(t *testing.T) {
	c, mock, now := newChecker(t)
	ctx := context.Background()
	mock.ExpectQuery(loadSQL).WillReturnRows(table("paused", ReasonOverLimitAuto))
	for i := 0; i < 5; i++ {
		if c.Active(ctx, pausedID) {
			t.Fatal("a paused tenant must not be active")
		}
		if !c.Active(ctx, activeID) || !c.Active(ctx, "org-alias-or-self-hosted") {
			t.Fatal("active and unknown tenants are active")
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err) // one load for all of it
	}
	*now = now.Add(31 * time.Second)
	mock.ExpectQuery(loadSQL).WillReturnRows(table("active", ""))
	if !c.Active(ctx, pausedID) {
		t.Fatal("a resumed tenant must be active after the TTL")
	}
}

func TestReloadErrorKeepsLastKnownState(t *testing.T) {
	c, mock, now := newChecker(t)
	ctx := context.Background()
	mock.ExpectQuery(loadSQL).WillReturnError(errors.New("db down"))
	if !c.Active(ctx, pausedID) {
		t.Fatal("never loaded: fail open")
	}
	*now = now.Add(31 * time.Second)
	mock.ExpectQuery(loadSQL).WillReturnRows(table("paused", ""))
	if c.Active(ctx, pausedID) {
		t.Fatal("loaded paused")
	}
	*now = now.Add(31 * time.Second)
	mock.ExpectQuery(loadSQL).WillReturnError(errors.New("db down"))
	if c.Active(ctx, pausedID) {
		t.Fatal("a reload error must keep the last known state")
	}
}

func TestRefreshAndListPaused(t *testing.T) {
	c, mock, _ := newChecker(t)
	ctx := context.Background()
	mock.ExpectQuery(loadSQL).WillReturnRows(table("paused", ""))
	ids, err := c.ListPaused(ctx)
	if err != nil || len(ids) != 1 || ids[0] != pausedID {
		t.Fatalf("ids=%v err=%v", ids, err)
	}
	// Refresh reloads even inside the TTL.
	mock.ExpectQuery(loadSQL).WillReturnRows(table("active", ""))
	if err := c.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if ids, _ := c.ListPaused(ctx); len(ids) != 0 {
		t.Fatalf("after refresh nothing is paused: %v", ids)
	}
}

func TestNilCheckerIsAlwaysActive(t *testing.T) {
	var c *Checker
	if !c.Active(context.Background(), "x") {
		t.Fatal("nil checker must report active")
	}
	h := HostGuard(nil, "", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/models", nil))
	if rec.Code != 204 {
		t.Fatalf("nil guard must pass through, got %d", rec.Code)
	}
}

func serve(h http.Handler, method, path, host string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, nil)
	req.Host = host
	h.ServeHTTP(rec, req)
	return rec
}

func TestHostGuard(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })

	t.Run("user stop gets 503", func(t *testing.T) {
		c, mock, _ := newChecker(t)
		mock.ExpectQuery(loadSQL).WillReturnRows(table("paused", ""))
		rec := serve(HostGuard(c, "", ok), http.MethodGet, "/v1/models", "dev-a1b2c3.eu.everstack.ai")
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("X-EVS-Instance-Paused") != "stopped" {
			t.Fatalf("code=%d", rec.Code)
		}
	})

	t.Run("random hosts cost no queries and no memory", func(t *testing.T) {
		c, mock, _ := newChecker(t)
		mock.ExpectQuery(loadSQL).WillReturnRows(table("paused", ""))
		h := HostGuard(c, "", ok)
		for i := 0; i < 1000; i++ {
			if rec := serve(h, http.MethodGet, "/v1/models", fmt.Sprintf("x%d-abcdef.eu.everstack.ai", i)); rec.Code != 200 {
				t.Fatalf("non-tenant host must pass, got %d", rec.Code)
			}
		}
		if rec := serve(h, http.MethodGet, "/__ready", "dev-a1b2c3.eu.everstack.ai"); rec.Code != 200 {
			t.Fatal("probe paths must pass")
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err) // exactly one load
		}
		if n := len(c.snap.Load().byLabel); n != 2 {
			t.Fatalf("snapshot holds only tenant rows, got %d labels", n)
		}
	})

	t.Run("a resume is honoured within seconds, not a TTL", func(t *testing.T) {
		c, mock, now := newChecker(t)
		mock.ExpectQuery(loadSQL).WillReturnRows(table("paused", ReasonOverLimitAuto))
		h := HostGuard(c, "", ok)
		if rec := serve(h, http.MethodGet, "/v1/models", "dev-a1b2c3.x"); rec.Code != http.StatusForbidden {
			t.Fatalf("paused: %d", rec.Code)
		}
		// Resumed in the controlplane; 6s later, well inside the 30s TTL.
		*now = now.Add(6 * time.Second)
		mock.ExpectQuery(loadSQL).WillReturnRows(table("active", ""))
		if rec := serve(h, http.MethodGet, "/v1/models", "dev-a1b2c3.x"); rec.Code != http.StatusOK {
			t.Fatalf("resumed instance still refused: %d", rec.Code)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("last use is recorded only for accepted API requests", func(t *testing.T) {
		c, mock, _ := newChecker(t)
		mock.ExpectQuery(loadSQL).WillReturnRows(table("active", ""))
		deny := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) })
		serve(HostGuard(c, "", deny), http.MethodGet, "/v1/models", "dev-a1b2c3.x")
		serve(HostGuard(c, "", ok), http.MethodGet, "/assets/app.js", "dev-a1b2c3.x")
		c.touchMu.Lock()
		n := len(c.touched)
		c.touchMu.Unlock()
		if n != 0 {
			t.Fatal("an unauthenticated or static request must not record use")
		}
		done := make(chan struct{})
		mock.ExpectExec(`UPDATE everstack\.managed_instances SET last_used_at`).
			WithArgs(sqlmock.AnyArg(), pausedID).WillReturnResult(sqlmock.NewResult(0, 1))
		serve(HostGuard(c, "", ok), http.MethodGet, "/v1/models", "dev-a1b2c3.x")
		go func() {
			for mock.ExpectationsWereMet() != nil {
				time.Sleep(5 * time.Millisecond)
			}
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("an accepted API request must record use")
		}
	})
}
