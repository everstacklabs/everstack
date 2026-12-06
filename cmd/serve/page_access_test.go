package serve

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/lib/access"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/gorilla/mux"
)

func TestPageAccessChecksViewIndependentlyOfRead(t *testing.T) {
	router := mux.NewRouter()
	router.HandleFunc("/api/access/pages/{resource}", pageAccess(nil)).Methods(http.MethodGet)
	ctx := contextkeys.WithTenantAuthenticated(contextkeys.WithUserID(contextkeys.WithTenantID(context.Background(), "instance"), "user"))
	ctx = entryaccess.WithDecision(ctx, entryaccess.Decision{UserID: "user", InstanceID: "instance", Mode: entryaccess.Enforce, Known: true, Allowed: true, Perms: access.Set{"agents.view": {}, "sandboxes.read": {}}})
	for _, tc := range []struct {
		resource string
		code     int
	}{{"agents", 204}, {"sandboxes", 403}, {"unknown", 403}} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", "/api/access/pages/"+tc.resource, nil).WithContext(ctx))
		if w.Code != tc.code || w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("%s: status %d headers %v", tc.resource, w.Code, w.Header())
		}
	}
}
