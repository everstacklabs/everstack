package otlp

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/retention"
)

func TestZeroRetentionBlocksIngestBeforeDatabase(t *testing.T) {
	ctx := retention.WithPolicy(t.Context(), true)
	w := httptest.NewRecorder()
	NewTracesHandler(nil).ServeHTTP(w, httptest.NewRequest("POST", "/api/public/otel/v1/traces", strings.NewReader("private-canary")).WithContext(ctx))
	if w.Code != 403 || strings.Contains(w.Body.String(), "private-canary") {
		t.Fatalf("code=%d body=%s", w.Code, w.Body.String())
	}
}
