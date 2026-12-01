// Package cache provides caching implementations for the gateway.
package cache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sync/atomic"

	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/retention"
)

// SemanticCacheV2 implements semantic similarity caching using embeddings and Redis
type SemanticCacheV2 struct {
	vectorStore  VectorStore
	memoryCache  *SemanticCache // Fallback to existing MinHash-based cache
	embedder     *EmbeddingService
	tokenizer    Tokenizer
	config       validator.SemanticCacheConfig
	tracingHooks TracingHooks // Optional tracing hooks for span hierarchy

	// Stats
	hits       atomic.Uint64
	misses     atomic.Uint64
	memoryHits atomic.Uint64
	errors     atomic.Uint64
}

// NewSemanticCacheV2 creates a new semantic cache with embeddings and vector search
func NewSemanticCacheV2(
	cfg validator.SemanticCacheConfig,
	redisClient *RedisClient,
	router Router,
) (*SemanticCacheV2, error) {
	if !cfg.Enabled {
		return nil, fmt.Errorf("semantic cache is not enabled")
	}

	if router == nil {
		return nil, fmt.Errorf("router is required for semantic cache")
	}

	// Initialize tokenizer
	var tokenizer Tokenizer
	if cfg.Tokenizer.Type == "bpe" && cfg.Tokenizer.VocabFile != "" {
		tk, err := NewBPETokenizer(cfg.Tokenizer.VocabFile)
		if err != nil {
			logger.WithError(err).Warn("Failed to load BPE tokenizer, falling back to simple tokenizer")
			tokenizer = NewSimpleTokenizer()
		} else {
			tokenizer = tk
		}
	} else {
		tokenizer = NewSimpleTokenizer()
	}

	// Initialize embedding service using router
	// Router will resolve the model from gateway.models configuration
	embedder, err := NewEmbeddingService(cfg.Embedding, router)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize embedding service: %w", err)
	}

	// Auto-detect dimensions if not specified
	dimensions := cfg.Embedding.Dimensions
	if dimensions == 0 {
		// Default to 1536 (OpenAI text-embedding-3-small)
		dimensions = 1536
		logger.WithFields("model", cfg.Embedding.Model).Info("Dimensions not specified, using default 1536")
	}

	// Initialize vector store if Redis is available
	var vectorStore VectorStore
	if redisClient != nil && redisClient.IsConnected() {
		indexName := redisClient.Config().Search.IndexName
		if indexName == "" {
			indexName = "semantic_cache_idx"
		}

		vs, err := NewRedisVectorStore(redisClient, indexName, dimensions, cfg.TTL)
		if err != nil {
			logger.WithError(err).Warn("Failed to initialize vector store, will use memory cache only")
		} else {
			vectorStore = vs
		}
	}

	// Initialize memory cache as fallback
	// Use existing MinHash-based semantic cache
	memoryCache := NewSemanticCache(SemanticCacheConfig{
		MaxEntries:  cfg.MaxEntries,
		TTL:         cfg.TTL,
		MinHash:     DefaultMinHashConfig(),
		NumLSHBands: 64,
	})

	logger.WithFields(
		"backend", cfg.Backend,
		"model", cfg.Embedding.Model,
		"threshold", cfg.SimilarityThreshold,
		"vector_store_enabled", vectorStore != nil,
	).Info("SemanticCacheV2 initialized")

	return &SemanticCacheV2{
		vectorStore:  vectorStore,
		memoryCache:  memoryCache,
		embedder:     embedder,
		tokenizer:    tokenizer,
		config:       cfg,
		tracingHooks: &NoopTracingHooks{}, // Default to no-op, can be set via SetTracingHooks
	}, nil
}

// SetTracingHooks sets the tracing hooks for this cache.
// This allows tracing to be injected without the cache package importing telemetry.
func (c *SemanticCacheV2) SetTracingHooks(hooks TracingHooks) {
	if hooks != nil {
		c.tracingHooks = hooks
	}
}

// Get looks up a semantically similar cached response within partition
// (see SemanticPartition: tenant + request context). An empty partition or a
// missing tenant is a miss; there is no unscoped fallback.
// Tracing hooks are used to create proper span hierarchy for embedding and search operations.
func (c *SemanticCacheV2) Get(ctx context.Context, partition, query string) (*CachedResponse, bool) {
	if retention.Enabled(ctx) {
		return nil, false
	}
	tenantID := TenantFromContext(ctx)
	if query == "" || partition == "" || tenantID == "" {
		c.misses.Add(1)
		return nil, false
	}

	// 1. Generate embedding using router (automatically resolves provider)
	// Wrap in embedding span for proper trace hierarchy
	embeddingCtx, embeddingSpan := c.tracingHooks.StartEmbeddingSpan(ctx, c.embedder.Model(), len(query))
	embedding, err := c.embedder.Embed(embeddingCtx, query)
	if err != nil {
		embeddingSpan.SetError(err)
		embeddingSpan.End()

		logger.WithError(err).Warn("Failed to generate embedding, falling back to memory cache")
		c.errors.Add(1)
		// Fallback to the partitioned MinHash memory cache.
		resp, found := c.memoryCache.Get(partition, query)
		if found {
			c.memoryHits.Add(1)
		} else {
			c.misses.Add(1)
		}
		return resp, found
	}
	embeddingSpan.SetAttributes(map[string]interface{}{
		"cache.semantic.embedding_dimensions": len(embedding),
	})
	embeddingSpan.SetSuccess()
	embeddingSpan.End()

	// 2. Search in Redis vector store, filtered to the caller's partition.
	// Wrap in search span for proper trace hierarchy
	if c.vectorStore != nil {
		searchCtx, searchSpan := c.tracingHooks.StartSearchSpan(ctx, "redis")
		results, err := c.vectorStore.Search(searchCtx, embedding, 5, c.config.SimilarityThreshold, partition)
		if err != nil {
			// Use SetWarning instead of SetError - cache failures are non-critical
			// The request will continue with fallback to provider
			searchSpan.SetWarning(err)
			searchSpan.End()

			logger.WithError(err).Warn("Vector search failed, falling back to memory cache")
			c.errors.Add(1)
		} else if len(results) > 0 {
			// Found a match above threshold
			searchSpan.SetAttributes(map[string]interface{}{
				"cache.semantic.candidates_returned": len(results),
				"cache.semantic.best_score":          results[0].Score,
				"cache.semantic.threshold_met":       true,
			})
			searchSpan.SetSuccess()
			searchSpan.End()

			c.hits.Add(1)
			logger.WithFields(
				"similarity", results[0].Score,
			).Debug("Semantic cache HIT (vector store)")
			return &results[0].Response, true
		} else {
			searchSpan.SetAttributes(map[string]interface{}{
				"cache.semantic.candidates_returned": 0,
				"cache.semantic.threshold_met":       false,
			})
			searchSpan.SetSuccess()
			searchSpan.End()
		}
	}

	// 3. Fallback to the partitioned MinHash memory cache.
	if resp, found := c.memoryCache.Get(partition, query); found {
		c.memoryHits.Add(1)
		logger.Debug("Semantic cache HIT (memory fallback)")
		return resp, true
	}

	c.misses.Add(1)
	logger.Debug("Semantic cache MISS")
	return nil, false
}

// Put stores a response in the semantic cache under partition. Without a
// partition or an authenticated tenant nothing is stored.
// Tracing hooks are used to create proper span hierarchy for embedding operations.
func (c *SemanticCacheV2) Put(ctx context.Context, partition, query string, response *CachedResponse) error {
	if retention.Enabled(ctx) {
		return nil
	}
	if query == "" || response == nil {
		return fmt.Errorf("query and response are required")
	}
	tenantID := TenantFromContext(ctx)
	if partition == "" || tenantID == "" {
		return fmt.Errorf("semantic cache: refusing to store without a tenant partition")
	}

	// 1. Generate embedding using router
	// Wrap in embedding span for proper trace hierarchy
	embeddingCtx, embeddingSpan := c.tracingHooks.StartEmbeddingSpan(ctx, c.embedder.Model(), len(query))
	embedding, err := c.embedder.Embed(embeddingCtx, query)
	if err != nil {
		embeddingSpan.SetError(err)
		embeddingSpan.End()

		logger.WithError(err).Warn("Failed to generate embedding for caching")
		c.errors.Add(1)
		// Still store in the partitioned memory cache
		c.memoryCache.Put(partition, query, response)
		return err
	}
	embeddingSpan.SetAttributes(map[string]interface{}{
		"cache.semantic.embedding_dimensions": len(embedding),
	})
	embeddingSpan.SetSuccess()
	embeddingSpan.End()

	// 2. Store in Redis vector store. The key keeps the tenant prefix (so a
	// tenant-scoped Clear still finds it); the indexed TAG is the partition.
	if c.vectorStore != nil {
		key := fmt.Sprintf("cache:semantic:%s:%s:%s", tenantID, partition, hashQuery(query))
		if err := c.vectorStore.Store(ctx, key, embedding, response, partition); err != nil {
			logger.WithError(err).Warn("Failed to store in Redis vector store")
			c.errors.Add(1)
		} else {
			logger.WithFields("key", key).Debug("Stored in vector store")
		}
	}

	// 3. Also store in the partitioned memory cache as fallback
	c.memoryCache.Put(partition, query, response)

	return nil
}

// Stats returns cache statistics
func (c *SemanticCacheV2) Stats() (hits, misses, memoryHits, errors uint64, hitRatio float64) {
	hits = c.hits.Load()
	misses = c.misses.Load()
	memoryHits = c.memoryHits.Load()
	errors = c.errors.Load()

	totalHits := hits + memoryHits
	total := totalHits + misses
	if total > 0 {
		hitRatio = float64(totalHits) / float64(total)
	}

	return
}

// ResetStats resets the cache statistics
func (c *SemanticCacheV2) ResetStats() {
	c.hits.Store(0)
	c.misses.Store(0)
	c.memoryHits.Store(0)
	c.errors.Store(0)
}

// Clear removes all entries from the cache for the tenant in context.
func (c *SemanticCacheV2) Clear(ctx context.Context) error {
	tenantID := TenantFromContext(ctx)

	// Clear vector store — scoped to tenant when tenantID is available
	if c.vectorStore != nil {
		if err := c.vectorStore.Clear(ctx, tenantID); err != nil {
			logger.WithError(err).Warn("Failed to clear vector store")
		}
	}

	// Clear memory cache
	c.memoryCache.Clear()

	logger.Info("Semantic cache cleared")
	return nil
}

// Size returns the number of cached entries (from memory cache)
func (c *SemanticCacheV2) Size() int {
	return c.memoryCache.Size()
}

// Threshold returns the similarity threshold
func (c *SemanticCacheV2) Threshold() float64 {
	return c.config.SimilarityThreshold
}

// Model returns the embedding model name
func (c *SemanticCacheV2) Model() string {
	return c.config.Embedding.Model
}

// hashQuery generates a hash for a query string
func hashQuery(query string) string {
	hash := sha256.Sum256([]byte(query))
	return hex.EncodeToString(hash[:])
}

// SemanticCacheInterface defines the interface for semantic caches
// This allows both SemanticCache (MinHash) and SemanticCacheV2 (embeddings) to be used interchangeably
type SemanticCacheInterface interface {
	// Get and Put operate on one partition (SemanticPartition: tenant +
	// request context). Implementations must never match across partitions
	// and must treat an empty partition as "no cache".
	Get(ctx context.Context, partition, query string) (*CachedResponse, bool)
	Put(ctx context.Context, partition, query string, response *CachedResponse) error
	Clear(ctx context.Context) error
	Size() int
	Threshold() float64
}

// Ensure SemanticCacheV2 implements the interface
var _ SemanticCacheInterface = (*SemanticCacheV2)(nil)
