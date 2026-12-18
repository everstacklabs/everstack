package serve

import (
	"encoding/json"
	"net/http"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
)

// myAccessResponse is what the embedded dashboard loads once per session to
// decide which navigation to show. It is a display hint only: every data
// request still authenticates and checks its own operation on the server.
type myAccessResponse struct {
	// Enforced is true only when this instance applies role permissions to
	// the caller. When false the dashboard shows everything.
	Enforced    bool     `json:"enforced"`
	Permissions []string `json:"permissions"`
}

// myAccess returns the caller's permissions on this instance in one call,
// so the dashboard never checks access page by page.
func myAccess() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		ctx := r.Context()
		if contextkeys.IsSessionUnavailable(ctx) {
			http.Error(w, "Session verification unavailable", http.StatusServiceUnavailable)
			return
		}
		if (entryaccess.Managed(ctx) || entryaccess.FromContext(ctx).InstanceID != "") && !contextkeys.IsDashboardUser(ctx) {
			http.Error(w, "Sign in to view this page", http.StatusUnauthorized)
			return
		}
		out := myAccessResponse{Permissions: []string{}}
		if d, ok := entryaccess.RequestDecision(ctx); ok && d.Enforcing() && d.Known && !d.Unavailable {
			out.Enforced = true
			out.Permissions = d.Perms.Sorted()
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	}
}
