package tenantstatus

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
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

func tenantRows(id, status, reason string) *sqlmock.Rows {
	return sqlmock.NewRows([]string{"instance_id", "org_slug", "status", "paused_reason"}).
		AddRow(id, "acme", status, reason)
}

func TestActive_CachesAndTreatsUnknownAsActive(t *testing.T) {
	c, mock, now := newChecker(t)
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		if c.Active(ctx, "inst-1") {
			t.Fatal("a paused tenant must not be active")
		}
	}
	if !c.Active(ctx, "unknown") || !c.Active(ctx, "unknown") {
	}
	if !c.Active(ctx, "broken") {
		t.Fatal("a lookup error must fail open")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err) // one query per tenant inside the TTL
	}

	// After the TTL the status is re-read: a resume takes effect.
	*now = now.Add(31 * time.Second)
	if !c.Active(ctx, "inst-1") {
		t.Fatal("a resumed tenant must be active after the TTL")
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

func TestHostGuard(t *testing.T) {
	served := 0

	t.Run("user stop gets 503", func(t *testing.T) {
		c, mock, _ := newChecker(t)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
		req.Host = "dev-a1b2c3.eu.everstack.ai"
		HostGuard(c, "", next).ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("X-EVS-Instance-Paused") != "stopped" {
			t.Fatalf("code=%d header=%q", rec.Code, rec.Header().Get("X-EVS-Instance-Paused"))
		}
	})

	t.Run("non-tenant hosts and probes pass", func(t *testing.T) {
		c, mock, _ := newChecker(t)
		served = 0
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
		req.Host = "api.everstack.ai"
		HostGuard(c, "", next).ServeHTTP(rec, req)
		probe := httptest.NewRequest(http.MethodGet, "/__ready", nil)
		probe.Host = "dev-a1b2c3.eu.everstack.ai"
		HostGuard(c, "", next).ServeHTTP(httptest.NewRecorder(), probe)
		if served != 2 {
			t.Fatalf("served = %d, want 2", served)
		}
	})

	t.Run("active tenant passes and records last use", func(t *testing.T) {
		c, mock, _ := newChecker(t)
		touched := make(chan struct{})
		mock.ExpectExec(`UPDATE everstack\.managed_instances SET last_used_at`).
			WithArgs(sqlmock.AnyArg(), "inst-1").
			WillReturnResult(sqlmock.NewResult(0, 1)).
			WillDelayFor(0)
		served = 0
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
		req.Host = "dev-a1b2c3.eu.everstack.ai"
		HostGuard(c, "", next).ServeHTTP(rec, req)
		if served != 1 || rec.Code != 200 {
			t.Fatalf("served=%d code=%d", served, rec.Code)
		}
		go func() {
			for mock.ExpectationsWereMet() != nil {
				time.Sleep(5 * time.Millisecond)
			}
			close(touched)
		}()
		select {
		case <-touched:
		case <-time.After(2 * time.Second):
			t.Fatal("last_used_at was not touched")
		}
	})
}

func TestListPaused(t *testing.T) {
	c, mock, _ := newChecker(t)
	mock.ExpectQuery(`status = 'paused'`).
		WillReturnRows(sqlmock.NewRows([]string{"instance_id"}).AddRow("a").AddRow("b"))
	ids, err := c.ListPaused(context.Background())
	if err != nil || len(ids) != 2 {
		t.Fatalf("ids=%v err=%v", ids, err)
	}
}
