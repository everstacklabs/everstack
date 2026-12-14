package providers

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
)

// DecodeEmbedding preserves the actual model and the upstream token count
// across adapters that accept OpenAI's single-input embeddings response.
// Embeddings have no output tokens, so a reported total alone is sufficient.
func DecodeEmbedding(body io.Reader, provider, requested string) (gw.EmbeddingsResponse, error) {
	var wire struct {
		Model string `json:"model"`
		Data  []struct {
			Embedding []float64 `json:"embedding"`
		} `json:"data"`
		Usage struct {
			Prompt  *int             `json:"prompt_tokens"`
			Total   *int             `json:"total_tokens"`
			Details *gw.TokenDetails `json:"prompt_tokens_details"`
		} `json:"usage"`
	}
	if err := json.NewDecoder(body).Decode(&wire); err != nil {
		return gw.EmbeddingsResponse{}, err
	}
	if len(wire.Data) == 0 || len(wire.Data[0].Embedding) == 0 {
		return gw.EmbeddingsResponse{}, fmt.Errorf("%s returned an empty embedding", provider)
	}
	result := gw.EmbeddingsResponse{Embedding: wire.Data[0].Embedding, Model: cmp.Or(strings.TrimSpace(wire.Model), requested)}
	result.Usage = gw.EmbeddingUsage(cmp.Or(wire.Usage.Prompt, wire.Usage.Total))
	if result.Usage != nil {
		result.Usage.PromptDetails = wire.Usage.Details
		if wire.Usage.Total != nil {
			result.Usage.TotalTokens = *wire.Usage.Total
			result.Usage.InvalidTokenCounts = result.Usage.TotalTokens != result.Usage.PromptTokens
		}
	}
	return result, nil
}
