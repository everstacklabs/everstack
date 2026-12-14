package v1

import (
	"context"
	"errors"
	"math"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
	sandboxcp "github.com/everstacklabs/everstack/internal/sandbox/controlplane"
	"github.com/everstacklabs/everstack/internal/sandbox/volstore"
	"github.com/everstacklabs/everstack/internal/storage"
	"github.com/stretchr/testify/require"
)

type volumeObjects struct {
	storage.ObjectStore
	list []storage.BucketObject
	err  error
}

func (o *volumeObjects) List(_ context.Context, bucket, prefix string) ([]storage.BucketObject, error) {
	if bucket != volstore.BucketName("tenant-a") || prefix != volumeObjectPrefix("volume-a") {
		return nil, errors.New("wrong volume scope")
	}
	return o.list, o.err
}

func (o *volumeObjects) Delete(_ context.Context, bucket, key string) error {
	if len(o.list) != 1 || o.list[0].Key != key || bucket != volstore.BucketName("tenant-a") {
		return errors.New("invalid purge")
	}
	o.list = nil
	return nil
}

type volumeFixture struct {
	t *testing.T
	*volumeRepo
	*VolumeUsageMeter
	objects *volumeObjects
	start   time.Time
	rate    float64
}

func newVolumeFixture(t *testing.T) *volumeFixture {
	t.Helper()
	db := pgscratch.New(t, "volume_cost")
	for _, migration := range []string{"sandbox_volumes_20260529030354", "sandbox_volume_usage_20260530161710", "billing_usage_records_20260226223000", "sandbox_volume_meter_state_20261214023500"} {
		up, err := os.ReadFile("../../../../database/migrations/sql/postgres/" + migration + "/up.sql")
		require.NoError(t, err)
		pgscratch.MustExec(t, db, string(up))
	}
	f := &volumeFixture{t: t, volumeRepo: &volumeRepo{db}, objects: &volumeObjects{}, start: time.Now().UTC().Truncate(time.Hour).Add(-24 * time.Hour), rate: 0.01}
	_, err := db.Exec(`INSERT INTO sandbox_volumes(id,tenant_id,name,created_at) VALUES ('volume-a','tenant-a','test',$1)`, f.start)
	require.NoError(t, err)
	f.VolumeUsageMeter = NewVolumeUsageMeter(db, f.objects, "configured", func(context.Context, string) float64 { return f.rate })
	return f
}
func (f *volumeFixture) getVolume() *Volume {
	v, err := f.volumeRepo.get("tenant-a", "volume-a")
	require.NoError(f.t, err)
	require.NotNil(f.t, v)
	return v
}
func (f *volumeFixture) sample(end time.Time) {
	f.t.Helper()
	f.meterVolume(f.t.Context(), f.volumeRepo, f.getVolume(), end)
}
func (f *volumeFixture) timeCost() (float64, float64, int) {
	var units, cost float64
	var records int
	require.NoError(f.t, f.volumeRepo.db.QueryRow(`SELECT coalesce(sum(quantity),0),coalesce(sum(cost_usd),0),count(*) FROM billing_usage_records WHERE tenant_id='tenant-a' AND resource_id='volume-a'`).Scan(&units, &cost, &records))
	return units, cost, records
}
func TestPGVolumeMeterUsesByteTimeAndBoundaries(t *testing.T) {
	f := newVolumeFixture(t)
	hour := f.start.Add(time.Hour)
	f.objects.list = []storage.BucketObject{{Key: "volumes/volume-a/private-file", SizeBytes: 1 << 30, LastModified: hour.Add(-time.Second)}}
	f.sample(hour)
	units, cost, n := f.timeCost()
	require.Equal(t, 1, n)
	require.InDelta(t, 1.0/3600, units, 1e-12)
	require.InDelta(t, 0.01/3600, cost, 1e-12)
	require.True(t, f.getVolume().UsageMeasuredAt.Time.Equal(hour))
	f.rate = 0.02
	f.objects.list[0].SizeBytes = 3 << 30
	f.objects.list[0].LastModified = hour.Add(45 * time.Minute)
	f.sample(hour.Add(time.Hour))
	newUnits, newCost, _ := f.timeCost()
	require.InDelta(t, 1.5, newUnits-units, 1e-12, "old 1 GiB for 45 minutes, then new 3 GiB for 15")
	require.InDelta(t, 0.015, newCost-cost, 1e-12, "pin the rate at the opening observation")
	f.objects.list = nil
	f.sample(hour.Add(2 * time.Hour))
	units, cost, n = f.timeCost()
	require.Equal(t, 3, n)
	require.InDelta(t, 1.5, units-newUnits, 1e-12)
	require.InDelta(t, 0.03, cost-newCost, 1e-12)
	var status, metadata string
	require.NoError(t, f.volumeRepo.db.QueryRow(`SELECT status,metadata::text FROM billing_usage_records ORDER BY period_end DESC LIMIT 1`).Scan(&status, &metadata))
	require.Equal(t, "estimated", status)
	require.Contains(t, metadata, `"unobserved_changes": 1`)
	require.NotContains(t, metadata, "private-file")
	require.Zero(t, f.getVolume().UsedBytes)
}

func TestPGVolumeMeterRollsBackWatermarkAndRejectsStaleWriter(t *testing.T) {
	f := newVolumeFixture(t)
	ctx := t.Context()
	original := f.getVolume()
	f.objects.list = []storage.BucketObject{{Key: "volumes/volume-a/data", SizeBytes: 1 << 30, LastModified: f.start}}
	pgscratch.MustExec(t, f.volumeRepo.db, "ALTER TABLE billing_usage_records ADD CONSTRAINT fail_record CHECK (quantity=0)")
	hour := f.start.Add(time.Hour)
	f.sample(hour)
	require.False(t, f.getVolume().UsageMeasuredAt.Valid, "failed insert lost the window")
	require.Zero(t, f.getVolume().UsedBytes)
	pgscratch.MustExec(t, f.volumeRepo.db, "ALTER TABLE billing_usage_records DROP CONSTRAINT fail_record")
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() { defer wg.Done(); f.meterVolume(ctx, f.volumeRepo, original, hour) }()
	}
	wg.Wait()
	units, cost, n := f.timeCost()
	require.Equal(t, 1, n)
	require.Equal(t, 1.0, units)
	require.Equal(t, 0.01, cost)
	f.objects.list = nil
	f.meterVolume(ctx, f.volumeRepo, original, hour.Add(-time.Second))
	// Another replica can finish listing later with an older inventory.
	f.meterVolume(ctx, f.volumeRepo, original, hour.Add(time.Second))
	require.EqualValues(t, 1<<30, f.getVolume().UsedBytes)
	f.objects.err = errors.New("listing failed")
	f.sample(hour.Add(time.Hour))
	require.True(t, f.getVolume().UsageMeasuredAt.Time.Equal(hour))
}

func TestPGVolumeInvalidObservationNeverErasesGoodMeasurement(t *testing.T) {
	f := newVolumeFixture(t)
	end := f.start.Add(time.Hour)
	f.objects.list = []storage.BucketObject{{Key: "volumes/volume-a/data", SizeBytes: 1 << 30, LastModified: f.start}}
	f.sample(end)
	object := f.objects.list[0]
	for _, list := range [][]storage.BucketObject{
		{{Key: "volumes/other/data", SizeBytes: 1}},
		{object, object},
		{{Key: object.Key, SizeBytes: -1}},
		{{Key: object.Key, SizeBytes: math.MaxInt64}, {Key: object.Key + "2", SizeBytes: 1}},
	} {
		f.objects.list = list
		f.sample(end.Add(time.Minute))
		require.True(t, f.getVolume().UsageMeasuredAt.Time.Equal(end))
	}
	f.objects.list = []storage.BucketObject{object}
	for _, bad := range []float64{math.Inf(1), math.NaN(), -1} {
		f.rate = bad
		f.sample(end.Add(time.Hour))
		require.True(t, f.getVolume().UsageMeasuredAt.Time.Equal(end))
	}
}

func TestPGVolumeDeletionClosesFinalUnbilledIntervalBeforePurge(t *testing.T) {
	f := newVolumeFixture(t)
	ctx := t.Context()
	f.objects.list = []storage.BucketObject{{Key: "volumes/volume-a/a", SizeBytes: 1 << 30, LastModified: f.start}}
	f.rate = 0
	volumeService := sandboxcp.NewVolumeService(volumeControlPlaneRepo{repo: f.volumeRepo, meter: f.VolumeUsageMeter}, f.objects)
	remove := func() error {
		return volumeService.DeleteVolume(ctx, sandbox.TenantInstanceScope{TenantID: "tenant-a"}, "volume-a")
	}
	f.objects.err = errors.New("listing unavailable")
	require.Error(t, remove())
	f.objects.err = nil
	pgscratch.MustExec(t, f.volumeRepo.db, "ALTER TABLE billing_usage_records ADD CONSTRAINT fail_record CHECK (quantity=0)")
	require.Error(t, remove())
	require.Len(t, f.objects.list, 1, "objects must survive a failed final measurement")
	require.False(t, f.getVolume().UsageMeasuredAt.Valid)
	pgscratch.MustExec(t, f.volumeRepo.db, "ALTER TABLE billing_usage_records DROP CONSTRAINT fail_record")
	require.NoError(t, remove())
	require.Empty(t, f.objects.list)
	v, err := f.volumeRepo.get("tenant-a", "volume-a")
	require.NoError(t, err)
	require.Nil(t, v)
	units, cost, count := f.timeCost()
	require.Equal(t, 1, count)
	require.Greater(t, units, 0.0)
	require.Zero(t, cost)
	var status string
	require.NoError(t, f.volumeRepo.db.Get(&status, "SELECT status FROM billing_usage_records"))
	require.Equal(t, "unpriced", status)
	var samples int
	require.NoError(t, f.volumeRepo.db.Get(&samples, "SELECT COUNT(*) FROM sandbox_volume_meter_state"))
	require.Zero(t, samples)
}

func TestPGVolumeLegacySampleAndUnobservedChanges(t *testing.T) {
	f := newVolumeFixture(t)
	initial := f.start.Add(time.Hour)
	_, err := f.volumeRepo.db.Exec(`UPDATE sandbox_volumes SET used_bytes=2147483648,usage_measured_at=$1`, initial)
	require.NoError(t, err)
	f.objects.list = []storage.BucketObject{{Key: "volumes/volume-a/unchanged", SizeBytes: 1 << 30, LastModified: f.start}}
	f.sample(initial.Add(time.Hour))
	units, _, _ := f.timeCost()
	require.Equal(t, 1.5, units)
	f.objects.list = append(f.objects.list, storage.BucketObject{Key: "volumes/volume-a/unknown", SizeBytes: 2 << 30})
	f.sample(initial.Add(2 * time.Hour))
	var low, high float64
	var inventory string
	require.NoError(t, f.volumeRepo.db.QueryRow(`SELECT (metadata->>'sample_min_gib_hours')::float8,(metadata->>'sample_max_gib_hours')::float8 FROM billing_usage_records ORDER BY period_end DESC LIMIT 1`).Scan(&low, &high))
	require.Equal(t, 1.0, low)
	require.Equal(t, 3.0, high)
	require.NoError(t, f.volumeRepo.db.Get(&inventory, "SELECT object_sizes::text FROM sandbox_volume_meter_state"))
	require.NotContains(t, inventory, "unchanged")
	require.NotContains(t, inventory, "unknown")
}
