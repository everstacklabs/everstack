package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/everstacklabs/everstack/internal/retention"
)

func TestAnonymousHostingCannotBypassInstanceRetention(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		called := false
		h := NewAPIKeyInterceptor(false).WithAPIKeyValidation(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			called = true
			w.WriteHeader(204)
		}))
		r := httptest.NewRequest("POST", "/v1/publish", nil).WithContext(retention.WithPolicy(t.Context(), enabled))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if called == enabled || (w.Code == 204) == enabled {
			t.Fatalf("enabled=%v called=%v code=%d", enabled, called, w.Code)
		}
	}
}
