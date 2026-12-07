package otlp

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/onboarding/onboardingtest"
)

func TestOnboardingTracesOnly(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		marked     bool
	}{
		{"traces", `{"resourceSpans":[{"scopeSpans":[{"spans":[{"traceId":"11111111111111111111111111111111","spanId":"2222222222222222","name":"first"}]}]}]}`, true},
		{"traces", `{}`, false},
		{"logs", `{"resourceLogs":[{"scopeLogs":[{"logRecords":[{"body":{"stringValue":"hello"}}]}]}]}`, false},
	} {
		t.Run(tc.name+tc.body, func(t *testing.T) {
			recorder := onboardingtest.Install(t)
			conn := captureConn{batch: &captureBatch{}}
			var handler http.Handler = NewTracesHandler(conn)
			if tc.name == "logs" {
				handler = NewLogsHandler(conn)
			}
			req := httptest.NewRequest("POST", "/v1/"+tc.name, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			WithTenantAuth(handler, attributedResolver{key: "key"}).ServeHTTP(w, req)
			if w.Code != http.StatusOK {
				t.Fatalf("ingest: %d %s", w.Code, w.Body)
			}
			if tc.marked {
				recorder.Want(t, "tenant", "t1")
				repeat := httptest.NewRequest("POST", "/v1/traces", strings.NewReader(tc.body))
				repeat.Header.Set("Content-Type", "application/json")
				WithTenantAuth(handler, attributedResolver{key: "key"}).ServeHTTP(httptest.NewRecorder(), repeat)
			}
			recorder.None(t)
		})
	}
}
