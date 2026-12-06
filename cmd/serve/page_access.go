package serve

import (
	"net/http"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/lib/access"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/gorilla/mux"
	"github.com/jmoiron/sqlx"
)

// The embedded dashboard checks a page before mounting its contents. Data
// requests still authenticate and check their own operation independently.
func pageAccess(db *sqlx.DB) http.HandlerFunc {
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
		resource := mux.Vars(r)["resource"]
		permission := resource + ".view"
		if !access.Valid(permission) {
			resource, permission = "unclassified", "unclassified"
		}
		if entryaccess.PermitHTTP(w, r, db, "page/"+resource, permission) {
			w.WriteHeader(http.StatusNoContent)
		}
	}
}
