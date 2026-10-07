package authratelimit

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
)

func testLimiter(store Store) *Limiter {
	return NewLimiter(LimiterConfig{
		Store: store,
		PerIP: Rule{Limit: 3, Window: time.Minute},
		PerAccount: map[string]Rule{
			"Login": {Limit: 2, Window: 5 * time.Minute},
		},
		Procedure: func(name string) bool { return name == "Login" || name == "VerifyMagicLink" },
	})
}

func TestLimiterWrapSetsRetryAfterOnHTTPRoutes(t *testing.T) {
	limiter := testLimiter(NewMemoryStore())
	served := 0
	handler := limiter.Wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		served++
	}))

	var rec *httptest.ResponseRecorder
	for range 4 {
		req := httptest.NewRequest(http.MethodPost, "/auth/login", nil)
		req.RemoteAddr = "198.51.100.10:1234"
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
	}

	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d; want 429", rec.Code)
	}
	retryAfter, err := strconv.Atoi(rec.Header().Get("Retry-After"))
	if err != nil || retryAfter < 1 || retryAfter > 60 {
		t.Fatalf("Retry-After = %q; want whole seconds within the window", rec.Header().Get("Retry-After"))
	}
	if served != 3 {
		t.Fatalf("served = %d; want 3", served)
	}
}

func TestLimiterWrapReturns503WhenTheRequiredStoreIsDown(t *testing.T) {
	limiter := testLimiter(NewFallbackStore(&failingStore{}, NewMemoryStore(), true))
	handler := limiter.Wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("a request must not pass when the limiter cannot count it")
	}))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/auth/login", nil))

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d; want 503", rec.Code)
	}
}

type emailRequest struct{ email string }

func (r *emailRequest) GetEmail() string { return r.email }

type unaryCall struct {
	procedure string
	peer      string
	email     string
}

func callUnary(t *testing.T, limiter *Limiter, call unaryCall) error {
	t.Helper()
	return limiter.checkProcedure(
		context.Background(),
		call.procedure,
		"",
		call.peer,
		&emailRequest{email: call.email},
	)
}

func TestInterceptorReturnsResourceExhaustedWithRetryAfter(t *testing.T) {
	limiter := testLimiter(NewMemoryStore())

	var err error
	for i := range 4 {
		err = callUnary(t, limiter, unaryCall{
			procedure: "/everstack.auth.v1.AuthService/VerifyMagicLink",
			peer:      "198.51.100.10:1234",
		})
		if i < 3 && err != nil {
			t.Fatalf("call %d: %v", i+1, err)
		}
	}

	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeResourceExhausted {
		t.Fatalf("err = %v; want ResourceExhausted so Connect clients see a rate limit, not an outage", err)
	}
	if convErr != nil || retryAfter < 1 || retryAfter > 60 {
		t.Fatalf("Retry-After meta = %q; want whole seconds", connectErr.Meta().Get("Retry-After"))
	}
}

func TestInterceptorLimitsOneAccountAcrossManyAddresses(t *testing.T) {
	limiter := testLimiter(NewMemoryStore())
	login := func(peer, email string) error {
		return callUnary(t, limiter, unaryCall{
			procedure: "/everstack.auth.v1.AuthService/Login",
			peer:      peer,
			email:     email,
		})
	}

	if err := login("198.51.100.1:1", "Victim@Example.com"); err != nil {
		t.Fatal(err)
	}
	if err := login("198.51.100.2:1", " victim@example.com "); err != nil {
		t.Fatal(err)
	}
	err := login("198.51.100.3:1", "VICTIM@example.com")
	if connect.CodeOf(err) != connect.CodeResourceExhausted {
		t.Fatalf("third address for one account = %v; want the per-account limit to apply", err)
	}
	if err := login("198.51.100.3:1", "someone@example.com"); err != nil {
		t.Fatalf("another account from the same address = %v; want its own budget", err)
	}
}

func TestInterceptorKeysAccountsOnAHash(t *testing.T) {
	var keys []string
	memory := NewMemoryStore()
	limiter := testLimiter(recordingStore{record: &keys, next: memory})

	_ = callUnary(t, limiter, unaryCall{
		procedure: "/everstack.auth.v1.AuthService/Login",
		peer:      "198.51.100.1:1",
		email:     "person@example.com",
	})

	for _, key := range keys {
		if strings.Contains(key, "person") || strings.Contains(key, "example.com") {
			t.Fatalf("key %q holds the plaintext email", key)
		}
	}
	if len(keys) != 2 {
		t.Fatalf("keys = %v; want one per-IP and one per-account charge", keys)
	}
}

func TestInterceptorIgnoresProceduresItDoesNotGuard(t *testing.T) {
	limiter := testLimiter(NewFallbackStore(&failingStore{}, NewMemoryStore(), true))

	err := callUnary(t, limiter, unaryCall{
		procedure: "/everstack.auth.v1.AuthService/GetSession",
		peer:      "198.51.100.1:1",
	})

	if err != nil {
		t.Fatalf("GetSession = %v; hot read paths must not depend on the limiter", err)
	}
}

func TestInterceptorReturnsUnavailableWhenTheRequiredStoreIsDown(t *testing.T) {
	limiter := testLimiter(NewFallbackStore(&failingStore{}, NewMemoryStore(), true))

	err := callUnary(t, limiter, unaryCall{
		procedure: "/everstack.auth.v1.AuthService/Login",
		peer:      "198.51.100.1:1",
		email:     "person@example.com",
	})

	if connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("err = %v; want Unavailable", err)
	}
}

type recordingStore struct {
	record *[]string
	next   Store
}

func (r recordingStore) Consume(ctx context.Context, key string, rule Rule) (Decision, error) {
	*r.record = append(*r.record, key)
	return r.next.Consume(ctx, key, rule)
}
