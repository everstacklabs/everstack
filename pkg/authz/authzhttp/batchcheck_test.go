package authzhttp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/pkg/authz"
)

func TestBatchCheck(t *testing.T) {
	store := authz.NewMemStore()
	eng := authz.NewEngine(store, authz.EverstackSchema().WithResourceTypes("dataset"))
	_ = store.Write(authz.ContextWithTenant(context.Background(), "acme"),
		authz.OrgMembership("acme", "alice", authz.RoleOwner),
		authz.OrgMembership("acme", "carol", authz.RoleViewer),
	)
	// tenant func returns "acme" so reads land in the same tenant namespace the
	// tuples were written under; a different tenant would see nothing.
	h := New(eng,
		func(ctx context.Context) string { return ctx.Value("uid").(string) },
		func(context.Context) string { return "acme" },
	)

	body := `{"checks":[
		{"permission":"org:manage_members","object":"organization:acme"},
		{"permission":"org:manage_billing","object":"organization:acme"},
		{"permission":"org:view","object":"organization:acme"}
	]}`

	// Owner: gets manage_members + manage_billing + view.
	req := httptest.NewRequest(http.MethodPost, "/authz/batch-check", strings.NewReader(body))
	req = req.WithContext(context.WithValue(req.Context(), "uid", "alice"))
	rec := httptest.NewRecorder()
	h.BatchCheck(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	var resp batchResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if len(resp.Granted) != 3 {
		t.Fatalf("owner should be granted 3, got %v", resp.Granted)
	}

	// Viewer: only org:view.
	req2 := httptest.NewRequest(http.MethodPost, "/authz/batch-check", strings.NewReader(body))
	req2 = req2.WithContext(context.WithValue(req2.Context(), "uid", "carol"))
	rec2 := httptest.NewRecorder()
	h.BatchCheck(rec2, req2)
	var resp2 batchResponse
	_ = json.Unmarshal(rec2.Body.Bytes(), &resp2)
	if len(resp2.Granted) != 1 || resp2.Granted[0] != "org:view@organization:acme" {
		t.Fatalf("viewer should get only org:view, got %v", resp2.Granted)
	}

	// Unauthenticated -> 401.
	req3 := httptest.NewRequest(http.MethodPost, "/authz/batch-check", strings.NewReader(body))
	req3 = req3.WithContext(context.WithValue(req3.Context(), "uid", ""))
	rec3 := httptest.NewRecorder()
	h.BatchCheck(rec3, req3)
	if rec3.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec3.Code)
	}
}
