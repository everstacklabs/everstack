package buckets

import (
	"context"
	"errors"
	"math"
	"strconv"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/storage"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestSharedQuota(t *testing.T) {
	f := newFixture(t)
	_, p := f.setup(t, "one")
	ctx := login(t.Context(), p, "owner", "free")
	limit, err := planBytes(ctx, p.Tenant, "org")
	require.NoError(t, err)
	require.Positive(t, limit)
	// Make a real ordinary Storage reservation first. It consumes plan
	// quota without taking a single Hosting slot.
	ordinary := storage.NewPostgresUploadLifecycle(f.db)
	initiate := func(n int64) error {
		id := uuid.NewString()
		_, _, err := ordinary.Initiate(ctx, storage.InitiateUploadParams{
			TenantID: p.Tenant, ObjectID: id, Key: id, Filename: id, ExpectedSizeBytes: n,
			IdempotencyKey: id, RequestFingerprint: id, QuotaBytes: limit,
		})
		return err
	}
	require.NoError(t, initiate(limit-3))
	_, err = f.Put(ctx, p, input("excess", "abcd"))
	require.ErrorIs(t, err, ErrQuota)
	require.Empty(t, f.blob.calls)
	file := f.put(t, ctx, p, "ok", "abc")
	hosting := [4]int64{3, 1, 0, 0}
	f.checkUsage(t, p, hosting, hosting, [4]int64{3, 1, limit - 3, 1})
	var quota *storage.QuotaExceededError
	require.ErrorAs(t, initiate(1), &quota)
	require.EqualValues(t, 3, quota.CommittedBytes)
	require.Equal(t, limit-3, quota.ReservedBytes)
	_, err = f.Delete(ctx, p, file.ID, file.ID)
	require.NoError(t, err)
	f.checkUsage(t, p, [4]int64{}, [4]int64{}, [4]int64{0, 0, limit - 3, 1})
	require.NoError(t, initiate(3))
	// Explicitly unlimited is still subject to the independent rollout
	// cap, which excludes even a large committed ordinary Storage baseline.
	f.db.MustExec(`UPDATE object_storage_usage SET total_bytes=$2,object_count=12345 WHERE tenant_id=$1`,
		p.Tenant, MaxInstanceBytes+10)
	unlimited := login(t.Context(), p, "owner", "enterprise")
	cap, err := planBytes(unlimited, p.Tenant, "org")
	require.NoError(t, err)
	require.EqualValues(t, -1, cap)
	f.put(t, unlimited, p, "other", "xyz")
	f.checkUsage(t, p, hosting, hosting, [4]int64{MaxInstanceBytes + 13, 12346, limit, 2})
	var count int
	require.NoError(t, f.db.Get(&count, `SELECT count(*) FROM object_storage_objects WHERE tenant_id=$1`, p.Tenant))
	require.Zero(t, count)
}

func TestConcurrentFinalSlot(t *testing.T) {
	for _, test := range []string{"bucket", "instance", "bytes", "plan", "key"} {
		t.Run(test, func(t *testing.T) {
			f := newFixture(t)
			ctx, p := f.setup(t, "one")
			q := f.createBucket(t, p, "second")
			base, ordinary := [4]int64{}, [4]int64{}
			content := ""
			expected := ErrQuota
			switch test {
			case "bucket":
				f.maxBucketObjects = 1
				q = p
			case "instance":
				base[1] = MaxInstanceObjects - 1
			case "bytes":
				content = "x"
				base[0] = MaxInstanceBytes - 1
			case "plan":
				ctx = login(t.Context(), p, "owner", "free")
				n, err := planBytes(ctx, p.Tenant, "org")
				require.NoError(t, err)
				content = "x"
				ordinary[0] = n - 1
			case "key":
				q = p
				expected = ErrConflict
			}
			f.db.MustExec(`INSERT INTO hosting_bucket_usage (tenant_id,bytes,objects) VALUES ($1,$2,$3)`, p.Tenant, base[0], base[1])
			f.db.MustExec(`INSERT INTO object_storage_usage (tenant_id,total_bytes,object_count) VALUES ($1,$2,$3)`,
				p.Tenant, base[0]+ordinary[0], base[1])
			// Hold the winner in provider I/O. The other worker must see the
			// reservation even across different buckets.
			started := make(chan struct{}, 2)
			resume := make(chan struct{})
			f.blob.beforePut = func(string) error {
				started <- struct{}{}
				select {
				case <-resume:
					return nil
				case <-time.After(15 * time.Second):
					return context.DeadlineExceeded
				}
			}
			done := make(chan error, 2)
			for i, scope := range []Scope{p, q} {
				key := "key-" + strconv.Itoa(i)
				if test == "key" {
					key = "same"
				}
				go func() {
					out, err := f.Put(ctx, scope, input(key, content))
					if out.Pending {
						err = errors.New("unexpected pending")
					}
					done <- err
				}()
			}
			select {
			case <-started:
			case <-time.After(10 * time.Second):
				t.Fatal("upload was not admitted")
			}
			select {
			case err := <-done:
				require.ErrorIs(t, err, expected)
			case <-started:
				t.Fatal("both uploads reached the provider")
			case <-time.After(10 * time.Second):
				t.Fatal("bucket lock held across provider I/O")
			}
			close(resume)
			require.NoError(t, <-done)
			var count int
			require.NoError(t, f.db.Get(&count, `SELECT count(*) FROM hosting_bucket_objects WHERE tenant_id=$1`, p.Tenant))
			require.Equal(t, 1, count)
			var committed, objects, reserved, pending int64
			require.NoError(t, f.db.QueryRow(`SELECT bytes,objects,reserved_bytes,reserved_objects
 FROM hosting_bucket_usage WHERE tenant_id=$1`, p.Tenant).Scan(&committed, &objects, &reserved, &pending))
			require.Equal(t, base[0]+int64(len(content)), committed)
			require.Equal(t, base[1]+1, objects)
			require.Zero(t, reserved)
			require.Zero(t, pending)
			require.Len(t, f.blob.data, 1)
		})
	}
}

func TestLedgerScopeAndDrift(t *testing.T) {
	f := newFixture(t)
	ctx, p := f.setup(t, "one")
	// pgscratch uses a superuser. A CHECK exercises the tenant GUC even
	// when that role would otherwise bypass an enabled RLS policy.
	f.db.MustExec(`ALTER TABLE object_storage_usage ADD CHECK
 (current_setting('app.current_tenant',true) IS NOT DISTINCT FROM tenant_id::text)`)
	file := f.put(t, ctx, p, "first", "abc")
	f.db.MustExec(`DELETE FROM hosting_bucket_usage WHERE tenant_id=$1`, p.Tenant)
	// An empty sibling cannot reinitialize the missing instance ledger
	// while usage is still charged to the first bucket.
	other := f.createBucket(t, p, "other")
	_, err := f.Put(ctx, other, input("sibling", "x"))
	require.ErrorIs(t, err, ErrUnavailable)
	require.Len(t, f.blob.calls, 2)
	pending, err := f.Delete(ctx, p, file.ID, file.ID)
	require.NoError(t, err)
	require.True(t, pending)
	require.Empty(t, f.blob.data)
	var total int64
	require.NoError(t, f.db.Get(&total, `SELECT total_bytes FROM object_storage_usage WHERE tenant_id=$1`, p.Tenant))
	require.EqualValues(t, 3, total)
	f.db.MustExec(`INSERT INTO hosting_bucket_usage (tenant_id,bytes,objects) VALUES ($1,3,1)`, p.Tenant)
	f.due(p, file.ID)
	report, err := f.Reconcile(t.Context(), p.Tenant, 1)
	require.NoError(t, err)
	require.Equal(t, 1, report.Completed)
	f.equalUsage(t, p, [4]int64{})
}

func TestUploadAdmission(t *testing.T) {
	s := &Store{traffic: make(map[string]*traffic)}
	var active []func()
	defer func() {
		for _, release := range active {
			release()
		}
	}()
	for _, tenant := range []string{"one", "two"} {
		for range maxInstanceTransfers {
			release, err := s.admit(tenant, true)
			require.NoError(t, err)
			active = append(active, release)
		}
		_, err := s.admit(tenant, true)
		require.ErrorIs(t, err, ErrThrottled)
	}
	// Two busy instances leave room for a third.
	for range maxUploads - 2*maxInstanceTransfers {
		release, err := s.admit("three", true)
		require.NoError(t, err)
		active = append(active, release)
	}
	second := &Store{traffic: make(map[string]*traffic)}
	_, err := second.admit("four", true)
	require.ErrorIs(t, err, ErrThrottled)
	active[0]()
	active = active[1:]
	release, err := second.admit("four", true)
	require.NoError(t, err)
	release()
	require.False(t, fits(math.MaxInt64-5, 6, 1, math.MaxInt64))
	require.True(t, fits(math.MaxInt64-5, 4, 1, math.MaxInt64))
}
