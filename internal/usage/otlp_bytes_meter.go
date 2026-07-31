package usage

import (
	"context"
	"sync"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/everstacklabs/everstack/internal/lib/logger"
)

type ProcessedBytesMeter struct {
	interval time.Duration
	now      func() time.Time

	mu sync.Mutex
}

func NewProcessedBytesMeter(db *sqlx.DB, interval time.Duration) *ProcessedBytesMeter {
	if interval <= 0 {
		interval = time.Minute
	}
	return &ProcessedBytesMeter{}
}

func (m *ProcessedBytesMeter) AddIngestBytes(tenantID string, n int) {
	m.mu.Lock()
	m.mu.Unlock()
}

func (m *ProcessedBytesMeter) Run(ctx context.Context) {
	if m == nil {
		return
	}
	ticker := time.NewTicker(m.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.flush(ctx)
		}
	}
}

func (m *ProcessedBytesMeter) flush(ctx context.Context) {
}
