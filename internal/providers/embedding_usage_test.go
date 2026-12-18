package providers_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/providers"
	"github.com/everstacklabs/everstack/internal/providers/azure_openai"
	"github.com/everstacklabs/everstack/internal/providers/cohere"
	"github.com/everstacklabs/everstack/internal/providers/deepseek"
	"github.com/everstacklabs/everstack/internal/providers/google"
	"github.com/everstacklabs/everstack/internal/providers/mistral"
	"github.com/everstacklabs/everstack/internal/providers/ollama"
	"github.com/everstacklabs/everstack/internal/providers/openai"
	"github.com/everstacklabs/everstack/internal/providers/openai_compatible"
	"github.com/everstacklabs/everstack/internal/providers/qwen"
	"github.com/stretchr/testify/require"
)

func TestEmbeddingAdapterUsage(t *testing.T) {
	// A character estimate of "hi" would be one token. Use a value it
	// cannot produce and an upstream snapshot different from the alias.
	const wire = `{"model":"snapshot","data":[{"embedding":[1,2]}],"usage":{"prompt_tokens":37,"total_tokens":37}}`
	const cohereWire = `{"embeddings":{"float":[[1,2]]},"meta":{"billed_units":{"input_tokens":37}}}`
	const googleWire = `{"embedding":{"values":[1,2]},"usageMetadata":{"promptTokenCount":37}}`
	const ollamaWire = `{"embedding":[1,2],"model":"snapshot","prompt_eval_count":37}`
	for _, tc := range []struct {
		name, body, model string
		makeProvider      func(string) gw.Provider
	}{
		{"openai", wire, "snapshot", func(url string) gw.Provider { return openai.NewProvider(openai.Config{BaseURL: url, APIKey: "test"}) }},
		{"openai_compatible", wire, "snapshot", func(url string) gw.Provider {
			return openai_compatible.NewProvider(openai_compatible.Config{BaseURL: url, APIKey: "test", ProviderName: "compatible"})
		}},
		{"azure_openai", wire, "snapshot", func(url string) gw.Provider {
			return azure_openai.NewProvider(azure_openai.Config{BaseURL: url, APIKey: "test", APIVersion: "2024-10-21"})
		}},
		{"mistral", wire, "snapshot", func(url string) gw.Provider { return mistral.NewProvider(mistral.Config{BaseURL: url, APIKey: "test"}) }},
		{"qwen", wire, "snapshot", func(url string) gw.Provider { return qwen.NewProvider(qwen.Config{BaseURL: url, APIKey: "test"}) }},
		{"deepseek", wire, "snapshot", func(url string) gw.Provider {
			return deepseek.NewProvider(deepseek.Config{BaseURL: url, APIKey: "test"})
		}},
		{"ollama", ollamaWire, "snapshot", func(url string) gw.Provider { return ollama.NewProvider(ollama.Config{BaseURL: url, APIKey: "test"}) }},
		{"cohere", cohereWire, "alias", func(url string) gw.Provider { return cohere.NewProvider(cohere.Config{BaseURL: url, APIKey: "test"}) }},
		{"google", googleWire, "alias", func(url string) gw.Provider { return google.NewProvider(google.Config{BaseURL: url, APIKey: "test"}) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			p := tc.makeProvider(srv.URL)
			got, err := p.Embed(t.Context(), gw.EmbeddingsRequest{Model: "alias", Input: "hi"})
			require.NoError(t, err)
			require.Equal(t, []float64{1, 2}, got.Embedding)
			require.NotNil(t, got.Usage)
			require.False(t, got.Usage.Estimated)
			require.Equal(t, 37, got.Usage.PromptTokens)
			require.Equal(t, 37, got.Usage.TotalTokens)
			require.Equal(t, tc.model, got.Model)
		})
	}
}

func TestEmbeddingPresenceAndTotals(t *testing.T) {
	for _, tc := range []struct {
		usage              string
		count              int
		estimated, invalid bool
	}{
		{`null`, 10, true, false},
		{`{}`, 10, true, false},
		{`{"prompt_tokens":0}`, 0, false, false},
		{`{"total_tokens":17}`, 17, false, false},
		{`{"prompt_tokens":0,"total_tokens":17}`, 0, false, true},
		{`{"prompt_tokens":-1}`, 0, false, true},
	} {
		resp, err := providers.DecodeEmbedding(strings.NewReader(`{"data":[{"embedding":[1]}],"usage":`+tc.usage+`}`), "test", "requested")
		require.NoError(t, err)
		require.Equal(t, "requested", resp.Model)
		usage := gw.NormalizeEmbeddingUsage(strings.Repeat("a", 40), resp.Usage)
		require.Equal(t, tc.count, usage.PromptTokens)
		require.Equal(t, tc.count, usage.TotalTokens)
		require.Equal(t, tc.estimated, usage.Estimated)
		require.Equal(t, tc.invalid, usage.InvalidTokenCounts)
	}
}
