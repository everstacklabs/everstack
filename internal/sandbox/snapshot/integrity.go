package snapshot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"strings"
)

func validStreamKind(kind Kind) bool {
	return kind == KindState || kind == KindMemory || kind == KindRootfs || kind == KindWorkspace
}

// ValidateManifest checks ownership even for legacy manifests. Version 2
// requires immutable, owner-scoped keys and cryptographic integrity metadata.
func ValidateManifest(m *Manifest, tenantID, sandboxID string) error {
	if err := validateOwner(tenantID, sandboxID); err != nil {
		return err
	}
	if m == nil || m.TenantID != tenantID || m.SandboxID != sandboxID {
		return errors.New("snapshot: manifest ownership mismatch")
	}
	if m.Version != 0 && m.Version != 2 {
		return errors.New("snapshot: unsupported manifest version")
	}
	if m.Version == 2 {
		if err := validateOwnerSegment(m.Generation); err != nil {
			return fmt.Errorf("snapshot: invalid generation: %w", err)
		}
		if len(m.Streams) == 0 {
			return errors.New("snapshot: empty manifest")
		}
	}
	seen := map[Kind]bool{}
	for _, rec := range m.Streams {
		if !validStreamKind(rec.Kind) || seen[rec.Kind] || rec.SizeBytes < 0 {
			return errors.New("snapshot: invalid or duplicate stream")
		}
		seen[rec.Kind] = true
		if m.Version == 2 || rec.Key != "" {
			if err := validateRecord(tenantID, sandboxID, rec); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateRecord(tenantID, sandboxID string, rec StreamRecord) error {
	if err := validateOwner(tenantID, sandboxID); err != nil {
		return err
	}
	prefix := sandboxPrefix(tenantID, sandboxID) + "/objects/"
	if !strings.HasPrefix(rec.Key, prefix) {
		return errors.New("snapshot: stream ownership mismatch")
	}
	parts := strings.Split(strings.TrimPrefix(rec.Key, prefix), "/")
	if len(parts) != 2 || validateOwnerSegment(parts[0]) != nil || parts[1] != string(rec.Kind) || !validStreamKind(rec.Kind) {
		return errors.New("snapshot: invalid object key")
	}
	sum, err := hex.DecodeString(rec.SHA256)
	if err != nil || len(sum) != sha256.Size || rec.SizeBytes < 0 {
		return errors.New("snapshot: invalid integrity metadata")
	}
	return nil
}

// OpenStream pins all reads to the supplied manifest. Fetching the latest
// manifest independently for each stream could combine different generations.
func OpenStream(ctx context.Context, store Store, m *Manifest, kind Kind) (io.ReadCloser, error) {
	if m == nil {
		return nil, errors.New("snapshot: manifest required")
	}
	if err := ValidateManifest(m, m.TenantID, m.SandboxID); err != nil {
		return nil, err
	}
	for _, rec := range m.Streams {
		if rec.Kind != kind {
			continue
		}
		if pinned, ok := store.(interface {
			openRecord(context.Context, string, string, StreamRecord) (io.ReadCloser, error)
		}); ok {
			return pinned.openRecord(ctx, m.TenantID, m.SandboxID, rec)
		}
		if rec.Key != "" {
			return nil, errors.New("snapshot: store cannot read immutable records")
		}
		return store.GetStream(ctx, m.TenantID, m.SandboxID, kind)
	}
	return nil, fmt.Errorf("snapshot: missing stream %s", kind)
}

func (s *ObjectStoreBacked) openRecord(ctx context.Context, tenantID, sandboxID string, rec StreamRecord) (io.ReadCloser, error) {
	if err := validateOwner(tenantID, sandboxID); err != nil {
		return nil, err
	}
	if !validStreamKind(rec.Kind) {
		return nil, errors.New("snapshot: invalid stream kind")
	}
	objectKey := key(tenantID, sandboxID, rec.Kind)
	if rec.Key != "" {
		if err := validateRecord(tenantID, sandboxID, rec); err != nil {
			return nil, err
		}
		objectKey = rec.Key
	}
	rc, err := s.getObject(ctx, objectKey)
	if err != nil {
		return nil, err
	}
	return &integrityReader{ReadCloser: rc, rec: rec, h: sha256.New()}, nil
}

type integrityReader struct {
	io.ReadCloser
	rec StreamRecord
	h   hash.Hash
	n   int64
}

func (r *integrityReader) Read(p []byte) (int, error) {
	// Bound a damaged or malicious object to its declared length plus one.
	if len(p) == 0 {
		return 0, nil
	}
	if r.n > r.rec.SizeBytes {
		return 0, errors.New("snapshot: stream exceeds declared size")
	}
	remaining := r.rec.SizeBytes - r.n
	if remaining < int64(len(p)) {
		p = p[:max(0, remaining)+1]
	}
	n, err := r.ReadCloser.Read(p)
	r.n += int64(n)
	_, _ = r.h.Write(p[:n])
	if r.n > r.rec.SizeBytes {
		return n, errors.New("snapshot: stream exceeds declared size")
	}
	if err == io.EOF {
		if r.n != r.rec.SizeBytes {
			return n, errors.New("snapshot: stream size mismatch")
		}
		if r.rec.SHA256 != "" && !strings.EqualFold(hex.EncodeToString(r.h.Sum(nil)), r.rec.SHA256) {
			return n, errors.New("snapshot: stream checksum mismatch")
		}
	}
	return n, err
}
