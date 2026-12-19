package interceptors

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestConsoleClientPreflight(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		t.Run(map[bool]string{false: "defaults", true: "explicit allowlist"}[explicit], func(t *testing.T) {
			opts := DefaultCORSOptions
			if explicit {
				opts.AllowedHeaders = []string{"Content-Type", "Authorization"}
			}
			before := slices.Clone(opts.AllowedHeaders)
			handler := CORSInterceptorOpts(opts, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("preflight reached model handler") }))
			req := httptest.NewRequest(http.MethodOptions, "/v1/chat/completions", nil)
			req.Header.Set("Origin", "http://localhost:5173")
			req.Header.Set("Access-Control-Request-Method", "POST")
			req.Header.Set("Access-Control-Request-Headers", "authorization,content-type,x-everstack-client,x-everstack-for")
			res := httptest.NewRecorder()
			handler.ServeHTTP(res, req)
			if res.Code != http.StatusNoContent || res.Header().Get("Access-Control-Allow-Origin") != "http://localhost:5173" || !strings.Contains(strings.ToLower(res.Header().Get("Access-Control-Allow-Headers")), "x-everstack-client") {
				t.Fatalf("preflight status=%d headers=%v", res.Code, res.Header())
			}
			if !slices.Equal(before, opts.AllowedHeaders) {
				t.Fatal("mutated configured headers")
			}
		})
	}
}
