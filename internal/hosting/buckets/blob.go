package buckets

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"regexp"

	"github.com/everstacklabs/everstack/internal/storage"
	"github.com/everstacklabs/everstack/internal/storage/managed"
)

// No listing, presign, overwrite, default-store resolution or bucket admin.
// Get provides both the size and the key-specific absence proof. The managed
// client's Head maps missing cells and missing keys to the same 404.
type blobClient interface {
	PutIfAbsent(context.Context, string, string, io.Reader, storage.PutOptions) (storage.ObjectInfo, error)
	Get(context.Context, string, string) (*storage.ObjectReader, error)
	Delete(context.Context, string, string) error
}

type cell struct {
	id, bucket string
	client     blobClient
}

var (
	cellID     = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	cellBucket = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$`)
	errAbsent  = errors.New("blob absent")
)

func bindCell(c managed.Cell) (cell, error) {
	store, err := storage.RequireBlobPlane(c.Store)
	if err != nil || !cellID.MatchString(c.ID) || !cellBucket.MatchString(c.Bucket) {
		return cell{}, ErrUnavailable
	}
	// Only the base client exposes bucket verification. The default
	// managed tenant wrapper deliberately lacks it and would silently
	// prefix our keys with tenants/<digest>/. Never invoke Verify here.
	if _, base := store.(interface {
		Verify(context.Context, string) error
	}); !base {
		return cell{}, ErrUnavailable
	}
	caps := store.BlobCapabilities()
	if caps.ContractVersion != storage.BlobPlaneV2 || !caps.DirectRead || !caps.ConditionalWrite ||
		!caps.SHA256 || !caps.ClassifiedErrors {
		return cell{}, ErrUnavailable
	}
	return cell{id: c.ID, bucket: c.Bucket, client: store}, nil
}

// ref is constructed exclusively from the validated database placement and
// immutable object ID. Logical filenames never become provider keys.
type ref struct {
	scope      Scope
	cellID, id string
}

func (c cell) key(r ref) (string, error) {
	p := r.scope
	if c.id == "" || c.id != r.cellID || !validID(p.Tenant) ||
		!canonicalID(p.Project) || !canonicalID(p.Environment) || !canonicalID(p.Bucket) || !canonicalID(r.id) {
		return "", ErrUnavailable
	}
	h := sha256.Sum256([]byte(p.Tenant))
	return "hosting-buckets/v1/" + hex.EncodeToString(h[:]) + "/" + p.Project + "/" +
		p.Environment + "/" + p.Bucket + "/" + r.id, nil
}

func (c cell) open(ctx context.Context, key string) (*storage.ObjectReader, error) {
	obj, err := c.client.Get(ctx, c.bucket, key)
	if err == nil && obj != nil && obj.Body != nil && obj.Key == key {
		return obj, nil
	}
	if obj != nil && obj.Body != nil {
		_ = obj.Body.Close()
	}
	var op *storage.OperationError
	if obj == nil && errors.As(err, &op) && op != nil && op.Code == storage.ErrorNotFound &&
		op.ProviderCode == "NoSuchKey" && op.HTTPStatus == 404 {
		return nil, errAbsent
	}
	return nil, ErrUnavailable
}

// No provider not-found, timeout, or mismatched reply escapes as a user 404.
func (c cell) read(ctx context.Context, r ref, f File, dst io.Writer) error {
	key, err := c.key(r)
	if err != nil {
		return err
	}
	obj, err := c.open(ctx, key)
	if err != nil {
		return err
	}
	if obj.SizeBytes != f.SizeBytes || (!obj.Checksum.IsZero() && obj.Checksum != f.checksum()) {
		_ = obj.Body.Close()
		return ErrUnavailable
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(h, dst), io.LimitReader(checkedReader{ctx, obj.Body}, f.SizeBytes+1))
	closeErr := obj.Body.Close()
	if err != nil || closeErr != nil || n != f.SizeBytes || hex.EncodeToString(h.Sum(nil)) != f.SHA256 {
		return ErrUnavailable
	}
	return ctx.Err()
}

// The managed S3 adapter hashes while staging to a temporary file. Its PUT
// result describes the local input and its configured wire checksum is MD5.
// Verify the stored bytes separately before publication, including retries.
func (c cell) put(ctx context.Context, r ref, f File, body io.Reader, retry bool) error {
	key, err := c.key(r)
	if err != nil {
		return err
	}
	if retry {
		if err := c.read(ctx, r, f, io.Discard); err != errAbsent {
			return err
		}
	}
	size := f.SizeBytes
	h := sha256.New()
	if closer, ok := body.(io.ReadCloser); ok {
		// An HTTP request body can be blocked inside Read when its
		// deadline expires. Closing it releases the upload slot.
		stop := context.AfterFunc(ctx, func() { _ = closer.Close() })
		defer stop()
	}
	limited := &io.LimitedReader{R: checkedReader{ctx, body}, N: size + 1}
	info, err := c.client.PutIfAbsent(ctx, c.bucket, key, io.TeeReader(limited, h), storage.PutOptions{
		ContentType: "application/octet-stream", ExpectedSize: &size, Checksum: f.checksum(),
	})
	if err != nil {
		if storage.IsCode(err, storage.ErrorAlreadyExists) {
			return c.read(ctx, r, f, io.Discard)
		}
		if storage.IsCode(err, storage.ErrorChecksumMismatch) {
			return ErrChecksum
		}
		if limited.N == 0 || storage.IsCode(err, storage.ErrorInvalidArgument) {
			return ErrInvalid
		}
		return ErrUnavailable
	}
	if info.Key != key || info.SizeBytes != f.SizeBytes || (!info.Checksum.IsZero() && info.Checksum != f.checksum()) {
		return ErrUnavailable
	}
	if limited.N != 1 {
		return ErrInvalid
	}
	// Even a client that reads exactly Content-Length must not silently accept
	// an additional byte from a malformed request.
	var extra [1]byte
	if n, err := limited.Read(extra[:]); n != 0 || err != io.EOF {
		return ErrInvalid
	}
	if hex.EncodeToString(h.Sum(nil)) != f.SHA256 {
		return ErrChecksum
	}
	return c.read(ctx, r, f, io.Discard)
}

func (c cell) remove(ctx context.Context, r ref) error {
	key, err := c.key(r)
	if err != nil {
		return err
	}
	// A successful delete is not proof of absence. A lost delete response
	// is also harmless if an independent GET confirms this exact key is gone.
	_ = c.client.Delete(ctx, c.bucket, key)
	obj, err := c.open(ctx, key)
	if err == errAbsent && ctx.Err() == nil {
		return nil
	}
	if obj != nil {
		_ = obj.Body.Close()
	}
	return ErrUnavailable
}

type checkedReader struct {
	ctx context.Context
	r   io.Reader
}

func (r checkedReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}
