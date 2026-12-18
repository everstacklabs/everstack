package buckets

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httputil"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/storage"
	"github.com/everstacklabs/everstack/internal/storage/managed"
	"github.com/everstacklabs/everstack/internal/storage/s3"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (fn roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

type incompleteCell struct{ *fakeCell }

func (incompleteCell) BlobCapabilities() storage.BlobCapabilities {
	return storage.BlobCapabilities{ContractVersion: storage.BlobPlaneV2, DirectRead: true}
}

func TestConfigurationFailsClosed(t *testing.T) {
	cfg := Config{
		DB: &sqlx.DB{}, Accounts: &sqlx.DB{}, Private: true,
		Cell:   managed.Cell{ID: cellName, Bucket: privateBucket, Store: &fakeCell{}},
		Access: func(context.Context, string) Access { return Access{} },
	}
	for _, change := range []func(*Config){
		func(c *Config) { c.DB = nil },
		func(c *Config) { c.Accounts = nil },
		func(c *Config) { c.Private = false },
		func(c *Config) { c.Access = nil },
		func(c *Config) { c.Cell.ID = "" },
		func(c *Config) { c.Cell.Bucket = "unsafe/path" },
		func(c *Config) { c.Cell.Store = (*fakeCell)(nil) },
		func(c *Config) { c.Cell.Store = incompleteCell{&fakeCell{}} },
	} {
		c := cfg
		change(&c)
		s, err := New(c)
		require.Nil(t, s)
		require.ErrorIs(t, err, ErrUnavailable)
	}
	cfg.MaxBucketObjects = MaxInstanceObjects + 1
	_, err := New(cfg)
	require.ErrorIs(t, err, ErrInvalid)
	cfg.MaxBucketObjects = 123
	s, err := New(cfg)
	require.NoError(t, err)
	require.EqualValues(t, 123, s.limits().BucketObjects)
}

// Exercise the actual managed client with a wholly in-memory fake transport.
// No socket, credentials, endpoint discovery or provider account is used.
func TestManagedCellAdapter(t *testing.T) {
	ctx := t.Context()
	p := Scope{Tenant: "one", Project: uuid.NewString(), Environment: uuid.NewString(), Bucket: uuid.NewString()}
	in := input("display/name", "abc")
	f := File{ID: uuid.NewString(), Key: in.Key, SizeBytes: in.SizeBytes, SHA256: in.SHA256}
	r := ref{p, cellName, f.ID}
	var path string
	var data []byte
	var calls []string
	tr := roundTrip(func(req *http.Request) (*http.Response, error) {
		calls = append(calls, req.Method)
		require.Equal(t, "cell.invalid", req.URL.Host)
		require.Equal(t, path, req.URL.Path)
		h := make(http.Header)
		status := http.StatusOK
		var body []byte
		switch req.Method {
		case http.MethodPut:
			require.Equal(t, "*", req.Header.Get("If-None-Match"))
			require.Equal(t, "kAFQmDzST7DWlj99KOF/cg==", req.Header.Get("Content-MD5"))
			require.Equal(t, f.SHA256, req.Header.Get("X-Amz-Meta-Everstack-Sha256"))
			var err error
			var payload io.Reader = req.Body
			if strings.Contains(req.Header.Get("Content-Encoding"), "aws-chunked") {
				payload = httputil.NewChunkedReader(payload)
			}
			data, err = io.ReadAll(payload)
			require.NoError(t, err)
			require.NoError(t, req.Body.Close())
		case http.MethodGet:
			if data == nil {
				h.Set("Content-Type", "application/xml")
				status = http.StatusNotFound
				body = []byte("<Error><Code>NoSuchKey</Code><Message>private</Message></Error>")
			} else {
				h.Set("X-Amz-Meta-Everstack-Sha256", f.SHA256)
				body = data
			}
		case http.MethodDelete:
			status = http.StatusNoContent
			data = nil
		default:
			return nil, errors.New("unexpected operation")
		}
		h.Set("Content-Length", strconv.Itoa(len(body)))
		return &http.Response{StatusCode: status, Header: h, Request: req, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body))}, nil
	})
	base, err := s3.New(ctx, s3.Config{Endpoint: "https://cell.invalid", Region: "auto", Bucket: privateBucket, ForcePathStyle: true,
		AccessKeyID: "fixture", SecretAccessKey: "fixture", HTTPClient: &http.Client{Transport: tr},
		RetryMaxAttempts: 1, WireChecksum: s3.WireChecksumContentMD5})
	require.NoError(t, err)
	raw := managed.Cell{ID: cellName, Bucket: privateBucket, Store: base}
	client, err := bindCell(raw)
	require.NoError(t, err)
	key, err := client.key(r)
	require.NoError(t, err)
	path = "/" + privateBucket + "/" + key
	err = client.put(ctx, r, f, in.Body, false)
	require.Equal(t, "abc", string(data))
	require.NoError(t, err)
	require.NoError(t, client.remove(ctx, r))
	require.Equal(t, []string{"PUT", "GET", "DELETE", "GET"}, calls)
	resolver, err := managed.NewResolver(raw)
	require.NoError(t, err)
	wrapped, err := resolver.ResolveManagedStore(ctx, storage.ManagedConnection{
		TenantID: p.Tenant, CellID: cellName, PathPrefix: storage.ManagedTenantPrefix(p.Tenant),
	})
	require.NoError(t, err)
	raw.Store = wrapped
	_, err = bindCell(raw)
	require.ErrorIs(t, err, ErrUnavailable)
}

func TestInvalidPhysicalScope(t *testing.T) {
	c, err := bindCell(managed.Cell{ID: cellName, Bucket: privateBucket, Store: &fakeCell{}})
	require.NoError(t, err)
	r := ref{Scope{Tenant: "one", Project: uuid.NewString(), Environment: uuid.NewString(), Bucket: uuid.NewString()}, cellName, uuid.NewString()}
	for _, mutate := range []func(*ref){
		func(r *ref) { r.scope.Tenant = "" },
		func(r *ref) { r.scope.Project = "../" },
		func(r *ref) { r.scope.Environment = strings.Repeat("x", 36) },
		func(r *ref) { r.scope.Bucket = uuid.Nil.String() },
		func(r *ref) { r.id = "1234" },
		func(r *ref) { r.cellID = "unknown" },
	} {
		x := r
		mutate(&x)
		_, err := c.key(x)
		require.ErrorIs(t, err, ErrUnavailable)
	}
}

type blockedBody struct {
	started chan struct{}
	closed  chan struct{}
}

func (r *blockedBody) Read([]byte) (int, error) {
	close(r.started)
	<-r.closed
	return 0, io.ErrClosedPipe
}

func (r *blockedBody) Close() error {
	close(r.closed)
	return nil
}

func TestBlockedUploadCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c, err := bindCell(managed.Cell{ID: cellName, Bucket: privateBucket, Store: &fakeCell{}})
	require.NoError(t, err)
	r := ref{Scope{Tenant: "one", Project: uuid.NewString(), Environment: uuid.NewString(), Bucket: uuid.NewString()}, cellName, uuid.NewString()}
	body := &blockedBody{started: make(chan struct{}), closed: make(chan struct{})}
	done := make(chan error, 1)
	go func() {
		done <- c.put(ctx, r, File{ID: r.id, SizeBytes: 3, SHA256: input("a", "abc").SHA256}, body, false)
	}()
	select {
	case <-body.started:
	case <-time.After(3 * time.Second):
		t.Fatal("upload never started")
	}
	cancel()
	select {
	case err := <-done:
		require.ErrorIs(t, err, ErrUnavailable)
	case <-time.After(3 * time.Second):
		t.Fatal("provider read remained blocked after cancellation")
	}
}
