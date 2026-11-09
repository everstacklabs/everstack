package interop_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	httpmw "github.com/everstacklabs/everstack/internal/api/http/middleware"
	"github.com/everstacklabs/everstack/internal/interop"
	"github.com/gorilla/mux"
)

type auditRouter struct{ r *mux.Router }

func (a auditRouter) HandleFunc(path string, f http.HandlerFunc) { a.r.HandleFunc(path, f) }

// Document the existing interop contract without changing it. Its guard checks
// tenant scope, not session evidence, including standalone local scope.
func TestInteropAdminOrdinaryKeyWithLocalTenantIsNotSessionGated(t *testing.T) {
	r := mux.NewRouter()
	interop.NewHandlers(interop.NewStore(nil), false, true).Mount(auditRouter{r})
	handler := httpmw.NewLocalTenantMiddleware(nil, false).Wrap(r)
	request := httptest.NewRequest("GET", "/api/interop/adk/status", nil)
	request.Header.Set("x-evs-api-key", "ordinary-key-bearing-request")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, request)
	if w.Code != 200 {
		t.Fatalf("existing tenant-only behavior changed: %d %s", w.Code, w.Body.String())
	}
}
