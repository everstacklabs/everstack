package buckets

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/storage"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestAmbiguousUploadRetry(t *testing.T) {
	outage := func(string) error { return errors.New("provider-secret-timeout") }
	for _, stage := range []string{"before-put", "after-put", "wrong-put-key", "wrong-read-key", "corrupt-read", "promotion-rollback"} {
		t.Run(stage, func(t *testing.T) {
			f := newFixture(t)
			ctx, p := f.setup(t, "one")
			switch stage {
			case "before-put":
				f.blob.beforePut = outage
			case "after-put":
				f.blob.afterPut = outage
			case "wrong-put-key":
				f.blob.wrongPutKey = true
			case "wrong-read-key":
				f.blob.afterGet = func(r *storage.ObjectReader) { r.Key = "other" }
			case "corrupt-read":
				f.blob.afterGet = func(r *storage.ObjectReader) { r.Body = io.NopCloser(strings.NewReader("xxx")) }
			case "promotion-rollback":
				f.db.MustExec(`CREATE FUNCTION reject_commit() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN RAISE EXCEPTION 'secret database error'; END; $$;
 CREATE TRIGGER reject_commit BEFORE UPDATE ON object_storage_usage FOR EACH ROW
 WHEN (NEW.total_bytes>OLD.total_bytes) EXECUTE FUNCTION reject_commit()`)
			}
			in := input("private", "abc")
			out, err := f.Put(ctx, p, in)
			var id string
			require.NoError(t, f.db.Get(&id, `SELECT id::text FROM hosting_bucket_objects WHERE tenant_id=$1 AND bucket_id=$2`, p.Tenant, p.Bucket))
			if stage == "promotion-rollback" {
				require.ErrorIs(t, err, ErrUnavailable)
				require.Empty(t, out)
				f.db.MustExec("DROP TRIGGER reject_commit ON object_storage_usage")
			} else {
				require.NoError(t, err)
				require.Equal(t, pending(id), out)
			}
			f.equalUsage(t, p, [4]int64{0, 0, 3, 1})
			require.Empty(t, f.readings)
			page, err := f.List(ctx, p, ListOptions{})
			require.NoError(t, err)
			require.Empty(t, page.Files)
			require.ErrorIs(t, f.Download(ctx, p, id, discard), ErrNotFound)
			report, err := f.Reconcile(t.Context(), p.Tenant, 10)
			require.NoError(t, err)
			require.Empty(t, report)
			wrong := input("private", "xyz")
			wrong.RequestID = in.RequestID
			_, err = f.Put(ctx, p, wrong)
			require.ErrorIs(t, err, ErrConflict)
			f.blob.beforePut = nil
			f.blob.afterPut = nil
			f.blob.afterGet = nil
			f.blob.wrongPutKey = false
			in.Body = strings.NewReader("abc")
			out, err = f.Put(ctx, p, in)
			require.NoError(t, err)
			require.False(t, out.Pending)
			require.Equal(t, id, out.File.ID)
			f.equalUsage(t, p, [4]int64{3, 1, 0, 0})
			require.Len(t, f.readings, 1)
			puts := 0
			for _, c := range f.blob.calls {
				require.True(t, strings.HasSuffix(c.key, "/"+id))
				if c.op == "put" {
					puts++
				}
			}
			if stage == "before-put" {
				require.Equal(t, 2, puts)
			} else {
				require.Equal(t, 1, puts)
			}
		})
	}
}

func TestExpiredUploadAndLateWriter(t *testing.T) {
	f := newFixture(t)
	ctx, p := f.setup(t, "one")
	first := input("photos/name", "old")
	entered, release := make(chan struct{}), make(chan struct{})
	var blocked atomic.Bool
	f.blob.beforePut = func(string) error {
		if blocked.CompareAndSwap(false, true) {
			close(entered)
			select {
			case <-release:
			case <-time.After(15 * time.Second):
				return context.DeadlineExceeded
			}
		}
		return nil
	}
	done := make(chan error, 1)
	go func() { _, err := f.Put(ctx, p, first); done <- err }()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("provider was never reached")
	}
	// An in-flight replay and a name collision take no provider action.
	retry := first
	retry.Body = rejectRead{t}
	out, err := f.Put(ctx, p, retry)
	require.NoError(t, err)
	require.True(t, out.Pending)
	id := out.File.ID
	_, err = f.Put(ctx, p, input(first.Key, "new"))
	require.ErrorIs(t, err, ErrConflict)
	f.equalUsage(t, p, [4]int64{0, 0, 3, 1})
	tx := f.db.MustBegin()
	_, _, err = f.RemoveTx(ctx, tx, p, Removal{Revision: 2, Confirm: "Photos"})
	require.ErrorIs(t, err, ErrPending)
	require.NoError(t, tx.Rollback())
	f.due(p, id)
	report, err := f.Reconcile(ctx, "other", 1)
	require.NoError(t, err)
	require.Empty(t, report)
	report, err = f.Reconcile(ctx, p.Tenant, 1)
	require.NoError(t, err)
	require.Equal(t, 1, report.Completed)
	f.equalUsage(t, p, [4]int64{})
	replacement := f.put(t, ctx, p, first.Key, "newer")
	close(release)
	require.ErrorIs(t, <-done, ErrConflict)
	require.Len(t, f.blob.data, 2)
	f.equalUsage(t, p, [4]int64{5, 1, 0, 0})
	f.due(p, id)
	report, err = f.Reconcile(ctx, p.Tenant, 1)
	require.NoError(t, err)
	require.Equal(t, 1, report.Completed)
	require.Len(t, f.blob.data, 1)
	f.equalUsage(t, p, [4]int64{5, 1, 0, 0})
	require.NoError(t, f.Download(ctx, p, replacement.ID, discard))
	_, err = f.Put(ctx, p, retry)
	require.ErrorIs(t, err, ErrConflict)
}

func TestRetryLimitAndCompetingCleanup(t *testing.T) {
	f := newFixture(t)
	ctx, p := f.setup(t, "one")
	f.blob.beforePut = func(string) error { return context.DeadlineExceeded }
	in := input("x", "abc")
	var id string
	for i := 0; i < maxUploadAttempts+2; i++ {
		out, err := f.Put(ctx, p, in)
		require.NoError(t, err)
		require.True(t, out.Pending)
		if i == 0 {
			id = out.File.ID
		}
		require.Equal(t, id, out.File.ID)
	}
	var puts int
	for _, c := range f.blob.calls {
		if c.op == "put" {
			puts++
		}
	}
	require.Equal(t, maxUploadAttempts, puts)
	f.due(p, id)
	// Lost worker immediately after claiming. A stale finisher must not
	// release the successor's reservation.
	old, ok, err := f.claim(ctx, p, id)
	require.NoError(t, err)
	require.True(t, ok)
	_, ok, err = f.claim(ctx, p, id)
	require.NoError(t, err)
	require.False(t, ok)
	f.due(p, id)
	next, ok, err := f.claim(ctx, p, id)
	require.NoError(t, err)
	require.True(t, ok)
	require.NotEqual(t, old.lease, next.lease)
	require.ErrorIs(t, f.finish(ctx, old), ErrConflict)
	f.equalUsage(t, p, [4]int64{0, 0, 3, 1})
	f.blob.noSuchBucket = true
	require.ErrorIs(t, f.clean(ctx, next), ErrUnavailable)
	f.equalUsage(t, p, [4]int64{0, 0, 3, 1})
	f.blob.noSuchBucket = false
	f.due(p, id)
	type result struct {
		s   Sweep
		err error
	}
	done := make(chan result, 4)
	for range 4 {
		go func() { r, err := f.Reconcile(ctx, p.Tenant, 10); done <- result{r, err} }()
	}
	var completed int
	for range 4 {
		r := <-done
		require.NoError(t, r.err)
		completed += r.s.Completed
	}
	require.Equal(t, 1, completed)
	f.equalUsage(t, p, [4]int64{})
	require.Empty(t, f.readings)
}

func TestDeleteBackoffAndClose(t *testing.T) {
	f := newFixture(t)
	ctx, p := f.setup(t, "one")
	file := f.put(t, ctx, p, "x", "abc")
	remove := func() (bool, error) {
		tx := f.db.MustBegin()
		defer tx.Rollback()
		_, closing, err := f.RemoveTx(ctx, tx, p, Removal{Revision: 2, Confirm: "Photos"})
		if err == nil {
			err = tx.Commit()
		}
		return closing, err
	}
	_, err := remove()
	require.ErrorIs(t, err, ErrNotEmpty)
	f.blob.offline = true
	pending, err := f.Delete(ctx, p, file.ID, file.ID)
	require.NoError(t, err)
	require.True(t, pending)
	_, err = remove()
	require.ErrorIs(t, err, ErrPending)
	report, err := f.Reconcile(ctx, p.Tenant, 10)
	require.NoError(t, err)
	require.Empty(t, report)
	b, err := f.Get(ctx, p)
	require.NoError(t, err)
	require.Zero(t, b.Usage.Objects)
	require.EqualValues(t, 1, b.Usage.PendingObjects)
	require.EqualValues(t, 3, b.Usage.PendingBytes)
	require.ErrorIs(t, f.Download(ctx, p, file.ID, discard), ErrNotFound)
	for i := 0; i < 6; i++ {
		f.due(p, file.ID)
		report, err = f.Reconcile(ctx, p.Tenant, 10)
		require.ErrorIs(t, err, ErrUnavailable)
		require.Equal(t, 1, report.Retrying)
		f.equalUsage(t, p, [4]int64{3, 1, 0, 0})
	}
	require.Equal(t, 1, report.Stuck)
	f.blob.offline = false
	f.blob.loseDelete = true
	f.due(p, file.ID)
	// Provider succeeded, then the ledger update failed. No counters move
	// until a new worker wins and confirms absence again.
	f.db.MustExec(`CREATE FUNCTION reject_release() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN RAISE EXCEPTION 'private failure'; END; $$;
 CREATE TRIGGER reject_release BEFORE UPDATE ON object_storage_usage FOR EACH ROW
 WHEN (NEW.total_bytes<OLD.total_bytes) EXECUTE FUNCTION reject_release()`)
	_, err = f.Reconcile(ctx, p.Tenant, 1)
	require.ErrorIs(t, err, ErrUnavailable)
	require.Empty(t, f.blob.data)
	f.equalUsage(t, p, [4]int64{3, 1, 0, 0})
	f.db.MustExec("DROP TRIGGER reject_release ON object_storage_usage")
	f.due(p, file.ID)
	report, err = f.Reconcile(ctx, p.Tenant, 1)
	require.NoError(t, err)
	require.Equal(t, 1, report.Completed)
	f.equalUsage(t, p, [4]int64{})
	closing, err := remove()
	require.NoError(t, err)
	require.True(t, closing)
	_, err = f.Put(ctx, p, input("more", "x"))
	require.ErrorIs(t, err, ErrPending)
	f.due(p, file.ID)
	report, err = f.Reconcile(ctx, p.Tenant, 1)
	require.NoError(t, err)
	require.Equal(t, 1, report.Completed)
	closing, err = remove()
	require.NoError(t, err)
	require.False(t, closing)
	_, err = f.Get(ctx, p)
	require.ErrorIs(t, err, ErrNotFound)
	var deleted bool
	require.NoError(t, f.db.Get(&deleted, `SELECT deleted_at IS NOT NULL FROM hosting_bucket_creates
 WHERE tenant_id=$1 AND bucket_id=$2`, p.Tenant, p.Bucket))
	require.True(t, deleted)
	require.Len(t, f.readings, 2)
}

func TestWriterScopedReplay(t *testing.T) {
	f := newFixture(t)
	ctx, p := f.setup(t, "one")
	in := input("first", "aaa")
	first, err := f.Put(ctx, p, in)
	require.NoError(t, err)
	q := p
	q.Actor, q.Membership = "bob", "member-bob"
	bob := login(t.Context(), q, "admin", "pro")
	_, err = f.Put(bob, q, in)
	require.ErrorIs(t, err, ErrConflict)
	next := input("second", "bbbb")
	next.RequestID = in.RequestID
	second, err := f.Put(bob, q, next)
	require.NoError(t, err)
	require.NotEqual(t, first.File.ID, second.File.ID)
	_, err = f.Delete(ctx, p, first.File.ID, uuid.NewString())
	require.ErrorIs(t, err, ErrInvalid)
	f.equalUsage(t, p, [4]int64{7, 2, 0, 0})
}
