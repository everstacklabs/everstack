package interceptors

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rs/cors"
)

// Hosting bucket uploads send these headers with credentials from the cloud
// console. The production chart sets allowed_headers ["*"]; the preflight
// must name each one back, since browsers ignore "*" with credentials.
func TestCredentialedPreflightAllowsBucketHeaders(t *testing.T) {
	opts := cors.Options{AllowedOrigins: []string{"https://console.example.test"}, AllowedMethods: []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
		AllowedHeaders: []string{"*"}, AllowCredentials: true}
	h := CORSInterceptorOpts(opts, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	r := httptest.NewRequest(http.MethodOptions, "/v1/hosting/projects/p/environments/e/buckets/b/files", nil)
	r.Header.Set("Origin", "https://console.example.test")
	r.Header.Set("Access-Control-Request-Method", "PUT")
	r.Header.Set("Access-Control-Request-Headers", "content-type,idempotency-key,x-bucket-key,x-content-sha256")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	allowed := strings.ToLower(w.Header().Get("Access-Control-Allow-Headers"))
	for _, header := range []string{"idempotency-key", "x-bucket-key", "x-content-sha256"} {
		if !strings.Contains(allowed, header) {
			t.Fatalf("preflight does not allow %s: %q", header, allowed)
		}
	}
	if w.Header().Get("Access-Control-Allow-Credentials") != "true" {
		t.Fatal("credentials not allowed")
	}
}
