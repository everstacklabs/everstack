package serve

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/lib/access"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
)

func serveMyAccess(t *testing.T, ctx context.Context) (int, myAccessResponse, http.Header) {
	t.Helper()
	w := httptest.NewRecorder()
	myAccess()(w, httptest.NewRequest("GET", "/api/access/me", nil).WithContext(ctx))
	var body myAccessResponse
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode: %v", err)
		}
	}
	return w.Code, body, w.Header()
}

func dashboardCtx() context.Context {
	return contextkeys.WithTenantAuthenticated(contextkeys.WithUserID(contextkeys.WithTenantID(context.Background(), "instance"), "user"))
}

func TestMyAccessReturnsTheEnforcedSetOnce(t *testing.T) {
	ctx := entryaccess.WithDecision(dashboardCtx(), entryaccess.Decision{UserID: "user", InstanceID: "instance", Mode: entryaccess.Enforce, Known: true, Allowed: true, Perms: access.Set{"sandboxes.read": {}, "agents.view": {}}})
	code, body, h := serveMyAccess(t, ctx)
	if code != 200 || h.Get("Cache-Control") != "private, no-store" {
		t.Fatalf("status %d headers %v", code, h)
	}
	if !body.Enforced || !reflect.DeepEqual(body.Permissions, []string{"agents.view", "sandboxes.read"}) {
		t.Fatalf("body %+v", body)
	}
}

func TestMyAccessIsNotEnforcedInShadow(t *testing.T) {
	ctx := entryaccess.WithDecision(dashboardCtx(), entryaccess.Decision{UserID: "user", InstanceID: "instance", Mode: entryaccess.Shadow, Known: true, Allowed: true, Perms: access.Set{"agents.view": {}}})
	code, body, _ := serveMyAccess(t, ctx)
	if code != 200 || body.Enforced || len(body.Permissions) != 0 {
		t.Fatalf("status %d body %+v", code, body)
	}
}

func TestMyAccessWithoutDecisionShowsEverything(t *testing.T) {
	code, body, _ := serveMyAccess(t, dashboardCtx())
	if code != 200 || body.Enforced {
		t.Fatalf("status %d body %+v", code, body)
	}
}
