package billing

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/billingmeter"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/services/catalog"
	_ "github.com/jackc/pgx/v5/stdlib"
)

// attributionCatalogYAML adds a model with exact cache rates to the shared
// test models.
const attributionCatalogYAML = `
providers:
  fake:
    name: fake
    models:
      - name: priced-1
        input_cost_per_1k: 0.010
        output_cost_per_1k: 0.030
        capabilities: [chat]
        status: available
      - name: cached-1
        input_cost_per_1k: 0.003
        output_cost_per_1k: 0.015
        cache_read_cost_per_1k: 0.0003
        cache_write_cost_per_1k: 0.00375
        cache_write_1h_cost_per_1k: 0.006
        capabilities: [chat]
        status: available
      - name: priced-embed
        input_cost_per_1k: 0.002
        output_cost_per_1k: 0
        capabilities: [embeddings]
        status: available
      - name: zero-rate
        input_cost_per_1k: 0
        output_cost_per_1k: 0
        capabilities: [chat]
        status: available
`

func attributionCatalog(t *testing.T) *catalog.Cache {
	t.Helper()
	c := catalog.NewCache()
	if err := c.Load([]byte(attributionCatalogYAML), []byte("providers: {}\n")); err != nil {
		t.Fatalf("load catalog: %v", err)
	}
	return c
}

func byokCfg(sink Sink, cat *catalog.Cache) Config {
	return Config{Meter: sink, Provenance: billingmeter.ProvenanceBYOK, KeyID: "provider-key-1", CatalogCache: cat}
}

// keyCtx is a request authenticated with gateway API key keyID of tenant-a.
func keyCtx(keyID string) context.Context {
	return contextkeys.WithAuthenticatedAPIKeyID(tenantCtx("tenant-a"), "tenant-a", "hash-"+keyID, keyID)
}

// budgetSink is a fakeSink with the v2 capability: it records every
// AdmitSpend and counts the holds still open (P's lifetime at the seam; the
// meter's own P arithmetic is tested in billingmeter).
type budgetSink struct {
	*fakeSink
	mu      sync.Mutex
	admits  []billingmeter.SpendAttempt
	holds   int
	panicky bool
}

func (s *budgetSink) AdmitSpend(_ context.Context, a billingmeter.SpendAttempt) billingmeter.PendingSpend {
	if s.panicky {
		panic("spend evaluator bug")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.admits = append(s.admits, a)
	s.holds++
	return billingmeter.PendingSpend{}
}

func (s *budgetSink) ReleaseSpend(billingmeter.PendingSpend) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.holds--
}

func (s *budgetSink) open() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.holds
}

type durableKeySink struct {
	*budgetSink
	admittedIDs []string
}

func (*durableKeySink) RecordFailedAttempts() bool { return true }

func (s *durableKeySink) AcquireSpend(_ context.Context, a billingmeter.SpendAttempt) (billingmeter.PendingSpend, error) {
	s.admittedIDs = append(s.admittedIDs, a.AttemptID)
	return billingmeter.PendingSpend{}, nil
}

type enforcingKeySink struct {
	*budgetSink
	calls int
}

func (s *enforcingKeySink) AcquireSpend(_ context.Context, a billingmeter.SpendAttempt) (billingmeter.PendingSpend, error) {
	s.calls++
	return billingmeter.PendingSpend{}, billingmeter.SpendV2LimitError(billingmeter.SpendV2Limit{APIKeyID: a.APIKeyID, Period: "monthly", LimitMicros: 1_000_000}, time.Now())
}
