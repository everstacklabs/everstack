package serve

import (
	"net/http"
	"net/http/httptest"
	"testing"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/jmoiron/sqlx"
)

// TestCookieSessionAuth_NilDBSkipsEnrichment verifies the middleware is
// safe to install before the DB pool is opened — request goes through
// without any context mutation.
func TestCookieSessionAuth_NilDBSkipsEnrichment(t *testing.T) {
	mw := cookieSessionAuthMiddleware(func() *sqlx.DB { return nil })
	called := false
	h := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		if uid := contextkeys.CloudUserIDFromContext(r.Context()); uid != "" {
			t.Errorf("expected no user_id with nil DB, got %q", uid)
		}
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(&http.Cookie{Name: "es_tenant_session", Value: "tok"})
	h.ServeHTTP(httptest.NewRecorder(), req)
	if !called {
		t.Fatal("downstream handler should still be invoked")
	}
}

// TestCookieSessionAuth_NoCookieIsNoOp confirms the no-cookie path is a
// fast no-op that skips DB lookup. We ensure this by passing a DB
// closure that panics — if the middleware tries to read it, the test
// fails.
func TestCookieSessionAuth_NoCookieIsNoOp(t *testing.T) {
	mw := cookieSessionAuthMiddleware(func() *sqlx.DB {
		t.Fatal("middleware reached DB closure despite no cookie")
		return nil
	})
	h := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest("GET", "/", nil)
	h.ServeHTTP(httptest.NewRecorder(), req)
}

// TestCookieSessionAuth_AlreadySetIsNoOp confirms we don't overwrite an
// upstream cloud_user_id assignment.
func TestCookieSessionAuth_AlreadySetIsNoOp(t *testing.T) {
	mw := cookieSessionAuthMiddleware(func() *sqlx.DB {
		t.Fatal("middleware reached DB closure despite cloud_user_id already set")
		return nil
	})
	h := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if uid := contextkeys.CloudUserIDFromContext(r.Context()); uid != "preset-uid" {
			t.Errorf("expected preserved uid, got %q", uid)
		}
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest("GET", "/", nil)
	req = req.WithContext(contextkeys.WithCloudUserID(req.Context(), "preset-uid"))
	req.AddCookie(&http.Cookie{Name: "es_tenant_session", Value: "tok"})
	// Provide an actual sqlx.DB pointer so dbFn() != nil; we expect the
	// middleware to NOT call into it because cloud_user_id is preset.
	// Wait — the closure above panics on entry. So if dbFn is called at
	// all, the test fails — exactly what we want for this branch.
	h.ServeHTTP(httptest.NewRecorder(), req)
}

func TestReadSessionToken_ChecksAllAliases(t *testing.T) {
	for _, name := range cookieSessionCookieAliases {
		req := httptest.NewRequest("GET", "/", nil)
		req.AddCookie(&http.Cookie{Name: name, Value: "tok-" + name})
		got := readSessionToken(req)
		if got != "tok-"+name {
			t.Fatalf("alias %s: got %q want %q", name, got, "tok-"+name)
		}
	}
}
