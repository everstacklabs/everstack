package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/storageauth"
	"github.com/everstacklabs/everstack/pkg/tenant"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

// Use the real Storage schema. The additional bytes in the shared row are
// deliberately absent from the Storage registry, just like bucket usage.
type quotaFixture struct {
	db *sqlx.DB
	*PostgresUploadLifecycle
	ctx        context.Context
	id, config string
	cap        int64
}

func newQuotaFixture(t testing.TB) *quotaFixture {
	t.Helper()
	db := pgscratch.New(t, "shared_storage")
	pgscratch.MustExec(t, db, "CREATE SCHEMA everstack")
	for _, migration := range []string{
		"object_storage_init_20260226001900",
		"rls_tenant_isolation_20260507141542",
		"object_storage_rls_policies_20260807230000",
		"storage_upload_lifecycle_20260811100000",
	} {
		data, err := os.ReadFile(filepath.Join("../database/migrations/sql/postgres", migration, "up.sql"))
		require.NoError(t, err)
		pgscratch.MustExec(t, db, string(data))
	}
	// Only the first-use drift check reads these bucket projections. The
	// engine migration and writes are tested separately at integration.
	pgscratch.MustExec(t, db,
		`CREATE TABLE hosting_bucket_usage (tenant_id text, bytes bigint, objects bigint, reserved_bytes bigint, reserved_objects bigint)`,
		`CREATE TABLE hosting_buckets (LIKE hosting_bucket_usage)`)
	f := &quotaFixture{db: db, PostgresUploadLifecycle: NewPostgresUploadLifecycle(db), id: uuid.NewString(), config: uuid.NewString()}
	f.ctx = storageauth.WithSystemPrincipal(t.Context(), f.id)
	db.MustExec(`INSERT INTO object_storage_configs (id,tenant_id,provider,bucket) VALUES ($1,$2,'s3','test')`, f.config, f.id)
	remove, err := RegisterManagedQuota(db, ManagedQuotaConfig{
		ManagedGateway: true, Instances: []string{f.id},
		Lookup: func(_ context.Context, id string) (*tenant.Config, error) { return managedConfig(id, "free"), nil },
	})
	require.NoError(t, err)
	t.Cleanup(remove)
	f.cap, err = f.QuotaBytes(f.ctx, f.id, -1)
	require.NoError(t, err)
	require.Positive(t, f.cap)
	return f
}

func (f *quotaFixture) seed(committed, reserved int64) {
	f.db.MustExec(`INSERT INTO object_storage_usage(tenant_id,total_bytes,object_count,reserved_bytes,reserved_object_count)
		VALUES ($1,$2,1,$3,1)`, f.id, committed, reserved)
}

func (f *quotaFixture) check(t testing.TB, committed, objects, reserved, pending int64) {
	t.Helper()
	usage, err := NewQuotaEnforcer(f.db).GetUsage(f.ctx, f.id)
	require.NoError(t, err)
	require.Equal(t, &Usage{f.id, committed, objects, reserved, pending}, usage)
}

func (f *quotaFixture) params(n int64) InitiateUploadParams {
	id := uuid.NewString()
	return InitiateUploadParams{
		TenantID: f.id, ConfigID: f.config, ObjectID: id, Key: "pending/" + id, Filename: "same.txt",
		ExpectedSizeBytes: n, QuotaBytes: -1, IdempotencyKey: id, RequestFingerprint: "upload:" + id,
	}
}

func (f *quotaFixture) imported(n int64) ImportReadyUploadParams {
	id := uuid.NewString()
	return ImportReadyUploadParams{
		TenantID: f.id, ConfigID: f.config, ObjectID: id, Key: "imported/" + id, Filename: "same.txt",
		SizeBytes: n, IdempotencyKey: "import:" + id,
	}
}

func (f *quotaFixture) checkFull(t testing.TB) {
	t.Helper()
	var exceeded *QuotaExceededError
	_, _, err := f.Initiate(f.ctx, f.params(1))
	require.ErrorAs(t, err, &exceeded)
	require.Equal(t, f.cap, exceeded.LimitBytes)
	_, _, err = f.ImportReady(f.ctx, f.imported(1))
	require.ErrorAs(t, err, &exceeded)
	require.ErrorAs(t, NewQuotaEnforcer(f.db).CheckQuota(f.ctx, f.id, 1, -1), &exceeded)
}

func TestManagedQuotaConcurrentFinalByte(t *testing.T) {
	f := newQuotaFixture(t)
	f.seed(f.cap-5, 4)
	// A real row lock holds both ordinary admission types while they compete
	// for the final byte. No serializable failures count as quota refusals.
	lock := f.db.MustBegin()
	defer lock.Rollback()
	lock.MustExec(`SELECT 1 FROM object_storage_usage WHERE tenant_id=$1 FOR UPDATE`, f.id)
	const workers = 10
	done := make(chan error, workers)
	for i := range workers {
		go func() {
			var err error
			if i%2 == 0 {
				_, _, err = f.Initiate(f.ctx, f.params(1))
			} else {
				_, _, err = f.ImportReady(f.ctx, f.imported(1))
			}
			done <- err
		}()
	}
	// Observe the actual waiters in this disposable database. Merely
	// starting all goroutines would not prove they contended on the row.
	require.Eventually(t, func() bool {
		var blocked int
		err := f.db.Get(&blocked, `SELECT count(*) FROM pg_stat_activity WHERE datname=current_database()
			AND wait_event_type='Lock' AND query LIKE '%object_storage_usage%'`)
		return err == nil && blocked == workers
	}, 3*time.Second, 10*time.Millisecond)
	require.NoError(t, lock.Commit())
	var won int
	for range workers {
		err := <-done
		if err == nil {
			won++
		} else {
			var exceeded *QuotaExceededError
			require.ErrorAs(t, err, &exceeded)
			require.Equal(t, f.cap, exceeded.CommittedBytes+exceeded.ReservedBytes)
		}
	}
	require.Equal(t, 1, won)
	var count int
	require.NoError(t, f.db.Get(&count, `SELECT count(*) FROM object_storage_uploads WHERE tenant_id=$1`, f.id))
	require.Equal(t, 1, count)
	f.checkFull(t)
}

func TestManagedQuotaPresignRetry(t *testing.T) {
	f := newQuotaFixture(t)
	f.seed(f.cap-7, 2)
	p := f.params(5)
	row, created, err := f.Initiate(f.ctx, p)
	require.NoError(t, err)
	require.True(t, created)
	f.checkFull(t)
	p.QuotaBytes = 1
	_, _, err = f.Initiate(f.ctx, p)
	var quota *QuotaExceededError
	require.ErrorAs(t, err, &quota)
	require.EqualValues(t, 1, quota.LimitBytes)
	_, _, err = f.FailInitiation(f.ctx, f.id, row.ObjectID, "presign_failed", time.Now())
	require.NoError(t, err)
	f.check(t, f.cap-7, 1, 2, 1)
	f.db.MustExec(`UPDATE object_storage_usage SET reserved_bytes=3 WHERE tenant_id=$1`, f.id)
	p.QuotaBytes = -1
	_, _, err = f.Initiate(f.ctx, p)
	require.ErrorAs(t, err, &quota)
	f.check(t, f.cap-7, 1, 3, 1)
	f.db.MustExec(`UPDATE object_storage_usage SET reserved_bytes=2 WHERE tenant_id=$1`, f.id)
	// Two retries must only reactivate one reservation.
	type result struct {
		row     *Upload
		created bool
		err     error
	}
	done := make(chan result, 2)
	for range 2 {
		go func() {
			r, c, e := f.Initiate(f.ctx, p)
			done <- result{r, c, e}
		}()
	}
	a, b := <-done, <-done
	require.NoError(t, a.err)
	require.NoError(t, b.err)
	require.Equal(t, row.ObjectID, a.row.ObjectID)
	require.Equal(t, row.ObjectID, b.row.ObjectID)
	require.NotEqual(t, a.created, b.created)
	f.check(t, f.cap-7, 1, 7, 2)
}

func TestManagedQuotaQuarantineAndRelease(t *testing.T) {
	f := newQuotaFixture(t)
	f.seed(f.cap-9, 4)
	f.db.MustExec(`ALTER TABLE object_storage_usage ADD CHECK (current_setting('app.current_tenant', true) IS NOT DISTINCT FROM tenant_id::text) NOT VALID`)
	now := time.Now().UTC()
	p := f.params(5)
	_, _, err := f.Initiate(f.ctx, p)
	require.NoError(t, err)
	v, _, err := f.BeginVerification(f.ctx, f.id, p.ObjectID, now, time.Minute)
	require.NoError(t, err)
	_, _, err = f.CommitVerifiedUpload(f.ctx, f.id, p.ObjectID, v.AttemptCount, VerifiedUpload{SizeBytes: 6, ChecksumSHA256: NewSHA256Checksum([]byte("longer")).Value})
	require.ErrorIs(t, err, ErrInvalidUploadState)
	failed, err := f.FailVerification(f.ctx, f.id, p.ObjectID, v.AttemptCount, VerificationFailure{State: UploadStateQuarantined, Code: "size_mismatch", ActualSize: 6})
	require.NoError(t, err)
	require.Equal(t, ReservationStateReserved, failed.ReservationState)
	f.check(t, f.cap-9, 1, 9, 2)
	f.checkFull(t)
	_, _, err = f.BeginDeletion(storageauth.WithSystemPrincipal(t.Context(), uuid.NewString()), f.id, p.ObjectID, now)
	require.ErrorIs(t, err, storageauth.ErrPermissionDenied)
	_, _, err = f.BeginDeletion(f.ctx, f.id, p.ObjectID, now)
	require.NoError(t, err)
	_, err = f.FailDeletion(f.ctx, f.id, p.ObjectID, "provider_delete_failed", now.Add(time.Minute), now)
	require.NoError(t, err)
	f.checkFull(t)
	_, _, err = f.BeginDeletion(f.ctx, f.id, p.ObjectID, now.Add(time.Hour))
	require.NoError(t, err)
	for _, replay := range []bool{false, true} {
		_, already, err := f.CompleteDeletion(f.ctx, f.id, p.ObjectID, now.Add(time.Hour))
		require.NoError(t, err)
		require.Equal(t, replay, already)
		f.check(t, f.cap-9, 1, 4, 1)
	}
	_, _, err = f.Initiate(f.ctx, f.params(5))
	require.NoError(t, err)
	f.checkFull(t)
}

func TestManagedQuotaSyncReplacement(t *testing.T) {
	f := newQuotaFixture(t)
	f.seed(f.cap-11, 4)
	first := f.imported(7)
	first.Key = strings.Repeat("a/", 200) + "sample.txt"
	_, created, err := f.ImportReady(f.ctx, first)
	require.NoError(t, err)
	require.True(t, created)
	repeat := f.imported(7)
	repeat.Key = first.Key
	row, created, err := f.ImportReady(f.ctx, repeat)
	require.NoError(t, err)
	require.False(t, created)
	require.Equal(t, first.ObjectID, row.ObjectID)
	f.check(t, f.cap-4, 2, 4, 1)
	f.checkFull(t)
	_, _, err = f.BeginDeletion(f.ctx, f.id, first.ObjectID, time.Now())
	require.NoError(t, err)
	_, _, err = f.CompleteDeletion(f.ctx, f.id, first.ObjectID, time.Now())
	require.NoError(t, err)
	f.check(t, f.cap-11, 1, 4, 1)
	replacement := f.imported(6)
	replacement.Key = first.Key
	_, created, err = f.ImportReady(f.ctx, replacement)
	require.NoError(t, err)
	require.True(t, created)
	_, already, err := f.CompleteDeletion(f.ctx, f.id, first.ObjectID, time.Now())
	require.NoError(t, err)
	require.True(t, already)
	f.check(t, f.cap-5, 2, 4, 1)
	var live []string
	require.NoError(t, f.db.Select(&live, `SELECT id FROM object_storage_objects WHERE tenant_id=$1 AND deleted_at IS NULL`, f.id))
	require.Equal(t, []string{replacement.ObjectID}, live)
	_, _, err = f.Initiate(f.ctx, f.params(1))
	require.NoError(t, err)
	f.checkFull(t)
}

func TestManagedQuotaUsageDriftAndRestoredCharge(t *testing.T) {
	f := newQuotaFixture(t)
	p := f.params(5)
	_, _, err := f.Initiate(f.ctx, p)
	require.NoError(t, err)
	v, _, err := f.BeginVerification(f.ctx, f.id, p.ObjectID, time.Now(), time.Minute)
	require.NoError(t, err)
	verified := VerifiedUpload{SizeBytes: 5, ChecksumSHA256: NewSHA256Checksum([]byte("hello")).Value}
	for _, replay := range []bool{false, true} {
		_, already, err := f.CommitVerifiedUpload(f.ctx, f.id, p.ObjectID, v.AttemptCount, verified)
		require.NoError(t, err)
		require.Equal(t, replay, already)
		f.check(t, 5, 1, 0, 0)
	}
	_, _, err = f.BeginDeletion(f.ctx, f.id, p.ObjectID, time.Now())
	require.NoError(t, err)
	f.db.MustExec(`UPDATE object_storage_usage SET total_bytes=4 WHERE tenant_id=$1`, f.id)
	_, _, err = f.CompleteDeletion(f.ctx, f.id, p.ObjectID, time.Now())
	require.Error(t, err)
	f.check(t, 4, 1, 0, 0)
	row, _, err := f.GetStatus(f.ctx, f.id, p.ObjectID)
	require.NoError(t, err)
	require.Equal(t, UploadStateDeleting, row.State)
	f.db.MustExec(`UPDATE object_storage_usage SET total_bytes=5 WHERE tenant_id=$1`, f.id)
	_, _, err = f.CompleteDeletion(f.ctx, f.id, p.ObjectID, time.Now())
	require.NoError(t, err)
	f.check(t, 0, 0, 0, 0)
	_, _, err = f.Initiate(f.ctx, f.params(f.cap))
	require.NoError(t, err)
	f.checkFull(t)
}

func TestManagedQuotaUnlistedAndLowerLimits(t *testing.T) {
	f := newQuotaFixture(t)
	p := f.params(f.cap + 1)
	p.TenantID = uuid.NewString()
	_, created, err := f.Initiate(storageauth.WithSystemPrincipal(t.Context(), p.TenantID), p)
	require.NoError(t, err)
	require.True(t, created)
	p = f.params(2)
	p.QuotaBytes = 1
	_, _, err = f.Initiate(f.ctx, p)
	var quota *QuotaExceededError
	require.ErrorAs(t, err, &quota)
	require.EqualValues(t, 1, quota.LimitBytes)
	i := f.imported(2)
	i.QuotaBytes = &p.QuotaBytes
	_, _, err = f.ImportReady(f.ctx, i)
	require.ErrorAs(t, err, &quota)
	_, _, err = f.Initiate(storageauth.WithSystemPrincipal(t.Context(), uuid.NewString()), f.params(1))
	require.ErrorIs(t, err, storageauth.ErrPermissionDenied)
	ctx, cancel := context.WithTimeout(f.ctx, 25*time.Millisecond)
	defer cancel()
	lock := f.db.MustBegin()
	defer lock.Rollback()
	lock.MustExec(`LOCK TABLE object_storage_usage IN ACCESS EXCLUSIVE MODE`)
	_, _, err = f.Initiate(ctx, f.params(1))
	require.Error(t, err)
	require.True(t, errors.Is(ctx.Err(), context.DeadlineExceeded))
	require.NoError(t, lock.Rollback())
	f.check(t, 0, 0, 0, 0)
}

func TestManagedQuotaMissingAggregateDoesNotResetOrdinaryUsage(t *testing.T) {
	f := newQuotaFixture(t)
	p := f.params(3)
	_, _, err := f.Initiate(f.ctx, p)
	require.NoError(t, err)
	f.db.MustExec(`DELETE FROM object_storage_usage WHERE tenant_id=$1`, f.id)
	require.ErrorIs(t, NewQuotaEnforcer(f.db).CheckQuota(f.ctx, f.id, 1, -1), ErrQuotaUnavailable)
	_, _, err = f.Initiate(f.ctx, f.params(1))
	require.ErrorIs(t, err, ErrQuotaUnavailable)
	_, _, err = f.ImportReady(f.ctx, f.imported(1))
	require.ErrorIs(t, err, ErrQuotaUnavailable)
	var rows int
	require.NoError(t, f.db.Get(&rows, `SELECT count(*) FROM object_storage_usage WHERE tenant_id=$1`, f.id))
	require.Zero(t, rows)
	f.db.MustExec(`INSERT INTO object_storage_usage(tenant_id,reserved_bytes,reserved_object_count) VALUES ($1,3,1)`, f.id)
	_, _, err = f.Initiate(f.ctx, f.params(f.cap-3))
	require.NoError(t, err)
	f.checkFull(t)
}

func TestManagedQuotaMissingAggregateWithBucketOnlyUsage(t *testing.T) {
	f := newQuotaFixture(t)
	f.db.MustExec(`INSERT INTO hosting_bucket_usage VALUES ($1,0,0,0,1),($2,2,1,0,0)`, f.id, uuid.NewString())
	_, _, err := f.Initiate(f.ctx, f.params(1))
	require.ErrorIs(t, err, ErrQuotaUnavailable)
	f.db.MustExec(`DELETE FROM hosting_bucket_usage WHERE tenant_id=$1`, f.id)
	f.db.MustExec(`INSERT INTO hosting_buckets VALUES ($1,1,1,0,0)`, f.id)
	_, _, err = f.ImportReady(f.ctx, f.imported(1))
	require.ErrorIs(t, err, ErrQuotaUnavailable)
	f.db.MustExec(`DELETE FROM hosting_buckets WHERE tenant_id=$1`, f.id)
	_, _, err = f.Initiate(f.ctx, f.params(f.cap))
	require.NoError(t, err)
	f.checkFull(t)
}
