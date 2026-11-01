package v1

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/mcp"
)

func oauthTestServer(t *testing.T) (*Server, sqlmock.Sqlmock) {
	t.Helper()
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	t.Cleanup(func() { _ = rawDB.Close() })
	return &Server{ctx: context.Background(), db: sqlx.NewDb(rawDB, "postgres"), registry: mcp.NewRegistry(nil)}, mock
}

func expectStateLookup(mock sqlmock.Sqlmock, tokenEndpoint string) {
	mock.ExpectQuery(regexp.QuoteMeta(`FROM mcp_oauth_states WHERE state = $1`)).
		WithArgs("st").
		WillReturnRows(sqlmock.NewRows([]string{"server_id", "tenant_id", "code_verifier", "redirect_uri", "token_endpoint", "client_id", "client_secret", "expires_at"}).
			AddRow(int64(7), "tenant-a", "verifier", "https://gw/mcp/oauth/callback", tokenEndpoint, "cid", "", time.Now().Add(time.Hour)))
}

func callback(s *Server, ctx context.Context) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/mcp/oauth/callback?code=c&state=st", nil).WithContext(ctx)
	s.handleOAuthCallback(rec, req)
	return rec
}

// A tenant-chosen token endpoint controls its error body. None of it may reach
// the page rendered on the gateway's origin.
func TestOAuthCallback_TokenEndpointBodyNeverRendered(t *testing.T) {
	const payload = `</script><script>alert(document.cookie)</script>`
	token := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(payload))
	}))
	defer token.Close()

	s, mock := oauthTestServer(t)
	expectStateLookup(mock, token.URL)
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM mcp_oauth_states`)).WillReturnResult(sqlmock.NewResult(0, 1))

	rec := callback(s, context.Background())
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d", rec.Code)
	}
	if body := rec.Body.String(); strings.Contains(body, "alert(") {
		t.Fatalf("token endpoint body reached the page:\n%s", body)
	}
}

func TestWriteOAuthCallbackError_EscapesBothContexts(t *testing.T) {
	rec := httptest.NewRecorder()
	writeOAuthCallbackError(rec, `</script><img src=x onerror=alert(1)>`)
	body := rec.Body.String()
	if strings.Contains(body, "<img") || strings.Contains(body, "</script><") {
		t.Fatalf("message not escaped:\n%s", body)
	}
}

// Another tenant's signed-in browser can't complete a flow, and the code is
// never exchanged.
func TestOAuthCallback_RefusesOtherTenantsSession(t *testing.T) {
	var hits atomic.Int32
	token := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer token.Close()

	s, mock := oauthTestServer(t)
	expectStateLookup(mock, token.URL)

	rec := callback(s, contextkeys.WithTenantID(context.Background(), "tenant-b"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d", rec.Code)
	}
	if hits.Load() != 0 {
		t.Fatalf("code exchanged %d times", hits.Load())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestOAuthTokenWrites_ScopedToTenant(t *testing.T) {
	token := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "a", "refresh_token": "r"})
	}))
	defer token.Close()

	s, mock := oauthTestServer(t)
	expectStateLookup(mock, token.URL)
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM mcp_oauth_states`)).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(regexp.QuoteMeta(`WHERE id = $2 AND tenant_id = $3 AND deleted_at IS NULL`)).
		WithArgs(sqlmock.AnyArg(), int64(7), "tenant-a").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(regexp.QuoteMeta(`FROM mcp_servers WHERE id = $1 AND tenant_id = $2`)).
		WithArgs(int64(7), "tenant-a").
		WillReturnRows(sqlmock.NewRows([]string{"name"}))

	if rec := callback(s, contextkeys.WithTenantID(context.Background(), "tenant-a")); rec.Code != http.StatusOK {
		t.Fatalf("owner's callback status = %d: %s", rec.Code, rec.Body.String())
	}

	mock.ExpectExec(regexp.QuoteMeta(`WHERE id = $2 AND tenant_id = $3 AND deleted_at IS NULL`)).
		WithArgs(sqlmock.AnyArg(), int64(7), "tenant-a").
		WillReturnResult(sqlmock.NewResult(0, 1))
	s.makeTokenUpdateCallback(7, "tenant-a")(&mcp.AuthConfig{AccessToken: "a2"})

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestOAuthInitiate_RefusesNonWebAuthorizationEndpoint(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "oauth-authorization-server") {
			_ = json.NewEncoder(w).Encode(map[string]string{
				"authorization_endpoint": "javascript:alert(1)",
				"token_endpoint":         srv.URL + "/token",
			})
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	s, mock := oauthTestServer(t)
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT url FROM mcp_servers WHERE id = $1 AND tenant_id = $2`)).
		WithArgs(int64(7), "tenant-a").
		WillReturnRows(sqlmock.NewRows([]string{"url"}).AddRow(srv.URL))

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/mcp/oauth/initiate", strings.NewReader(`{"server_id":"7"}`)).
		WithContext(contextkeys.WithTenantID(context.Background(), "tenant-a"))
	s.handleOAuthInitiate(rec, req)

	if rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "javascript:") {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
}

func TestCallbackBaseAllowed(t *testing.T) {
	t.Setenv("EVS_CORS_ALLOWED_ORIGINS", "https://app.example.com")
	req := httptest.NewRequest(http.MethodPost, "https://gw.example.com/mcp/oauth/initiate", nil)

	for _, tc := range []struct {
		base            string
		managed, selfed bool
	}{
		{"https://gw.example.com", true, true},
		{"https://app.example.com", true, true},
		{"https://attacker.example", false, true},
		{"http://localhost:3000", false, true},
		{"javascript:alert(1)", false, false},
		{"https://user@gw.example.com", false, false},
		{"https://gw.example.com?x=1", false, false},
		{"https://gw.example.com#x", false, false},
		{"", false, false},
	} {
		restore := mcp.SetPublicEndpointsForTest(true)
		if got := callbackBaseAllowed(req, tc.base); got != tc.managed {
			t.Errorf("managed %q = %v, want %v", tc.base, got, tc.managed)
		}
		restore()
		restore = mcp.SetPublicEndpointsForTest(false)
		if got := callbackBaseAllowed(req, tc.base); got != tc.selfed {
			t.Errorf("self-hosted %q = %v, want %v", tc.base, got, tc.selfed)
		}
		restore()
	}
}
