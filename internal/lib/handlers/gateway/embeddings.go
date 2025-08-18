package gateway

import "context"

// HandleEmbeddings invokes the routed provider to generate embeddings.
func HandleEmbeddings(ctx context.Context, router *Router, req EmbeddingsRequest) (EmbeddingsResponse, error) {
	provider, route, err := router.Resolve(req.Model)
	if err != nil {
		return EmbeddingsResponse{}, err
	}
	if route.ModelName != "" {
		req.Model = route.ModelName
	}
	return provider.Embed(ctx, req)
}
