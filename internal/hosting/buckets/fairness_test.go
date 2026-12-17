package buckets

import (
	"io"
	"testing"

	"github.com/stretchr/testify/require"
)

// One instance with slow readers must not take every download slot on the
// gateway. Other instances keep downloading.
func TestDownloadSlotsAreFairPerInstance(t *testing.T) {
	f := newFixture(t)
	ctxA, a := f.setup(t, "one")
	ctxB, b := f.setup(t, "two")
	fileA := f.put(t, ctxA, a, "a", "aaa")
	fileB := f.put(t, ctxB, b, "b", "bbb")

	entered, release := make(chan struct{}), make(chan struct{})
	block := func(File) (io.Writer, error) {
		entered <- struct{}{}
		<-release
		return io.Discard, nil
	}
	var pending []chan error
	held := 0
	for range cap(downloads) {
		done := make(chan error, 1)
		go func() { done <- f.Download(ctxA, a, fileA.ID, block) }()
		select {
		case <-entered:
			held++
			pending = append(pending, done)
		case err := <-done:
			require.ErrorIs(t, err, ErrThrottled)
		}
	}
	require.Less(t, held, cap(downloads)/2)
	require.NoError(t, f.Download(ctxB, b, fileB.ID, discard))
	close(release)
	for _, done := range pending {
		require.NoError(t, <-done)
	}
}

// Deleted-file records are kept for the replay window and then compacted
// by the worker, so a create and delete loop cannot grow them forever.
func TestDeletedFileRecordsAreCompacted(t *testing.T) {
	f := newFixture(t)
	ctx, p := f.setup(t, "one")
	old := f.put(t, ctx, p, "old", "")
	recent := f.put(t, ctx, p, "recent", "")
	for _, file := range []File{old, recent} {
		_, err := f.Delete(ctx, p, file.ID, file.ID)
		require.NoError(t, err)
	}
	settled := func(id string) bool {
		var ok bool
		require.NoError(t, f.db.Get(&ok, `SELECT EXISTS (SELECT 1 FROM hosting_bucket_objects
 WHERE tenant_id=$1 AND id=$2 AND state='deleted' AND retry_at IS NULL)`, p.Tenant, id))
		return ok
	}
	for range 3 {
		if settled(old.ID) && settled(recent.ID) {
			break
		}
		f.due(p, old.ID)
		f.due(p, recent.ID)
		_, err := f.Reconcile(t.Context(), p.Tenant, 10)
		require.NoError(t, err)
	}
	require.True(t, settled(old.ID))
	require.True(t, settled(recent.ID))
	f.db.MustExec(`UPDATE hosting_bucket_objects SET created_at=now()-interval '8 days', changed_at=now()-interval '8 days'
 WHERE tenant_id=$1 AND id=$2`, p.Tenant, old.ID)
	_, err := f.Reconcile(t.Context(), p.Tenant, 10)
	require.NoError(t, err)
	var ids []string
	require.NoError(t, f.db.Select(&ids, `SELECT id::text FROM hosting_bucket_objects WHERE tenant_id=$1`, p.Tenant))
	require.Equal(t, []string{recent.ID}, ids)
}
