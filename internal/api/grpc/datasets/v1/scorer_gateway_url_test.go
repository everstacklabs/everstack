package v1

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/everstacklabs/everstack/internal/api/internalauth"
)

func TestScorerGeneratorUsesTenantGateway(t *testing.T) {
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("x-tenant-id") != "tenant" || !internalauth.IsInternalRequest(r) {
			t.Error("generation request lacked tenant or worker identity")
		}
		io.WriteString(w, `{"choices":[{"message":{"content":[{"text":"hello"},{"text":" there"}]}}]}`)
	}))
	defer gateway.Close()
	t.Setenv("EVS_EVAL_RUNNER_GATEWAY_URL", gateway.URL)
	t.Setenv("EVS_EVAL_RUNNER_API_KEY", "")
	t.Setenv("MF_EVAL_RUNNER_API_KEY", "")
	got, err := generateChatCompletionContent(context.Background(), "tenant", map[string]any{"model": "test", "stream": false})
	if err != nil || got != "hello there" {
		t.Fatalf("generation = %q, %v", got, err)
	}
}
