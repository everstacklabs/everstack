package v1

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/hosting/buckets"
	"github.com/stretchr/testify/require"
)

func TestHostingBucketRegistry(t *testing.T) {
	table := &HostingRoutes{}
	RegisterHostingBucketRoutes(table)
	want := map[string]string{
		"POST " + bucketsPath:      "storage.write",
		"GET " + bucketPath:        "storage.read",
		"DELETE " + bucketPath:     "storage.delete",
		"GET " + bucketFilesPath:   "storage.read",
		"PUT " + bucketFilesPath:   "storage.write",
		"GET " + bucketFilePath:    "storage.read",
		"DELETE " + bucketFilePath: "storage.delete",
	}
	for _, row := range table.Freeze() {
		key := row.Method + " " + row.Template
		require.Equal(t, want[key], row.Permission, key)
		require.Equal(t, AuthTenantVerified, row.Auth)
		require.Equal(t, "projects", row.Instances)
		require.Equal(t, "buckets", row.Owner)
		delete(want, key)
	}
	require.Empty(t, want)
}

func TestHostingBucketBinaryFraming(t *testing.T) {
	valid := func(size int64) *http.Request {
		r := httptest.NewRequest("PUT", "https://dashboard.example/files", nil)
		r.Header.Set("Cookie", "everstack_session=test")
		r.Header.Set("Origin", "https://dashboard.example")
		r.Header.Set("Content-Type", "application/octet-stream")
		r.Header.Set(bucketKeyHeader, "a2V5")
		r.Header.Set(bucketRequestHeader, "fbc713a9-347b-41fc-8748-2e42e5ecd80a")
		r.Header.Set(bucketDigestHeader, strings.Repeat("f", 64))
		r.Header.Set("Content-Length", strconv.FormatInt(size, 10))
		r.ContentLength = size
		return r
	}
	for _, size := range []int64{0, 1, buckets.MaxFileBytes} {
		require.NoError(t, validateBucketRequest(valid(size), bucketFilesPath))
	}
	require.ErrorIs(t, validateBucketRequest(valid(buckets.MaxFileBytes+1), bucketFilesPath), buckets.ErrTooLarge)
	require.ErrorIs(t, validateBucketRequest(valid(-1), bucketFilesPath), buckets.ErrInvalid)
	for _, change := range []func(*http.Request){
		func(r *http.Request) { r.TransferEncoding = []string{"chunked"} },
		func(r *http.Request) { r.Trailer = http.Header{"Digest": []string{}} },
		func(r *http.Request) { r.Header.Add("Content-Length", "1") },
		func(r *http.Request) { r.Header.Del("Content-Length") },
		func(r *http.Request) { r.Header.Set("Content-Length", "0") },
		func(r *http.Request) { r.Header.Add("Content-Type", "application/json") },
		func(r *http.Request) { r.Header.Add("Cookie", "second=1") },
		func(r *http.Request) { r.Header.Add("Origin", "https://second.example") },
		func(r *http.Request) { r.Header.Set("Content-Encoding", "identity") },
		func(r *http.Request) { r.Header.Set("Content-Range", "bytes 0-0/1") },
		func(r *http.Request) { r.URL.RawQuery = "other=1" },
	} {
		r := valid(1)
		change(r)
		require.Error(t, validateBucketRequest(r, bucketFilesPath))
	}
	for _, template := range []string{bucketsPath, bucketPath, bucketFilePath, placementsPath, projectPath, bucketFilesPath + "/"} {
		require.ErrorIs(t, validateBucketRequest(valid(1), template), errBucketMedia)
	}
	for _, method := range []string{"POST", "DELETE", "PATCH"} {
		r := valid(1)
		r.Method = method
		require.ErrorIs(t, validateBucketRequest(r, bucketFilesPath), errBucketMedia)
	}
}

func TestHostingBucketBoundedJSON(t *testing.T) {
	decode := func(input string) error {
		r := httptest.NewRequest("DELETE", "/files/id", strings.NewReader(input))
		r.ContentLength = -1
		var id string
		return decodeBucketJSON(httptest.NewRecorder(), r, map[string]any{"confirm": &id})
	}
	require.NoError(t, decode(`{"confirm":"x"}`))
	for _, bad := range []string{`{}`, `{"confirm":null}`, `{"Confirm":"x"}`, `{"confirm":"x","conf\u0069rm":"y"}`,
		`{"confirm":"a","scope":"b"}`, `{"confirm":{}}`, `{"confirm":"x"} null`, `{"confirm":"x"}[]`} {
		require.ErrorIs(t, decode(bad), buckets.ErrInvalid)
	}
	require.ErrorIs(t, decode(strings.Repeat(" ", bucketJSONLimit)+`{"confirm":"x"}`), buckets.ErrTooLarge)
}

func TestHostingBucketErrorsArePublic(t *testing.T) {
	for _, tt := range []struct {
		err    error
		status int
		code   string
	}{
		{buckets.ErrInvalid, 400, "invalid"}, {buckets.ErrForbidden, 403, "forbidden"}, {buckets.ErrNotFound, 404, "not_found"},
		{buckets.ErrConflict, 409, "conflict"}, {buckets.ErrChanged, 409, "changed"}, {buckets.ErrRequestUsed, 409, "request_used"},
		{buckets.ErrBusy, 409, "busy"}, {buckets.ErrPending, 409, "pending"}, {buckets.ErrNotEmpty, 409, "not_empty"},
		{buckets.ErrQuota, 409, "quota"}, {buckets.ErrTooLarge, 413, "too_large"}, {errBucketMedia, 415, "unsupported_media_type"},
		{buckets.ErrChecksum, 422, "checksum"}, {buckets.ErrThrottled, 429, "throttled"}, {errors.New("SQL detail"), 503, "unavailable"},
	} {
		w := httptest.NewRecorder()
		writeBucketError(w, fmt.Errorf("private provider detail: %w", tt.err))
		require.Equal(t, tt.status, w.Code)
		require.Equal(t, "application/json", w.Header().Get("Content-Type"))
		var out map[string]string
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
		require.Len(t, out, 2)
		require.Equal(t, tt.code, out["code"])
		require.NotEmpty(t, out["error"])
		require.NotContains(t, out["error"], "detail")
	}
}
