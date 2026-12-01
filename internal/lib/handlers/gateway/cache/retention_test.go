package cache

import (
	"testing"
	"time"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/retention"
)

func TestZeroRetentionCachesIgnoreReadsAndWrites(t *testing.T) {
	exact, err := NewExactCache(DefaultExactCacheConfig())
	if err != nil {
		t.Fatal(err)
	}
	semantic := NewSemanticCache(DefaultSemanticCacheConfig())
	embeddings := NewEmbeddingCache(10, time.Hour)
	value := &CachedResponse{Response: []byte("private-canary"), CreatedAt: time.Now()}
	ordinary := retention.WithPolicy(contextkeys.WithTenantID(t.Context(), "tenant-a"), false)
	exact.SetByHashWithContext(ordinary, 1, value)
	semantic.Put("partition", "private-canary", value)
	embeddings.Set("private-canary", []float32{1})
	ctx := retention.WithPolicy(ordinary, true)
	if _, ok := exact.GetByHashWithContext(ctx, 1); ok {
		t.Fatal("existing exact cache entry served")
	}
	if _, ok := semantic.GetWithContext(ctx, "partition", "private-canary"); ok {
		t.Fatal("existing semantic entry served")
	}
	if _, ok := embeddings.GetWithContext(ctx, "private-canary"); ok {
		t.Fatal("existing embedding served")
	}
	exact.SetEnabled(true)
	exact.SetByHashWithContext(ctx, 2, value)
	semantic.PutWithContext(ctx, "partition", "new-private-canary", value)
	embeddings.SetWithContext(ctx, "new-private-canary", []float32{2})
	// A zero-value V2 cache panics if either its embedding client or Redis is
	// touched. Strict mode must reject before consulting either dependency.
	v2 := &SemanticCacheV2{}
	if _, ok := v2.Get(ctx, "partition", "private-canary"); ok {
		t.Fatal("V2 hit")
	}
	if err := v2.Put(ctx, "partition", "private-canary", value); err != nil {
		t.Fatal(err)
	}
	ctx = ordinary
	if _, ok := exact.GetByHashWithContext(ctx, 2); ok {
		t.Fatal("exact cache wrote in strict mode")
	}
	if len(semantic.entries) != 1 || embeddings.Size() != 1 {
		t.Fatal("content cached in strict mode")
	}
	if _, ok := exact.GetByHashWithContext(ctx, 1); !ok {
		t.Fatal("default cache stopped working")
	}
}
