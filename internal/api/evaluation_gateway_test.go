package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/api/internalauth"
)

func TestEvaluationGatewayResponseFormat(t *testing.T) {
	for _, worker := range []bool{false, true} {
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"test","messages":[{"role":"user","content":"hello"}],"stream":false}`))
		req.Header.Set("Content-Type", "application/json")
		if worker {
			internalauth.SetHeader(req.Header)
		}
		seen := &gatewaySeen{}
		w := httptest.NewRecorder()
		withV1OpenAICompat(withOpenAICompatTransform(stubGateway(seen))).ServeHTTP(w, req)
		if !seen.called || seen.apiKey != "" || seen.authorization != "" {
			t.Fatal("request did not retain its original credential type")
		}
		if !worker {
			if w.Body.String() != protoChatFrames {
				t.Fatal("changed native gateway response")
			}
			continue
		}
		var body struct {
			Choices []struct{ Message struct{ Content string } }
		}
		if json.Unmarshal(w.Body.Bytes(), &body) != nil || len(body.Choices) != 1 || body.Choices[0].Message.Content != "hello" {
			t.Errorf("expected one normalized completion, got %s", w.Body.String())
		}
	}
}
