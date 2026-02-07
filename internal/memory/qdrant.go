package memory

import (
	"context"
	"fmt"

	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// QdrantStore implements VectorStore using Qdrant vector database.
type QdrantStore struct {
	address string
	apiKey  string
}

// NewQdrantStore creates a new Qdrant-backed vector store.
func NewQdrantStore(address, apiKey string) *QdrantStore {
	return &QdrantStore{
		address: address,
		apiKey:  apiKey,
	}
}

func (s *QdrantStore) Name() string { return "qdrant" }

func (s *QdrantStore) CreateCollection(ctx context.Context, tenantID string, opts CollectionOptions) (*Collection, error) {
	// TODO: Implement Qdrant gRPC CreateCollection
	logger.WithFields("backend", "qdrant", "collection", opts.Name).
		Warn("qdrant: CreateCollection not yet implemented")
	return nil, fmt.Errorf("qdrant backend not yet implemented")
}

func (s *QdrantStore) GetCollection(ctx context.Context, tenantID, name string) (*Collection, error) {
	return nil, fmt.Errorf("qdrant backend not yet implemented")
}

func (s *QdrantStore) ListCollections(ctx context.Context, tenantID string) ([]*Collection, error) {
	return nil, fmt.Errorf("qdrant backend not yet implemented")
}

func (s *QdrantStore) DeleteCollection(ctx context.Context, tenantID, name string) error {
	return fmt.Errorf("qdrant backend not yet implemented")
}

func (s *QdrantStore) AddDocuments(ctx context.Context, collectionID string, docs []Document) ([]string, error) {
	return nil, fmt.Errorf("qdrant backend not yet implemented")
}

func (s *QdrantStore) DeleteDocument(ctx context.Context, documentID string) error {
	return fmt.Errorf("qdrant backend not yet implemented")
}

func (s *QdrantStore) Store(ctx context.Context, collectionID string, chunks []Chunk) error {
	return fmt.Errorf("qdrant backend not yet implemented")
}

func (s *QdrantStore) Query(ctx context.Context, collectionID string, embedding []float32, opts QueryOptions) ([]SearchResult, error) {
	return nil, fmt.Errorf("qdrant backend not yet implemented")
}
