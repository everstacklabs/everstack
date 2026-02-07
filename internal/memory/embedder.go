package memory

import (
	"context"
	"fmt"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// Embedder generates embeddings using gateway providers.
type Embedder struct {
	registry *gw.Registry
	router   *gw.Router
}

// NewEmbedder creates a new Embedder.
func NewEmbedder(registry *gw.Registry, router *gw.Router) *Embedder {
	return &Embedder{
		registry: registry,
		router:   router,
	}
}

// Embed generates an embedding vector for the given text.
func (e *Embedder) Embed(ctx context.Context, model, text string) ([]float32, error) {
	texts, err := e.EmbedBatch(ctx, model, []string{text})
	if err != nil {
		return nil, err
	}
	if len(texts) == 0 {
		return nil, fmt.Errorf("no embedding returned")
	}
	return texts[0], nil
}

// EmbedBatch generates embeddings for multiple texts.
func (e *Embedder) EmbedBatch(ctx context.Context, model string, texts []string) ([][]float32, error) {
	// Resolve provider via router
	provider, route, err := e.router.Resolve(model)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve embedding model %q: %w", model, err)
	}

	resolvedModel := model
	if route.ModelName != "" {
		resolvedModel = route.ModelName
	}

	// Generate embeddings for each text via the provider's Embed method.
	// The gateway EmbeddingsRequest accepts a single input string, so we
	// call Embed once per text.
	embeddings := make([][]float32, 0, len(texts))

	for _, text := range texts {
		req := gw.EmbeddingsRequest{
			Model: resolvedModel,
			Input: text,
		}

		resp, err := provider.Embed(ctx, req)
		if err != nil {
			return nil, fmt.Errorf("embedding request failed: %w", err)
		}

		// Convert []float64 to []float32
		f32 := make([]float32, len(resp.Embedding))
		for j, v := range resp.Embedding {
			f32[j] = float32(v)
		}

		embeddings = append(embeddings, f32)
	}

	if len(embeddings) > 0 {
		logger.WithFields("model", resolvedModel, "texts", len(texts), "dimensions", len(embeddings[0])).
			Debug("embedder: generated embeddings")
	}

	return embeddings, nil
}

// ChunkText splits text into chunks of approximately maxChunkSize characters.
// It tries to split on sentence boundaries when possible.
func ChunkText(text string, maxChunkSize int) []string {
	if maxChunkSize <= 0 {
		maxChunkSize = 512
	}
	if len(text) <= maxChunkSize {
		return []string{text}
	}

	var chunks []string
	remaining := text

	for len(remaining) > 0 {
		if len(remaining) <= maxChunkSize {
			chunks = append(chunks, remaining)
			break
		}

		// Find a good split point (sentence boundary)
		splitAt := maxChunkSize
		for i := maxChunkSize; i > maxChunkSize/2; i-- {
			if remaining[i] == '.' || remaining[i] == '!' || remaining[i] == '?' || remaining[i] == '\n' {
				splitAt = i + 1
				break
			}
		}

		chunks = append(chunks, remaining[:splitAt])
		remaining = remaining[splitAt:]
	}

	return chunks
}
