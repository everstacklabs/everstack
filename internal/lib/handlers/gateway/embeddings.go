package gateway

import "context"

// HandleEmbeddings invokes the routed provider to generate embeddings.
func HandleEmbeddings(ctx context.Context, router *Router, req EmbeddingsRequest) (EmbeddingsResponse, error) {
	provider, _, err := router.Resolve(req.Model)
	if err != nil {
		return EmbeddingsResponse{}, err
	}
	return provider.Embed(ctx, req)
}
