package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	httpmw "github.com/everstacklabs/everstack/internal/api/http/middleware"
	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	_ "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
)

func TestCLISandboxREST(t *testing.T) {
	const user = "22222222-2222-2222-2222-222222222222"
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
	for _, tc := range []struct {
		name, method, path, instance, role string
		status                             int
	}{
		{"create", "POST", "/v1/sandbox", wiringInstance, "owner", 204},
		{"list with organization token", "GET", "/v1/sandbox/instances", "", "owner", 204},
		{"viewer can list", "GET", "/v1/sandbox/instances", "", "viewer", 204},
		{"viewer cannot create", "POST", "/v1/sandbox", "", "viewer", 403},
		{"other instance", "POST", "/v1/sandbox", "other", "", 401},
		{"invalid token", "POST", "/v1/sandbox", "invalid", "", 401},
		{"wrong method", "PATCH", "/v1/sandbox", "", "", 401},
		{"unrelated route", "POST", "/v1/chat/completions", "", "", 401},
		{"custom egress handler", "GET", "/v1/sandbox/egress/events", "", "", 401},
		{"unknown route", "GET", "/v1/sandbox/unknown", "", "", 401},
		{"method override", "POST", "/v1/sandbox", "", "", 401},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, m := newWiringDB(t)
			tokens, token := wiringCLIToken(t, user)
			if tc.instance != "" {
				var err error
				token, err = tokens.Issue(deviceauth.Identity{UserID: user, OrganizationID: wiringOrg, InstanceID: tc.instance, ClientID: "evs-cli"})
				if err != nil {
					t.Fatal(err)
				}
			}
			if tc.instance == "invalid" {
				token = "bad"
			}
			if tc.role != "" {
				expectCLIMembership(m, user, tc.role)
				expectEntryRole(m, wiringOrg, user, wiringInstance, tc.role)
			}
			next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !contextkeys.IsDashboardUser(r.Context()) || contextkeys.GetTenantID(r.Context()) != wiringInstance || contextkeys.GetUserID(r.Context()) != user {
					t.Fatal("missing verified instance and user")
				}
				w.WriteHeader(204)
			})
			handler := httpmw.NewAPIKeyInterceptor(false).WithAPIKeyValidation(next)
			handler = WithSandboxCLIAuth(handler, tokens, db, db)
			req := httptest.NewRequest(tc.method, tc.path, nil).WithContext(hostScopedCtx())
			req.Header.Set("Authorization", "Bearer "+token)
			if tc.name == "method override" {
				req.Header.Set("X-HTTP-Method-Override", "DELETE")
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("status %d, want %d: %s", rec.Code, tc.status, rec.Body.String())
			}
			if err := m.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
