package usage

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestProcessedBytesMeterAccumulatesAndDrains(t *testing.T) {
	m := NewProcessedBytesMeter(nil, time.Minute)
	var records []BillingUsageRecord
	m.write = func(_ context.Context, r BillingUsageRecord) error { records = append(records, r); return nil }
	m.AddIngestBytes("t1", 100)
	m.AddIngestBytes("t1", 50)
	m.AddIngestBytes("t2", 200)
	m.AddIngestBytes("", 999)
	m.AddIngestBytes("   ", 999)
	m.AddIngestBytes("t3", 0)
	m.AddIngestBytes("t3", -100)
	var nilMeter *ProcessedBytesMeter
	nilMeter.AddIngestBytes("t1", 5)
	m.flush(t.Context())
	m.flush(t.Context())
	require.Len(t, records, 2)
	totals := map[string]float64{}
	for _, r := range records {
		totals[r.TenantID] = r.Quantity
	}
	require.Equal(t, map[string]float64{"t1": 150, "t2": 200}, totals)
}

func TestProcessedBytesMeterRecordShape(t *testing.T) {
	first := time.Unix(1_700_000_000, 0).UTC()
	win := byteWindow{first: first, last: first.Add(2 * time.Second), bytes: 4096}
	rec := win.record("tenant-x")
	require.Equal(t, "otlp.processed_bytes", rec.MetricType)
	require.Equal(t, "bytes", rec.Unit)
	require.Equal(t, 4096., rec.Quantity)
	require.Zero(t, rec.CostUSD, "only billing resolves a tenant and prices bytes")
	require.Equal(t, "tenant-x", rec.TenantID)
	require.True(t, strings.HasPrefix(rec.IdempotencyKey, "otlp-bytes:v2:"))
	require.NotEmpty(t, rec.SourceRef)
	require.NotEqual(t, rec.IdempotencyKey, win.record("tenant-x").IdempotencyKey)
	require.Equal(t, first, *rec.PeriodStart)
	require.Equal(t, win.last.Add(time.Microsecond), *rec.PeriodEnd)
}

func TestProcessedBytesMeterConcurrentFlushAndShutdown(t *testing.T) {
	m := NewProcessedBytesMeter(nil, time.Hour)
	var received float64
	m.write = func(ctx context.Context, rec BillingUsageRecord) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		received += rec.Quantity
		return nil
	}
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range 500 {
				m.AddIngestBytes("t1", 1)
				if j%36 == 0 {
					m.flush(t.Context())
				}
			}
		}()
	}
	wg.Wait()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	m.Run(ctx)
	require.Equal(t, 5000., received)
}
