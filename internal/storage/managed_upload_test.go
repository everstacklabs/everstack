package storage

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/storageauth"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// Unused provider operations (including unconditional PUT) must never run.
type quotaProvider struct {
	BlobPlane
	headers                   map[string]string
	sign, put                 func()
	puts, deletes             int
	data                      string
	getErr, putErr, deleteErr error
}

func (b *quotaProvider) PutPresignedURL(context.Context, string, string, string, int64, time.Duration) (string, map[string]string, error) {
	if b.sign != nil {
		b.sign()
	}
	return "https://storage.invalid/put", b.headers, nil
}

func (b *quotaProvider) PutIfAbsent(ctx context.Context, _, key string, body io.Reader, opts PutOptions) (ObjectInfo, error) {
	b.puts++
	if b.put != nil {
		b.put()
	}
	value, err := io.ReadAll(body)
	if _, ok := ctx.Deadline(); !ok || err != nil || opts.ExpectedSize == nil || *opts.ExpectedSize != int64(len(value)) {
		return ObjectInfo{}, errors.New("unbounded or mismatched upload")
	}
	b.data = string(value)
	return ObjectInfo{Key: key, SizeBytes: int64(len(value)), ETag: "test"}, b.putErr
}

func (b *quotaProvider) Delete(context.Context, string, string) error {
	b.deletes++
	return b.deleteErr
}

func (b *quotaProvider) Get(_ context.Context, _, key string) (*ObjectReader, error) {
	if b.getErr != nil {
		return nil, b.getErr
	}
	return &ObjectReader{ObjectInfo: ObjectInfo{Key: key, SizeBytes: int64(len(b.data))}, Body: io.NopCloser(strings.NewReader(b.data))}, nil
}

func TestManagedQuotaDirectWriteAndReplay(t *testing.T) {
	f := newQuotaFixture(t)
	f.seed(f.cap-7, 4)
	b := &quotaProvider{}
	u := NewDirectUploader(b, f.PostgresUploadLifecycle, "test")
	for _, body := range []string{"", "abc"} {
		p := f.params(int64(len(body)))
		for range 2 {
			row, _, err := u.Upload(f.ctx, p, strings.NewReader(body))
			require.NoError(t, err)
			require.Equal(t, UploadStateReady, row.State)
			require.Equal(t, NewSHA256Checksum([]byte(body)).Value, row.ActualChecksumSHA256)
		}
	}
	require.Equal(t, 2, b.puts)
	f.check(t, f.cap-4, 3, 4, 1)
	_, _, err := u.Upload(f.ctx, f.params(1), strings.NewReader("z"))
	var exceeded *QuotaExceededError
	require.ErrorAs(t, err, &exceeded)
	require.Equal(t, 2, b.puts)
}

func TestManagedQuotaPendingDirectPutKeepsCharge(t *testing.T) {
	f := newQuotaFixture(t)
	f.seed(f.cap-5, 2)
	p := f.params(3)
	b := &quotaProvider{putErr: context.DeadlineExceeded}
	u := NewDirectUploader(b, f.PostgresUploadLifecycle, "test")
	b.put = func() {
		_, _, err := u.Upload(f.ctx, p, strings.NewReader("xyz"))
		require.ErrorIs(t, err, ErrUploadBusy)
		_, _, err = f.BeginDeletion(f.ctx, f.id, p.ObjectID, time.Now())
		require.ErrorIs(t, err, ErrUploadBusy)
		f.checkFull(t)
	}
	_, _, err := u.Upload(f.ctx, p, strings.NewReader("abc"))
	require.Error(t, err)
	require.Equal(t, "abc", b.data)
	require.Equal(t, 1, b.puts)
	require.Zero(t, b.deletes)
	f.check(t, f.cap-5, 1, 5, 2)
	later := time.Now().Add(3 * time.Minute)
	row, _, err := f.BeginDeletion(f.ctx, f.id, p.ObjectID, later)
	require.NoError(t, err)
	foreign := storageauth.WithSystemPrincipal(f.ctx, uuid.NewString())
	require.ErrorIs(t, DeleteUploadBytes(foreign, f.db, b, "test", row), storageauth.ErrPermissionDenied)
	require.Zero(t, b.deletes)
	b.deleteErr = context.DeadlineExceeded
	for _, failure := range []error{
		nil, // bytes still readable
		context.DeadlineExceeded,
		NewOperationError("get", ErrorNotFound, false, "", 404),
		NewOperationError("get", ErrorNotFound, false, "NoSuchBucket", 404),
		NewOperationError("get", ErrorNotFound, false, "NoSuchKey", 500),
	} {
		b.getErr = failure
		require.True(t, IsCode(DeleteUploadBytes(f.ctx, f.db, b, "test", row), ErrorUnavailable))
		f.checkFull(t)
	}
	b.getErr = NewOperationError("get", ErrorNotFound, false, "NoSuchKey", 404)
	require.NoError(t, DeleteUploadBytes(f.ctx, f.db, b, "test", row))
	_, _, err = f.CompleteDeletion(f.ctx, f.id, p.ObjectID, later)
	require.NoError(t, err)
	f.check(t, f.cap-5, 1, 2, 1)
	_, _, err = f.Initiate(f.ctx, f.params(3))
	require.NoError(t, err)
}

func TestManagedQuotaSignedCapabilityFencesRefund(t *testing.T) {
	f := newQuotaFixture(t)
	f.seed(f.cap-5, 2)
	row, _, err := f.Initiate(f.ctx, f.params(3))
	require.NoError(t, err)
	b := &quotaProvider{}
	for _, headers := range []map[string]string{nil, {"content-length": "4"}, {"content-length": "", "Content-Length": "3"}} {
		b.headers = headers
		url, _, err := f.PresignReserved(f.ctx, b, "test", row, time.Minute)
		require.ErrorIs(t, err, ErrQuotaUnavailable)
		require.Empty(t, url)
	}
	b.headers = map[string]string{"Content-Length": "3"}
	done := make(chan error, 2)
	for range 2 {
		go func() {
			_, _, err := f.PresignReserved(f.ctx, b, "test", row, time.Minute)
			done <- err
		}()
	}
	for range 2 {
		require.NoError(t, <-done)
	}
	_, history, err := f.GetStatus(f.ctx, f.id, row.ObjectID)
	require.NoError(t, err)
	require.Len(t, history, 2)
	require.Equal(t, signedWriter, history[1].ReasonCode)
	for _, at := range []time.Time{time.Now(), row.ExpiresAt.Add(time.Hour)} {
		_, _, err := f.FailInitiation(f.ctx, f.id, row.ObjectID, "presign_failed", at)
		require.ErrorIs(t, err, ErrUploadBusy)
	}
	f.checkFull(t)
	v, _, err := f.BeginVerification(f.ctx, f.id, row.ObjectID, time.Now(), time.Minute)
	require.NoError(t, err)
	_, _, err = f.CommitVerifiedUpload(f.ctx, f.id, row.ObjectID, v.AttemptCount, VerifiedUpload{SizeBytes: 3, ChecksumSHA256: NewSHA256Checksum([]byte("abc")).Value})
	require.NoError(t, err)
	_, _, err = f.BeginDeletion(f.ctx, f.id, row.ObjectID, time.Now())
	require.ErrorIs(t, err, ErrUploadBusy)
	_, _, err = f.CompleteDeletion(f.ctx, f.id, row.ObjectID, row.ExpiresAt)
	require.ErrorIs(t, err, ErrUploadBusy)
	deleting, _, err := f.GetStatus(f.ctx, f.id, row.ObjectID)
	require.NoError(t, err)
	require.Equal(t, UploadStateDeleting, deleting.State)
	require.True(t, deleting.NextAttemptAt.Time.After(row.ExpiresAt))
	f.check(t, f.cap-2, 2, 2, 1)
	later := deleting.NextAttemptAt.Time
	_, _, err = f.BeginDeletion(f.ctx, f.id, row.ObjectID, later)
	require.NoError(t, err)
	_, _, err = f.CompleteDeletion(f.ctx, f.id, row.ObjectID, later)
	require.NoError(t, err)
	f.check(t, f.cap-5, 1, 2, 1)
}

func TestManagedQuotaConcurrentSignerCannotIssueAfterRefund(t *testing.T) {
	f := newQuotaFixture(t)
	row, _, err := f.Initiate(f.ctx, f.params(1))
	require.NoError(t, err)
	b := &quotaProvider{headers: map[string]string{"Content-Length": "1"}, sign: func() {
		_, _, err := f.FailInitiation(f.ctx, f.id, row.ObjectID, "presign_failed", time.Now())
		require.NoError(t, err)
	}}
	url, _, err := f.PresignReserved(f.ctx, b, "test", row, time.Minute)
	require.ErrorIs(t, err, ErrInvalidUploadState)
	require.Empty(t, url)
	f.check(t, 0, 0, 0, 0)
}
