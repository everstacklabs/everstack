package interceptors

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEvaluationReviewTrailersVisibleToConsoleOnly(t *testing.T) {
	h := CORSInterceptor(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/grpc-web+proto")
		w.Header().Set("Grpc-Status", "5")
		w.Header().Set("Grpc-Message", "no pending items")
		w.WriteHeader(http.StatusOK)
	}))
	for _, origin := range []string{"http://localhost:5173", "https://other.invalid"} {
		req := httptest.NewRequest(http.MethodPost, "/everstack.annotations.v1.AnnotationService/GetNextItem", nil)
		req.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		allowed := w.Header().Get("Access-Control-Allow-Origin")
		exposed := strings.ToLower(w.Header().Get("Access-Control-Expose-Headers"))
		if origin == "https://other.invalid" {
			if allowed != "" {
				t.Fatal("unlisted origin allowed")
			}
			continue
		}
		if allowed != origin {
			t.Fatal("console origin not allowed")
		}
		for _, name := range []string{"grpc-status", "grpc-message", "grpc-status-details-bin", "x-correlation-id"} {
			if !strings.Contains(", "+exposed+",", ", "+name+",") {
				t.Errorf("missing %s from %q", name, exposed)
			}
		}
	}
}
