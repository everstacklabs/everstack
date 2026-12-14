package otlp

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/stretchr/testify/require"
)

type meterHandler interface {
	http.Handler
	SetByteRecorder(func(string, int))
}

type failedIngest struct{ driver.Conn }

func (failedIngest) PrepareBatch(context.Context, string, ...driver.PrepareBatchOption) (driver.Batch, error) {
	return nil, errors.New("storage unavailable")
}

func TestOTLPProcessedBytesFollowSuccessfulIngestion(t *testing.T) {
	for _, signal := range []struct {
		name, body string
		newHandler func(driver.Conn) meterHandler
	}{
		{"traces", `{"resourceSpans":[{"scopeSpans":[{"spans":[{"traceId":"11111111111111111111111111111111","spanId":"2222222222222222","name":"test"}]}]}]}`, func(c driver.Conn) meterHandler { return NewTracesHandler(c) }},
		{"metrics", `{"resourceMetrics":[{"scopeMetrics":[{"metrics":[{"name":"test","gauge":{"dataPoints":[{"asInt":"1"}]}}]}]}]}`, func(c driver.Conn) meterHandler { return NewMetricsHandler(c) }},
		{"logs", `{"resourceLogs":[{"scopeLogs":[{"logRecords":[{"body":{"stringValue":"hello"}}]}]}]}`, func(c driver.Conn) meterHandler { return NewLogsHandler(c) }},
	} {
		for _, request := range []struct {
			name, body, contentType string
			status, wantBytes       int
		}{
			{"invalid", "{", "application/json", 400, 0},
			{"unsupported", signal.body, "text/html", 415, 0},
			{"empty", "{}", "application/json", 200, 0},
			{"storage error", signal.body, "application/json", 500, 0},
			{"accepted gzip", signal.body, "application/json", 200, len(signal.body)},
		} {
			t.Run(signal.name+"/"+request.name, func(t *testing.T) {
				var conn driver.Conn = captureConn{batch: &captureBatch{}}
				if request.status == 500 {
					conn = failedIngest{}
				}
				var compressed bytes.Buffer
				gz := gzip.NewWriter(&compressed)
				_, err := gz.Write([]byte(request.body))
				require.NoError(t, err)
				require.NoError(t, gz.Close())
				h := signal.newHandler(conn)
				var n int
				h.SetByteRecorder(func(tenant string, size int) { require.Equal(t, "tenant", tenant); n += size })
				r := httptest.NewRequest(http.MethodPost, "/v1/"+signal.name, &compressed)
				r.Header.Set("Content-Type", request.contentType)
				r.Header.Set("Content-Encoding", "gzip")
				w := httptest.NewRecorder()
				WithTenantAuth(h, attributedResolver{key: "verified"}).ServeHTTP(w, r)
				require.Equal(t, request.status, w.Code, w.Body.String())
				require.Equal(t, request.wantBytes, n)
			})
		}
	}
}

func TestOTLPPartialSuccessDoesNotChargeRejectedSpans(t *testing.T) {
	batch := &captureBatch{}
	h := NewTracesHandler(captureConn{batch: batch})
	var measured int
	h.SetByteRecorder(func(_ string, n int) { measured += n })
	body := `{"resourceSpans":[{"scopeSpans":[{"spans":[{"traceId":"11111111111111111111111111111111","spanId":"2222222222222222","name":"valid"},{"name":"missing ids"}]}]}]}`
	r := httptest.NewRequest(http.MethodPost, "/v1/traces", bytes.NewBufferString(body))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	WithTenantAuth(h, attributedResolver{key: "verified"}).ServeHTTP(w, r)
	require.Equal(t, 200, w.Code)
	require.Len(t, batch.rows, 1)
	require.Contains(t, w.Body.String(), "rejectedSpans")
	require.Zero(t, measured)
}
