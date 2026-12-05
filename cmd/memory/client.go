package memory

import (
	"context"
	"encoding/json"
	"fmt"

	"connectrpc.com/connect"
	cliClient "github.com/everstacklabs/everstack/internal/cli/client"
	memorypb "github.com/everstacklabs/everstack/pkg/grpc/everstack/memory/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/memory/v1/memorypbconnect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// Client is a typed Connect client for the memory API.
type Client struct {
	tenantID string
	rpc      memorypbconnect.MemoryServiceClient
	ctx      context.Context
	initErr  error
}

// ── Types ───────────────────────────────────────────────────────────

// CollectionResponse represents a memory collection.
type CollectionResponse struct {
	ID                 string            `json:"id"`
	TenantID           string            `json:"tenant_id"`
	Name               string            `json:"name"`
	Description        string            `json:"description"`
	EmbeddingModel     string            `json:"embedding_model"`
	EmbeddingDimension int               `json:"embedding_dimension"`
	DistanceMetric     string            `json:"distance_metric"`
	DocumentCount      int               `json:"document_count"`
	Metadata           map[string]string `json:"metadata,omitempty"`
	CreatedAt          string            `json:"created_at"`
	UpdatedAt          string            `json:"updated_at"`
}

// DocumentInput represents a document to be added.
type DocumentInput struct {
	Content  string            `json:"content"`
	Metadata map[string]string `json:"metadata,omitempty"`
	Source   string            `json:"source,omitempty"`
}

// SearchResult represents a single query result.
type SearchResult struct {
	DocumentID string            `json:"document_id"`
	ChunkText  string            `json:"chunk_text"`
	ChunkIndex int               `json:"chunk_index"`
	Score      float64           `json:"score"`
	Metadata   map[string]string `json:"metadata,omitempty"`
}

// AnalyticsBucket represents one time bucket in analytics output.
type AnalyticsBucket struct {
	Timestamp    string  `json:"timestamp"`
	QueryCount   int     `json:"query_count"`
	StoreCount   int     `json:"store_count"`
	DeleteCount  int     `json:"delete_count"`
	ErrorCount   int     `json:"error_count"`
	AvgLatencyMs float64 `json:"avg_latency_ms"`
}

// CollectionStat represents a top-collection entry.
type CollectionStat struct {
	CollectionName string `json:"collection_name"`
	RequestCount   int    `json:"request_count"`
}

// AnalyticsSummary is the full analytics response.
type AnalyticsSummary struct {
	Buckets        []AnalyticsBucket `json:"buckets"`
	TotalRequests  int               `json:"total_requests"`
	TotalErrors    int               `json:"total_errors"`
	AvgLatencyMs   float64           `json:"avg_latency_ms"`
	TopCollections []CollectionStat  `json:"top_collections"`
}

func (c *Client) connectReady() error {
	if c.initErr != nil {
		return c.initErr
	}
	if c.rpc == nil {
		return fmt.Errorf("memory Connect client is not configured")
	}
	return nil
}

func (c *Client) callContext() context.Context {
	if c.ctx != nil {
		return c.ctx
	}
	return context.Background()
}

func decodeProto(msg proto.Message, out interface{}) error {
	data, err := (protojson.MarshalOptions{UseProtoNames: true}).Marshal(msg)
	if err != nil {
		return fmt.Errorf("encode response: %w", err)
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

// ── Collection methods ──────────────────────────────────────────────

// ListCollections lists all collections for a tenant.
func (c *Client) ListCollections(tenantID string) ([]CollectionResponse, error) {
	if err := c.connectReady(); err != nil {
		return nil, err
	}
	tenantID = c.resolveTenantID(tenantID)
	resp, err := c.rpc.ListCollections(c.callContext(), connect.NewRequest(&memorypb.ListCollectionsRequest{TenantId: tenantID}))
	if err != nil {
		return nil, cliClient.MapError(err)
	}
	collections := make([]CollectionResponse, 0, len(resp.Msg.GetCollections()))
	for _, collection := range resp.Msg.GetCollections() {
		var mapped CollectionResponse
		if err := decodeProto(collection, &mapped); err != nil {
			return nil, err
		}
		collections = append(collections, mapped)
	}
	return collections, nil
}

// GetCollection gets a single collection by name.
func (c *Client) GetCollection(tenantID, name string) (*CollectionResponse, error) {
	if err := c.connectReady(); err != nil {
		return nil, err
	}
	tenantID = c.resolveTenantID(tenantID)
	resp, err := c.rpc.GetCollection(c.callContext(), connect.NewRequest(&memorypb.GetCollectionRequest{TenantId: tenantID, Name: name}))
	if err != nil {
		return nil, cliClient.MapError(err)
	}
	var collection CollectionResponse
	if err := decodeProto(resp.Msg.GetCollection(), &collection); err != nil {
		return nil, err
	}
	return &collection, nil
}

// CreateCollectionOpts holds options for creating a collection.
type CreateCollectionOpts struct {
	Description        string            `json:"description,omitempty"`
	EmbeddingModel     string            `json:"embedding_model,omitempty"`
	EmbeddingDimension int               `json:"embedding_dimension,omitempty"`
	DistanceMetric     string            `json:"distance_metric,omitempty"`
	Metadata           map[string]string `json:"metadata,omitempty"`
}

// CreateCollection creates a new collection.
func (c *Client) CreateCollection(tenantID, name string, opts CreateCollectionOpts) (*CollectionResponse, error) {
	if err := c.connectReady(); err != nil {
		return nil, err
	}
	tenantID = c.resolveTenantID(tenantID)
	resp, err := c.rpc.CreateCollection(c.callContext(), connect.NewRequest(&memorypb.CreateCollectionRequest{
		TenantId:           tenantID,
		Name:               name,
		Description:        opts.Description,
		EmbeddingModel:     opts.EmbeddingModel,
		EmbeddingDimension: int32(opts.EmbeddingDimension),
		DistanceMetric:     opts.DistanceMetric,
		Metadata:           opts.Metadata,
	}))
	if err != nil {
		return nil, cliClient.MapError(err)
	}
	var collection CollectionResponse
	if err := decodeProto(resp.Msg.GetCollection(), &collection); err != nil {
		return nil, err
	}
	return &collection, nil
}

// DeleteCollection deletes a collection by name.
func (c *Client) DeleteCollection(tenantID, name string) error {
	if err := c.connectReady(); err != nil {
		return err
	}
	tenantID = c.resolveTenantID(tenantID)
	_, err := c.rpc.DeleteCollection(c.callContext(), connect.NewRequest(&memorypb.DeleteCollectionRequest{TenantId: tenantID, Name: name}))
	return cliClient.MapError(err)
}

// ── Document methods ────────────────────────────────────────────────

// AddDocuments adds documents to a collection.
func (c *Client) AddDocuments(tenantID, collectionName string, docs []DocumentInput, chunkSize int) ([]string, int, error) {
	if err := c.connectReady(); err != nil {
		return nil, 0, err
	}
	tenantID = c.resolveTenantID(tenantID)
	protoDocs := make([]*memorypb.Document, 0, len(docs))
	for _, doc := range docs {
		protoDocs = append(protoDocs, &memorypb.Document{Content: doc.Content, Metadata: doc.Metadata, Source: doc.Source})
	}
	resp, err := c.rpc.AddDocuments(c.callContext(), connect.NewRequest(&memorypb.AddDocumentsRequest{
		TenantId:       tenantID,
		CollectionName: collectionName,
		Documents:      protoDocs,
		ChunkSize:      int32(chunkSize),
	}))
	if err != nil {
		return nil, 0, cliClient.MapError(err)
	}
	return resp.Msg.GetDocumentIds(), int(resp.Msg.GetChunksCreated()), nil
}

// DeleteDocument deletes one document from a collection.
func (c *Client) DeleteDocument(collectionName, documentID string) error {
	if err := c.connectReady(); err != nil {
		return err
	}
	_, err := c.rpc.DeleteDocument(c.callContext(), connect.NewRequest(&memorypb.DeleteDocumentRequest{CollectionName: collectionName, DocumentId: documentID}))
	return cliClient.MapError(err)
}

// ── Query method ────────────────────────────────────────────────────

// QueryCollection queries a collection.
func (c *Client) QueryCollection(tenantID, collectionName, query string, topK int, minScore float32) ([]SearchResult, error) {
	if err := c.connectReady(); err != nil {
		return nil, err
	}
	tenantID = c.resolveTenantID(tenantID)
	resp, err := c.rpc.QueryCollection(c.callContext(), connect.NewRequest(&memorypb.QueryCollectionRequest{
		TenantId:       tenantID,
		CollectionName: collectionName,
		Query:          query,
		TopK:           int32(topK),
		MinScore:       minScore,
	}))
	if err != nil {
		return nil, cliClient.MapError(err)
	}
	results := make([]SearchResult, 0, len(resp.Msg.GetResults()))
	for _, result := range resp.Msg.GetResults() {
		var mapped SearchResult
		if err := decodeProto(result, &mapped); err != nil {
			return nil, err
		}
		results = append(results, mapped)
	}
	return results, nil
}

// ── Analytics method ────────────────────────────────────────────────

// GetAnalytics retrieves memory analytics.
func (c *Client) GetAnalytics(tenantID, from, to string) (*AnalyticsSummary, error) {
	if err := c.connectReady(); err != nil {
		return nil, err
	}
	tenantID = c.resolveTenantID(tenantID)
	resp, err := c.rpc.GetMemoryAnalytics(c.callContext(), connect.NewRequest(&memorypb.GetMemoryAnalyticsRequest{TenantId: tenantID, From: from, To: to}))
	if err != nil {
		return nil, cliClient.MapError(err)
	}
	var summary AnalyticsSummary
	if err := decodeProto(resp.Msg, &summary); err != nil {
		return nil, err
	}
	return &summary, nil
}

func (c *Client) resolveTenantID(tenantID string) string {
	if tenantID != "" {
		return tenantID
	}
	return c.tenantID
}

// ── Setup method ────────────────────────────────────────────────────

// SetupPgVector triggers pgvector extension setup.
func (c *Client) SetupPgVector() (string, error) {
	if err := c.connectReady(); err != nil {
		return "", err
	}
	resp, err := c.rpc.SetupPgVector(c.callContext(), connect.NewRequest(&memorypb.SetupPgVectorRequest{}))
	if err != nil {
		return "", cliClient.MapError(err)
	}
	return resp.Msg.GetMessage(), nil
}
