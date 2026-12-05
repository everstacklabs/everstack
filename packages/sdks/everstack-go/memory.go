package everstack

import (
	"context"
	"errors"
	"fmt"
	"net/url"
)

// MemoryResource provides access to vector memory resources.
type MemoryResource struct {
	Collections *MemoryCollectionsResource
}

func newMemoryResource(t *Transport) *MemoryResource {
	return &MemoryResource{Collections: &MemoryCollectionsResource{t: t}}
}

// MemoryCollectionsResource manages vector memory collections and documents.
type MemoryCollectionsResource struct {
	t *Transport
}

// MemoryCollection describes a vector memory collection.
type MemoryCollection struct {
	ID                 string            `json:"id"`
	TenantID           string            `json:"tenant_id"`
	Name               string            `json:"name"`
	Description        string            `json:"description,omitempty"`
	EmbeddingModel     string            `json:"embedding_model"`
	EmbeddingDimension int               `json:"embedding_dimension"`
	DistanceMetric     string            `json:"distance_metric"`
	DocumentCount      int64             `json:"document_count"`
	Metadata           map[string]string `json:"metadata,omitempty"`
	CreatedAt          string            `json:"created_at"`
	UpdatedAt          string            `json:"updated_at"`
}

// MemoryCollectionCreateParams configures a new vector memory collection.
type MemoryCollectionCreateParams struct {
	Name               string            `json:"name"`
	Description        string            `json:"description,omitempty"`
	EmbeddingModel     string            `json:"embedding_model,omitempty"`
	EmbeddingDimension int               `json:"embedding_dimension,omitempty"`
	DistanceMetric     string            `json:"distance_metric,omitempty"`
	Metadata           map[string]string `json:"metadata,omitempty"`
}

// MemoryDocument is a document to add to a memory collection.
type MemoryDocument struct {
	Content  string            `json:"content"`
	Metadata map[string]string `json:"metadata,omitempty"`
	Source   string            `json:"source,omitempty"`
}

// MemoryAddDocumentsParams configures document ingestion.
type MemoryAddDocumentsParams struct {
	Documents []MemoryDocument `json:"documents"`
	ChunkSize int              `json:"chunk_size,omitempty"`
}

// MemoryAddDocumentsResult reports added document and chunk identifiers.
type MemoryAddDocumentsResult struct {
	DocumentIDs   []string `json:"document_ids"`
	ChunksCreated int      `json:"chunks_created"`
}

// MemoryQueryParams configures a semantic search.
type MemoryQueryParams struct {
	Query          string            `json:"query"`
	TopK           int               `json:"top_k,omitempty"`
	MinScore       float64           `json:"min_score,omitempty"`
	MetadataFilter map[string]string `json:"metadata_filter,omitempty"`
}

// MemorySearchResult is one matched memory chunk.
type MemorySearchResult struct {
	DocumentID string            `json:"document_id"`
	ChunkText  string            `json:"chunk_text"`
	ChunkIndex int               `json:"chunk_index"`
	Score      float64           `json:"score"`
	Metadata   map[string]string `json:"metadata,omitempty"`
}

// List returns all memory collections.
func (r *MemoryCollectionsResource) List(ctx context.Context) ([]MemoryCollection, error) {
	var response struct {
		Collections []MemoryCollection `json:"collections"`
	}
	err := r.t.Request(ctx, "GET", "/v1/memory/collections", nil, nil, &response)
	return response.Collections, err
}

// Get returns a memory collection by name.
func (r *MemoryCollectionsResource) Get(ctx context.Context, name string) (*MemoryCollection, error) {
	var response struct {
		Collection MemoryCollection `json:"collection"`
	}
	err := r.t.Request(ctx, "GET", memoryCollectionPath(name), nil, nil, &response)
	return &response.Collection, err
}

// Create adds a memory collection.
func (r *MemoryCollectionsResource) Create(ctx context.Context, params *MemoryCollectionCreateParams) (*MemoryCollection, error) {
	if params == nil {
		return nil, errors.New("everstack: memory collection create params must not be nil")
	}
	var response struct {
		Collection MemoryCollection `json:"collection"`
	}
	err := r.t.Request(ctx, "POST", "/v1/memory/collections", params, nil, &response)
	return &response.Collection, err
}

// Delete removes a memory collection.
func (r *MemoryCollectionsResource) Delete(ctx context.Context, name string) error {
	return r.t.Request(ctx, "DELETE", memoryCollectionPath(name), nil, nil, nil)
}

// AddDocuments adds documents to a memory collection.
func (r *MemoryCollectionsResource) AddDocuments(ctx context.Context, name string, params *MemoryAddDocumentsParams) (*MemoryAddDocumentsResult, error) {
	if params == nil {
		return nil, errors.New("everstack: memory add documents params must not be nil")
	}
	var response MemoryAddDocumentsResult
	err := r.t.Request(ctx, "POST", memoryCollectionPath(name)+"/documents", params, nil, &response)
	return &response, err
}

// DeleteDocument removes a document from a memory collection.
func (r *MemoryCollectionsResource) DeleteDocument(ctx context.Context, name, documentID string) error {
	path := fmt.Sprintf("%s/documents/%s", memoryCollectionPath(name), url.PathEscape(documentID))
	return r.t.Request(ctx, "DELETE", path, nil, nil, nil)
}

// Query searches a memory collection.
func (r *MemoryCollectionsResource) Query(ctx context.Context, name string, params *MemoryQueryParams) ([]MemorySearchResult, error) {
	if params == nil {
		return nil, errors.New("everstack: memory query params must not be nil")
	}
	var response struct {
		Results []MemorySearchResult `json:"results"`
	}
	err := r.t.Request(ctx, "POST", memoryCollectionPath(name)+"/query", params, nil, &response)
	return response.Results, err
}

func memoryCollectionPath(name string) string {
	return "/v1/memory/collections/" + url.PathEscape(name)
}
