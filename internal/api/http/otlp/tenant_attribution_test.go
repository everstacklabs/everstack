package otlp

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestIngestOverwritesClientTenantKeys(t *testing.T) {
	for _, signal := range []struct {
		name, body                 string
		resourceIndex, recordIndex int
	}{
		{"logs", `{"resourceLogs":[{"resource":{"attributes":ATTRS},"scopeLogs":[{"logRecords":[{"attributes":ATTRS,"body":{"stringValue":"hello"}}]}]}]}`, 9, 14},
		{"traces", `{"resourceSpans":[{"resource":{"attributes":ATTRS},"scopeSpans":[{"spans":[{"traceId":"11111111111111111111111111111111","spanId":"2222222222222222","name":"test","attributes":ATTRS}]}]}]}`, 8, 11},
	} {
		for _, tc := range []struct{ name, tenantAttrs string }{
			{"missing", ""},
			{"legacy only", `,{"key":"tenant_id","value":{"stringValue":"tenant-b"}}`},
			{"conflicting keys", `,{"key":"tenant.id","value":{"stringValue":"tenant-c"}},{"key":"tenant_id","value":{"stringValue":"tenant-b"}}`},
		} {
			t.Run(signal.name+"/"+tc.name, func(t *testing.T) {
				batch := &captureBatch{}
				conn := captureConn{batch: batch}
				var handler http.Handler
				if signal.name == "logs" {
					handler = NewLogsHandler(conn)
				} else {
					handler = NewTracesHandler(conn)
				}
				attrs := `[{"key":"safe","value":{"stringValue":"kept"}}` + tc.tenantAttrs + `]`
				body := strings.ReplaceAll(signal.body, "ATTRS", attrs)
				r := httptest.NewRequest(http.MethodPost, "/v1/"+signal.name, strings.NewReader(body))
				r.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				WithTenantAuth(handler, attributedResolver{key: "verified"}).ServeHTTP(w, r)
				if w.Code != http.StatusOK || len(batch.rows) != 1 {
					t.Fatalf("ingest: %d %s rows=%d", w.Code, w.Body, len(batch.rows))
				}
				for name, index := range map[string]int{"resource": signal.resourceIndex, "record": signal.recordIndex} {
					stored := batch.rows[0][index].(map[string]string)
					for _, key := range []string{"tenant.id", "tenant_id"} {
						if got := stored[key]; got != "tenant" {
							t.Errorf("%s %s = %q, want authenticated tenant", name, key, got)
						}
					}
					if stored["safe"] != "kept" {
						t.Errorf("%s lost unrelated attributes: %v", name, stored)
					}
				}
			})
		}
	}
}
