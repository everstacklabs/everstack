package v1

// The storage sweep records estimates only. These rows are independent of
// sandbox root disk, Cloud credits and Stripe.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/sandbox/volstore"
	"github.com/everstacklabs/everstack/internal/storage"
	"github.com/everstacklabs/everstack/internal/usage"
)

const defaultVolumeMeterInterval = time.Hour

// VolumeUsageMeter records the occupancy of object-backed volumes.
type VolumeUsageMeter struct {
	db       *sqlx.DB
	store    storage.ObjectStore
	bucket   string
	interval time.Duration
	// rateFn resolves the per-GiB-hour storage rate for a tenant (incl. tier).
	rateFn func(ctx context.Context, tenantID string) float64
}

// NewVolumeUsageMeter builds a sweep. Returns nil when storage backing is not
// configured (nil store / empty bucket) — volumes are then metadata-only and
// there is nothing to measure.
func NewVolumeUsageMeter(
	db *sqlx.DB,
	store storage.ObjectStore,
	bucket string,
	rateFn func(ctx context.Context, tenantID string) float64,
) *VolumeUsageMeter {
	if db == nil || store == nil || bucket == "" {
		return nil
	}
	return &VolumeUsageMeter{
		db:       db,
		store:    store,
		bucket:   bucket,
		interval: defaultVolumeMeterInterval,
		rateFn:   rateFn,
	}
}

// Run blocks, sweeping every interval until ctx is cancelled.
func (m *VolumeUsageMeter) Run(ctx context.Context) {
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
			m.sweepOnce(ctx)
		}
	}
}

func (m *VolumeUsageMeter) sweepOnce(ctx context.Context) {
	repo := &volumeRepo{db: m.db}
	vols, err := repo.listAll()
	if err != nil {
		logger.WithFields("error", err.Error()).Warn("volume_meter: failed to list volumes")
		return
	}
	for i := range vols {
		if ctx.Err() != nil {
			return
		}
		m.meterVolume(ctx, repo, &vols[i], time.Time{})
	}
}

func (m *VolumeUsageMeter) meterVolume(ctx context.Context, repo *volumeRepo, v *Volume, now time.Time) {
	objects, err := m.store.List(ctx, volstore.BucketName(v.TenantID), volumeObjectPrefix(v.ID))
	if err == nil {
		if now.IsZero() {
			now = time.Now().UTC()
		}
		err = m.recordSample(ctx, repo, v, objects, now)
	}
	if err != nil {
		logger.WithFields("volume_id", v.ID, "error", err.Error()).Warn("volume_meter: measurement failed")
	}
}

// The listing and rate lookup must not hold locks. Serialize only the
// checkpoint, inventory and usage write, and discard stale observations.
func (m *VolumeUsageMeter) recordSample(ctx context.Context, repo *volumeRepo, v *Volume, objects []storage.BucketObject, now time.Time) error {
	now = now.UTC().Truncate(time.Microsecond)
	rate := 0.0
	if m.rateFn != nil {
		rate = m.rateFn(ctx, v.TenantID)
	}
	if rate < 0 || math.IsNaN(rate) || math.IsInf(rate, 0) {
		return errors.New("invalid volume rate")
	}
	tx, err := repo.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var current Volume
	if err := tx.GetContext(ctx, &current, `SELECT * FROM sandbox_volumes WHERE id=$1 AND tenant_id=$2 FOR UPDATE`, v.ID, v.TenantID); err != nil {
		return err
	}
	// A slower listing can finish after a newer inventory was committed.
	// It cannot describe the interval that began at that new checkpoint.
	if current.UsageMeasuredAt.Valid != v.UsageMeasuredAt.Valid ||
		(current.UsageMeasuredAt.Valid && !current.UsageMeasuredAt.Time.Equal(v.UsageMeasuredAt.Time)) {
		return nil
	}
	start := current.CreatedAt.UTC()
	if current.UsageMeasuredAt.Valid {
		start = current.UsageMeasuredAt.Time.UTC()
	}
	if !start.Before(now) {
		return nil
	}

	var previous map[string]int64
	windowRate := rate
	if current.UsageMeasuredAt.Valid {
		var raw []byte
		err := tx.QueryRowContext(ctx, `SELECT object_sizes, rate_usd FROM sandbox_volume_meter_state
			WHERE volume_id=$1 AND tenant_id=$2 AND measured_at=$3`, current.ID, current.TenantID, start).Scan(&raw, &windowRate)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			// Legacy volumes have only the previous aggregate and no rate.
		case err != nil:
			return err
		default:
			if err := json.Unmarshal(raw, &previous); err != nil {
				return err
			}
		}
	}
	sample, err := sampleVolume(&current, start, now, previous, objects)
	if err != nil {
		return err
	}
	if sample.GiBHours > 0 {
		status := "estimated"
		if windowRate == 0 {
			status = "unpriced"
		}
		cost := sample.GiBHours * windowRate
		if math.IsInf(cost, 0) || math.IsNaN(cost) {
			return errors.New("volume estimate out of range")
		}
		rec := usage.BillingUsageRecord{
			IdempotencyKey: fmt.Sprintf("volume:v2:%s:%d", objectFingerprint(current.ID, current.TenantID), start.UnixMicro()),
			TenantID:       current.TenantID,
			ResourceType:   "volume",
			ResourceID:     current.ID,
			SourceType:     "volume.usage",
			SourceRef:      current.ID,
			MetricType:     "volume.storage_gib_hours",
			Quantity:       sample.GiBHours,
			Unit:           "gib_hours",
			Status:         status,
			CostUSD:        cost,
			Currency:       "USD",
			PeriodStart:    &start,
			PeriodEnd:      &now,
			Metadata: map[string]any{
				"opening_bytes":        current.UsedBytes,
				"used_bytes":           sample.UsedBytes,
				"used_gib":             float64(sample.UsedBytes) / (1 << 30),
				"hours":                now.Sub(start).Hours(),
				"rate_usd":             windowRate,
				"opening_rate_known":   previous != nil,
				"sample_method":        "last_modified_or_midpoint",
				"unobserved_changes":   sample.Unobserved,
				"sample_min_gib_hours": sample.MinGiBHours,
				"sample_max_gib_hours": sample.MaxGiBHours,
				"settlement":           "unbilled",
			},
		}
		if err := usage.InsertNewRecordTx(ctx, tx, rec); err != nil {
			return err
		}
	}
	sizes, err := json.Marshal(sample.Sizes)
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO sandbox_volume_meter_state
			(volume_id,tenant_id,measured_at,rate_usd,object_sizes)
			VALUES ($1,$2,$3,$4,$5::jsonb)
			ON CONFLICT (volume_id) DO UPDATE SET
				measured_at=EXCLUDED.measured_at,rate_usd=EXCLUDED.rate_usd,object_sizes=EXCLUDED.object_sizes
			WHERE sandbox_volume_meter_state.tenant_id=EXCLUDED.tenant_id`, current.ID, current.TenantID, now, rate, string(sizes))
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errors.New("conflicting volume sample identity")
	}
	_, err = tx.ExecContext(ctx, `UPDATE sandbox_volumes SET used_bytes=$3,usage_measured_at=$4,updated_at=NOW()
		WHERE id=$1 AND tenant_id=$2`, current.ID, current.TenantID, sample.UsedBytes, now)
	if err != nil {
		return err
	}
	return tx.Commit()
}
