package usage

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

func newBytesDB(t *testing.T) *sqlx.DB {
	t.Helper()
	db := pgscratch.New(t, "otlp_bytes")
	migration, err := os.ReadFile("../database/migrations/sql/postgres/billing_usage_records_20260226223000/up.sql")
	require.NoError(t, err)
	pgscratch.MustExec(t, db, string(migration))
	return db
}

func TestPGOTLPIndependentFlushesAndReplicas(t *testing.T) {
	db := newBytesDB(t)
	now := time.Now().UTC().Truncate(time.Minute).Add(20 * time.Second)
	first := now
	for i := range 2 {
		meter := NewProcessedBytesMeter(db, time.Minute)
		meter.now = func() time.Time { return now }
		meter.AddIngestBytes("a", 100+i)
		now = now.Add(time.Second)
		meter.AddIngestBytes("a", 1)
		meter.AddIngestBytes("b", 1)
		meter.flush(t.Context())
		// A final shutdown flush can fall in the same minute.
		meter.AddIngestBytes("a", 10)
		meter.flush(t.Context())
	}
	var total, records int
	var start, end time.Time
	require.NoError(t, db.QueryRow(`SELECT sum(quantity),count(*),min(period_start),max(period_end) FROM billing_usage_records WHERE tenant_id='a'`).Scan(&total, &records, &start, &end))
	require.Equal(t, 223, total)
	require.Equal(t, 4, records)
	require.Equal(t, first, start.UTC())
	require.True(t, !end.After(now.Add(time.Microsecond)))
	require.NoError(t, db.Get(&total, `SELECT sum(quantity) FROM billing_usage_records WHERE tenant_id='b'`))
	require.Equal(t, 2, total)
}

func TestPGOTLPFailedWritePreservesOriginalObservationWindow(t *testing.T) {
	db := newBytesDB(t)
	now := time.Now().UTC().Truncate(time.Second)
	first := now
	meter := NewProcessedBytesMeter(db, time.Minute)
	meter.now = func() time.Time { return now }
	meter.AddIngestBytes("a", 1234)
	pgscratch.MustExec(t, db, "ALTER TABLE billing_usage_records ADD CONSTRAINT fail_write CHECK(false)")
	meter.flush(t.Context())
	pgscratch.MustExec(t, db, "ALTER TABLE billing_usage_records DROP CONSTRAINT fail_write")
	now = now.Add(48 * time.Hour)
	meter.AddIngestBytes("a", 25)
	meter.flush(t.Context())
	var total, eligible int
	require.NoError(t, db.QueryRow(`SELECT sum(quantity),sum(quantity) FILTER (WHERE period_start >= $1) FROM billing_usage_records`, first.Add(time.Minute)).Scan(&total, &eligible))
	require.Equal(t, 1259, total)
	require.Equal(t, 25, eligible, "a retry must not move bytes across activation")
}

// Simulate a successful commit followed by loss of its response, with
// more bytes arriving before the next successful retry.
func TestPGOTLPLostAcknowledgementNeverRebills(t *testing.T) {
	db := newBytesDB(t)
	m := NewProcessedBytesMeter(db, time.Minute)
	store := m.write
	fail := true
	var seen []BillingUsageRecord
	m.write = func(ctx context.Context, rec BillingUsageRecord) error {
		err := store(ctx, rec)
		if err != nil {
			return err
		}
		if rec.TenantID == "a" {
			seen = append(seen, rec)
			if fail {
				return errors.New("commit uncertain")
			}
		}
		return nil
	}
	for _, n := range []int{1000, 200, 30} {
		m.AddIngestBytes("a", n)
		m.AddIngestBytes("b", 2)
		m.flush(t.Context())
	}
	var sum int
	require.NoError(t, db.Get(&sum, `SELECT sum(quantity) FROM billing_usage_records WHERE tenant_id='b'`))
	require.Equal(t, 6, sum, "broken tenant must not stall the others")
	fail = false
	m.flush(t.Context())
	require.Len(t, seen, 5)
	for _, rec := range seen[1:4] {
		require.Equal(t, seen[0], rec)
	}
	require.NotEqual(t, seen[0].IdempotencyKey, seen[4].IdempotencyKey)
	require.NoError(t, db.Get(&sum, `SELECT sum(quantity) FROM billing_usage_records WHERE tenant_id='a'`))
	require.Equal(t, 1230, sum)
}
