package usage

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// ProcessedBytesMeter combines accepted, decompressed OTLP payloads from
// one gateway. Only billing can resolve a tenant (organization or managed
// instance) to a wallet and price its bytes.
type ProcessedBytesMeter struct {
	interval time.Duration
	now      func() time.Time
	write    func(context.Context, BillingUsageRecord) error

	mu     sync.Mutex
	active map[string]byteWindow

	// At most one immutable retry and one collecting window per tenant.
	// An error can mean a committed INSERT whose acknowledgement was lost.
	// Combining a retry with new bytes would charge it twice.
	flushMu sync.Mutex
	pending map[string]BillingUsageRecord
}

type byteWindow struct {
	bytes       int64
	first, last time.Time
}

func NewProcessedBytesMeter(db *sqlx.DB, interval time.Duration) *ProcessedBytesMeter {
	if interval <= 0 {
		interval = time.Minute
	}
	return &ProcessedBytesMeter{
		interval: interval, now: time.Now,
		write: func(ctx context.Context, rec BillingUsageRecord) error {
			return InsertBillingUsageRecord(ctx, db, rec)
		},
		active:  make(map[string]byteWindow),
		pending: make(map[string]BillingUsageRecord),
	}
}

// AddIngestBytes records an accepted payload, independent of the time the
// meter flushes. A later retry cannot move earlier traffic past activation.
func (m *ProcessedBytesMeter) AddIngestBytes(tenantID string, n int) {
	if m == nil || n <= 0 {
		return
	}
	tenantID = strings.TrimSpace(tenantID)
	if tenantID == "" {
		return
	}
	at := m.now().UTC().Truncate(time.Microsecond)
	m.mu.Lock()
	defer m.mu.Unlock()
	w := m.active[tenantID]
	// Keep each database quantity exactly representable as a float64.
	if int64(n) > (1<<53)-w.bytes {
		logger.Warn("otlp meter: accumulated byte count exceeds exact storage range")
		return
	}
	if w.first.IsZero() || at.Before(w.first) {
		w.first = at
	}
	if at.After(w.last) {
		w.last = at
	}
	w.bytes += int64(n)
	m.active[tenantID] = w
}

// Run keeps ingestion independent of database availability and makes a
// final bounded attempt during a clean shutdown.
func (m *ProcessedBytesMeter) Run(ctx context.Context) {
	if m == nil {
		return
	}
	ticker := time.NewTicker(m.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			final, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			m.flush(final)
			cancel()
			return
		case <-ticker.C:
			m.flush(ctx)
		}
	}
}

func (m *ProcessedBytesMeter) flush(ctx context.Context) {
	m.flushMu.Lock()
	defer m.flushMu.Unlock()
	for tenant, rec := range m.pending {
		if m.persist(ctx, rec) {
			delete(m.pending, tenant)
		}
	}

	// Do not hold the ingest lock during writes. Tenants with a failed
	// retry keep accumulating separately while other tenants make progress.
	m.mu.Lock()
	ready := make(map[string]byteWindow, len(m.active))
	for tenant, w := range m.active {
		if _, blocked := m.pending[tenant]; blocked {
			continue
		}
		ready[tenant] = w
		delete(m.active, tenant)
	}
	m.mu.Unlock()

	for tenant, w := range ready {
		rec := w.record(tenant)
		if !m.persist(ctx, rec) {
			m.pending[tenant] = rec
		}
	}
}

func (m *ProcessedBytesMeter) persist(ctx context.Context, rec BillingUsageRecord) bool {
	if err := m.write(ctx, rec); err != nil {
		logger.WithError(err).Warn("otlp meter: could not persist a processed byte batch, retaining it for retry")
		return false
	}
	return true
}

func (w byteWindow) record(tenant string) BillingUsageRecord {
	// One tenant may send through several replicas or flush more than once
	// within an interval. Only retries of this particular batch share a key.
	id := uuid.NewString()
	start, end := w.first, w.last.Add(time.Microsecond)
	return BillingUsageRecord{
		IdempotencyKey: "otlp-bytes:v2:" + id,
		TenantID:       tenant,
		ResourceType:   "otlp",
		SourceType:     "otlp.ingest",
		SourceRef:      id,
		MetricType:     "otlp.processed_bytes",
		Unit:           "bytes",
		Quantity:       float64(w.bytes),
		PeriodStart:    &start,
		PeriodEnd:      &end,
	}
}
