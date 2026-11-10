package otlp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/everstacklabs/everstack/internal/lib/apikey"
	"github.com/everstacklabs/everstack/internal/lib/authratelimit"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
)

type captureConn struct {
	driver.Conn
	batch *captureBatch
}

func (c captureConn) PrepareBatch(context.Context, string, ...driver.PrepareBatchOption) (driver.Batch, error) {
	return c.batch, nil
}

type captureBatch struct {
	driver.Batch
	rows [][]interface{}
}

func (b *captureBatch) Append(v ...interface{}) error { b.rows = append(b.rows, v); return nil }
func (*captureBatch) Send() error                     { return nil }
func (*captureBatch) Abort() error                    { return nil }

type attributedResolver struct{ key string }

func (a attributedResolver) AuthenticateKeyContext(r *http.Request) (context.Context, string, string, bool) {
	return r.Context(), "tenant", a.key, a.key != ""
}
func (a attributedResolver) PresentsCredential(*http.Request) bool { return a.key != "" }
func TestIngestResourceKeyAttribution(t *testing.T) {
	for _, signal := range []struct {
		name, body string
		index      int
	}{
		{"traces", `{"resourceSpans":[{"resource":{"attributes":ATTRS},"scopeSpans":[{"spans":[{"traceId":"11111111111111111111111111111111","spanId":"2222222222222222","name":"test"}]}]}]}`, 8},
		{"logs", `{"resourceLogs":[{"resource":{"attributes":ATTRS},"scopeLogs":[{"logRecords":[{"body":{"stringValue":"hello"}}]}]}]}`, 9},
		{"metrics", `{"resourceMetrics":[{"resource":{"attributes":ATTRS},"scopeMetrics":[{"metrics":[{"name":"test","gauge":{"dataPoints":[{"asInt":"1"}]}}]}]}]}`, 0},
	} {
		for _, tc := range []struct{ name, key, claim string }{{"stamped", "verified", ""}, {"overwritten", "verified", "forged"}, {"removed", "", "forged"}} {
			t.Run(signal.name+"/"+tc.name, func(t *testing.T) {
				batch := &captureBatch{}
				conn := captureConn{batch: batch}
				var handler http.Handler
				switch signal.name {
				case "traces":
					handler = NewTracesHandler(conn)
				case "logs":
					handler = NewLogsHandler(conn)
				default:
					handler = NewMetricsHandler(conn)
				}
				attrs := `[]`
				if tc.claim != "" {
					attrs = `[{"key":"everstack.api_key_id","value":{"stringValue":"` + tc.claim + `"}}]`
				}
				body := strings.ReplaceAll(signal.body, "ATTRS", attrs)
				r := httptest.NewRequest("POST", "/v1/"+signal.name, strings.NewReader(body))
				r.Header.Set("Content-Type", "application/json")
				r = r.WithContext(contextkeys.WithTenantID(contextkeys.WithAPIKeyID(r.Context(), "stale-upstream-id"), "tenant"))
				w := httptest.NewRecorder()
				WithTenantAuth(handler, attributedResolver{tc.key}).ServeHTTP(w, r)
				if w.Code != 200 || len(batch.rows) != 1 {
					t.Fatalf("ingest: %d %s rows=%d", w.Code, w.Body, len(batch.rows))
				}
				resource := batch.rows[0][signal.index].(map[string]string)
				if got := resource["everstack.api_key_id"]; got != tc.key {
					t.Fatalf("attributed to %q, want %q", got, tc.key)
				}
				if tc.key == "" {
					if _, ok := resource["everstack.api_key_id"]; ok {
						t.Fatal("keyless resource retained claim")
					}
				}
			})
		}
	}
}
func TestKeylessOTLPLimitByTenantAndDisable(t *testing.T) {
	for _, disabled := range []bool{false, true} {
		env := "1"
		if disabled {
			env = "0"
		}
		t.Setenv("EVS_OTLP_RATE_LIMIT_RPM", env)
		old := apikey.SetRuntime(apikey.NewRuntime(authratelimit.NewMemoryStore(), nil))
		h := WithTenantAuth(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }), nil)
		for _, tenant := range []string{"one", "one", "two"} {
			r := httptest.NewRequest("POST", "/v1/traces", nil)
			r = r.WithContext(contextkeys.WithTenantID(r.Context(), tenant))
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if tenant == "two" && w.Code != 204 {
				t.Fatal("different tenant shares bucket")
			}
			if tenant == "one" && w.Code == 429 && w.Header().Get("Retry-After") == "" {
				t.Fatal("missing retry")
			}
		}
		// The next call verifies the repeated tenant was actually limited.
		r := httptest.NewRequest("POST", "/v1/traces", nil)
		r = r.WithContext(contextkeys.WithTenantID(r.Context(), "one"))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		want := 429
		if disabled {
			want = 204
		}
		if w.Code != want {
			t.Fatalf("disabled=%v status=%d", disabled, w.Code)
		}
		apikey.SetRuntime(old)
	}
}
