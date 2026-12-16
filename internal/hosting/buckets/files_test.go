package buckets

import (
	"encoding/base64"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/storage"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestKeyValidation(t *testing.T) {
	for _, key := range []string{"images/Café 断面.png", "100%", "A..B", "x/+?#", strings.Repeat("é", 256)} {
		encoded := base64.RawURLEncoding.EncodeToString([]byte(key))
		got, err := DecodeKey(encoded)
		require.NoError(t, err)
		require.Equal(t, key, got)
	}
	for _, key := range []string{"", "/", "/a", "a/", "a//b", ".", "..", "a/../b", "./x", "a/./b", "\\server",
		"x\\..\\a", "a\x00b", "a\nb", "a\rb", "a\x7fb", "a\u0085b", "abc\xff", "%2f", "a%2Fb", "%5c",
		"%252f", "%2e%2e", "a/%00", strings.Repeat("a", 513), strings.Repeat("é", 257)} {
		_, err := DecodeKey(base64.RawURLEncoding.EncodeToString([]byte(key)))
		require.ErrorIs(t, err, ErrInvalid)
		require.False(t, validKey(key))
	}
	for _, value := range []string{"YQ==", "YR", "YQ\n", "\rYQ", "Y Q", "YQ+", "YQ/", "%20"} {
		_, err := DecodeKey(value)
		require.ErrorIs(t, err, ErrInvalid)
	}
}

func TestKeysetListing(t *testing.T) {
	f := newFixture(t)
	ctx, p := f.setup(t, "one")
	files := map[string]File{}
	for _, key := range []string{"z/receipt", "日本語", "Z", "é", "e\u0301", "a", "a/1"} {
		files[key] = f.put(t, ctx, p, key, key)
	}
	before := len(f.blob.calls)
	after := ""
	var keys []string
	for {
		page, err := f.List(ctx, p, ListOptions{After: after, Limit: 2})
		require.NoError(t, err)
		require.LessOrEqual(t, len(page.Files), 2)
		for _, file := range page.Files {
			keys = append(keys, file.Key)
		}
		if page.Next == "" {
			break
		}
		require.Equal(t, page.Files[1].ID, page.Next)
		after = page.Next
	}
	require.Equal(t, []string{"Z", "a", "a/1", "e\u0301", "z/receipt", "é", "日本語"}, keys)
	page, err := f.List(ctx, p, ListOptions{Key: "a"})
	require.NoError(t, err)
	require.Equal(t, []File{files["a"]}, page.Files)
	_, err = f.List(ctx, p, ListOptions{Key: "a", After: files["Z"].ID})
	require.ErrorIs(t, err, ErrNotFound)
	for _, opt := range []ListOptions{{Limit: -1}, {Limit: 101}, {After: "not-a-cursor"}, {Key: "../"}} {
		_, err = f.List(ctx, p, opt)
		require.ErrorIs(t, err, ErrInvalid)
	}
	require.Len(t, f.blob.calls, before)
	id := files["a"].ID
	_, err = f.Delete(ctx, p, id, id)
	require.NoError(t, err)
	_, err = f.List(ctx, p, ListOptions{After: id})
	require.ErrorIs(t, err, ErrNotFound)
}

type rejectRead struct{ t *testing.T }

func (r rejectRead) Read([]byte) (int, error) { r.t.Fatal("body should not be read"); return 0, io.EOF }

func TestUploadBounds(t *testing.T) {
	f := newFixture(t)
	ctx, p := f.setup(t, "one")
	for _, mutate := range []func(*Upload){
		func(in *Upload) { in.RequestID = "invalid" },
		func(in *Upload) { in.RequestID = uuid.Nil.String() },
		func(in *Upload) { in.SizeBytes = -1 },
		func(in *Upload) { in.SHA256 = "bad" },
		func(in *Upload) { in.SHA256 = strings.Repeat("g", 64) },
		func(in *Upload) { in.Key = "bad//path" },
		func(in *Upload) { in.Body = nil },
	} {
		in := input("valid", "x")
		in.Body = rejectRead{t}
		mutate(&in)
		_, err := f.Put(ctx, p, in)
		require.ErrorIs(t, err, ErrInvalid)
	}
	in := input("valid", "x")
	in.SizeBytes = MaxFileBytes + 1
	in.Body = rejectRead{t}
	_, err := f.Put(ctx, p, in)
	require.ErrorIs(t, err, ErrTooLarge)
	require.Empty(t, f.blob.calls)
	in = input("long", "x")
	oversized := strings.NewReader(strings.Repeat("x", 4096))
	in.Body = oversized
	_, err = f.Put(ctx, p, in)
	require.ErrorIs(t, err, ErrInvalid)
	require.Equal(t, 4094, oversized.Len())
	in = input("short", "xy")
	in.Body = strings.NewReader("x")
	_, err = f.Put(ctx, p, in)
	require.ErrorIs(t, err, ErrInvalid)
	in = input("wrong", "xy")
	in.Body = strings.NewReader("zz")
	_, err = f.Put(ctx, p, in)
	require.ErrorIs(t, err, ErrChecksum)
	f.equalUsage(t, p, [4]int64{0, 0, 5, 3})
	report, err := f.Reconcile(t.Context(), p.Tenant, 10)
	require.NoError(t, err)
	require.Equal(t, 3, report.Completed)
	f.equalUsage(t, p, [4]int64{})
	require.Empty(t, f.blob.data)
	f.put(t, ctx, p, "empty", "")
	f.equalUsage(t, p, [4]int64{0, 1, 0, 0})
}

type shortWriter struct{}

func (shortWriter) Write(b []byte) (int, error) { return len(b) - 1, nil }

func TestReaderIsolation(t *testing.T) {
	f := newFixture(t)
	ctx, p := f.setup(t, "one")
	file := f.put(t, ctx, p, "a", "abc")
	for _, bad := range []func(*storage.ObjectReader){
		func(r *storage.ObjectReader) { r.Key = "tenants/other/secret" },
		func(r *storage.ObjectReader) { r.SizeBytes++ },
		func(r *storage.ObjectReader) { r.Checksum = storage.NewSHA256Checksum([]byte("other")) },
		func(r *storage.ObjectReader) { r.Body = io.NopCloser(strings.NewReader("xxx")) },
		func(r *storage.ObjectReader) { r.Body = io.NopCloser(strings.NewReader("ab")) },
		func(r *storage.ObjectReader) { r.Body = io.NopCloser(strings.NewReader("abcd")) },
		func(r *storage.ObjectReader) { r.Body = nil },
	} {
		f.blob.afterGet = bad
		started := false
		err := f.Download(ctx, p, file.ID, func(File) (io.Writer, error) {
			started = true
			return io.Discard, nil
		})
		require.ErrorIs(t, err, ErrUnavailable)
		require.False(t, started)
	}
	f.blob.afterGet = nil
	require.ErrorIs(t, f.Download(ctx, p, file.ID, func(File) (io.Writer, error) { return shortWriter{}, nil }), ErrUnavailable)
	require.ErrorIs(t, f.Download(ctx, p, file.ID, func(File) (io.Writer, error) {
		return nil, errors.New("sensitive response data")
	}), ErrUnavailable)
	require.Len(t, f.readings, 1)
	_, err := f.Delete(ctx, p, file.ID, uuid.NewString())
	require.ErrorIs(t, err, ErrInvalid)
	require.NoError(t, f.Download(ctx, p, file.ID, discard))
	require.Len(t, f.readings, 2)
}
