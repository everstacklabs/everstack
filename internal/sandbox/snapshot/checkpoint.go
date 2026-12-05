package snapshot

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/everstacklabs/everstack/internal/storage"
)

// SameFilesystemCheckpoint compares the catalog's immutable record with the
// downloaded manifest, including owner, ordering, sizes and every checksum.
func SameFilesystemCheckpoint(a, b *FilesystemCheckpoint) bool {
	if a == nil || b == nil {
		return false
	}
	x, err := json.Marshal(a)
	if err != nil {
		return false
	}
	y, err := json.Marshal(b)
	return err == nil && bytes.Equal(x, y)
}

const checkpointChunkBytes = 8 << 20
const maxCheckpointChunks = 131072 // 1 TiB logical disk

// CheckpointOwner binds retained recovery history to an admitted source run.
// Its namespace is separate from lifecycle workspace archives, whose pruning
// and sandbox termination must never remove a retained recovery point.
type CheckpointOwner struct {
	TenantID    string `json:"tenant_id"`
	SandboxID   string `json:"sandbox_id"`
	Incarnation string `json:"incarnation"`
	RunID       string `json:"run_id"`
}

type CheckpointChunk struct {
	SHA256        string `json:"sha256"`
	EncodedSHA256 string `json:"encoded_sha256"`
	LogicalBytes  int64  `json:"logical_bytes"`
	StoredBytes   int64  `json:"stored_bytes"`
}

type FilesystemCheckpoint struct {
	SHA256       string          `json:"sha256"`
	Version      int             `json:"version"`
	ID           string          `json:"id"`
	Owner        CheckpointOwner `json:"owner"`
	CreatedAt    time.Time       `json:"created_at"`
	LogicalBytes int64           `json:"logical_bytes"`
	// StoredBytes counts unique chunks in this recovery point, not a sum
	// across checkpoints. Organization retention meters use live references.
	StoredBytes int64             `json:"stored_bytes"`
	Chunks      []CheckpointChunk `json:"chunks"`
}

// ChunkClaim protects a chunk from GC before any storage I/O. The callback
// must durably fence the operation and reserve this content-addressed object.
type ChunkClaim func(context.Context, CheckpointChunk) (bool, error)

func validateCheckpointOwner(o CheckpointOwner) error {
	if err := validateOwner(o.TenantID, o.SandboxID); err != nil {
		return err
	}
	if err := validateOwnerSegment(o.Incarnation); err != nil {
		return err
	}
	return validateOwnerSegment(o.RunID)
}

func checkpointManifestKey(tenantID, id string) string {
	return "tenants/" + tenantID + "/checkpoints/" + id + "/manifest.json"
}
func checkpointChunkKey(tenantID, sum string) string {
	return "tenants/" + tenantID + "/checkpoint-objects/gzip-v1/" + sum
}

// These narrow deletes are used only by the reference-aware catalog GC.
func (s *ObjectStoreBacked) DeleteFilesystemCheckpointManifest(ctx context.Context, tenantID, id string) error {
	if err := validateOwner(tenantID, id); err != nil {
		return err
	}
	return s.store.Delete(ctx, s.bucket, checkpointManifestKey(tenantID, id))
}
func (s *ObjectStoreBacked) DeleteFilesystemCheckpointChunk(ctx context.Context, tenantID, sum string) error {
	if err := validateOwnerSegment(tenantID); err != nil {
		return err
	}
	b, err := hex.DecodeString(sum)
	if err != nil || len(b) != sha256.Size || hex.EncodeToString(b) != sum {
		return errors.New("invalid checkpoint chunk digest")
	}
	return s.store.Delete(ctx, s.bucket, checkpointChunkKey(tenantID, sum))
}

// PutFilesystemCheckpoint scans once with bounded memory and uploads only new
// compressed chunks. Deduplication never crosses a tenant boundary. A complete
// immutable manifest is written only after every stored chunk is verified.
func (s *ObjectStoreBacked) PutFilesystemCheckpoint(ctx context.Context, id string, owner CheckpointOwner, source io.Reader, maxLogicalBytes, maxStoredBytes int64, claim ChunkClaim) (*FilesystemCheckpoint, error) {
	if err := validateCheckpointOwner(owner); err != nil {
		return nil, err
	}
	if err := validateOwnerSegment(id); err != nil {
		return nil, err
	}
	if source == nil || claim == nil || maxLogicalBytes <= 0 || maxLogicalBytes > 1<<40 || maxStoredBytes < 0 {
		return nil, errors.New("checkpoint: bounded source and durable chunk claim required")
	}
	blob, err := storage.RequireBlobPlane(s.store)
	if err != nil {
		return nil, err
	}
	m := &FilesystemCheckpoint{Version: 1, ID: id, Owner: owner, CreatedAt: time.Now().UTC()}
	buf := make([]byte, checkpointChunkBytes)
	seen := map[string]bool{}
	var newlyRetained int64
	fileHash := sha256.New()
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n, readErr := io.ReadFull(source, buf)
		if n == 0 && readErr == io.EOF {
			break
		}
		if readErr != nil && readErr != io.ErrUnexpectedEOF {
			return nil, readErr
		}
		m.LogicalBytes += int64(n)
		if m.LogicalBytes > maxLogicalBytes || len(m.Chunks) >= maxCheckpointChunks {
			return nil, errors.New("checkpoint: scan reservation exceeded")
		}
		raw := buf[:n]
		_, _ = fileHash.Write(raw)
		sum := storage.NewSHA256Checksum(raw).Value
		var encoded bytes.Buffer
		writer, _ := gzip.NewWriterLevel(&encoded, gzip.BestSpeed)
		if _, err := writer.Write(raw); err != nil {
			return nil, err
		}
		if err := writer.Close(); err != nil {
			return nil, err
		}
		chunk := CheckpointChunk{SHA256: sum, EncodedSHA256: storage.NewSHA256Checksum(encoded.Bytes()).Value, LogicalBytes: int64(n), StoredBytes: int64(encoded.Len())}
		if !seen[sum] {
			m.StoredBytes += chunk.StoredBytes
			newReference, err := claim(ctx, chunk)
			if err != nil {
				return nil, err
			}
			if newReference {
				newlyRetained += chunk.StoredBytes
			}
			if newlyRetained > maxStoredBytes {
				return nil, errors.New("checkpoint: storage reservation exceeded")
			}
			_, err = blob.PutIfAbsent(ctx, s.bucket, checkpointChunkKey(owner.TenantID, sum), bytes.NewReader(encoded.Bytes()), storage.PutOptions{ContentType: "application/gzip", ExpectedSize: &chunk.StoredBytes, Checksum: storage.Checksum{Algorithm: storage.ChecksumSHA256, Value: chunk.EncodedSHA256}})
			if err != nil && !storage.IsCode(err, storage.ErrorAlreadyExists) {
				return nil, err
			}
			// Verify existing objects too. Content-addressed names alone are
			// not proof that the provider still holds the expected contents.
			if err := s.copyCheckpointChunk(ctx, owner.TenantID, chunk, io.Discard); err != nil {
				return nil, err
			}
			seen[sum] = true
		}
		m.Chunks = append(m.Chunks, chunk)
		if readErr == io.ErrUnexpectedEOF {
			break
		}
	}
	if m.LogicalBytes == 0 {
		return nil, errors.New("checkpoint: empty filesystem")
	}
	m.SHA256 = hex.EncodeToString(fileHash.Sum(nil))
	payload, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	size := int64(len(payload))
	_, err = blob.PutIfAbsent(ctx, s.bucket, checkpointManifestKey(owner.TenantID, id), bytes.NewReader(payload), storage.PutOptions{ContentType: "application/json", ExpectedSize: &size, Checksum: storage.NewSHA256Checksum(payload)})
	if err != nil {
		return nil, err
	}
	return m, nil
}

func (s *ObjectStoreBacked) GetFilesystemCheckpoint(ctx context.Context, tenantID, id string) (*FilesystemCheckpoint, error) {
	if err := validateOwner(tenantID, id); err != nil {
		return nil, err
	}
	r, err := s.getObject(ctx, checkpointManifestKey(tenantID, id))
	if err != nil {
		return nil, err
	}
	defer r.Close()
	data, err := io.ReadAll(io.LimitReader(r, (32<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > 32<<20 {
		return nil, errors.New("checkpoint: manifest too large")
	}
	var m FilesystemCheckpoint
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	if err := validateFilesystemCheckpoint(&m, tenantID, id); err != nil {
		return nil, err
	}
	return &m, nil
}

func validateFilesystemCheckpoint(m *FilesystemCheckpoint, tenantID, id string) error {
	if m == nil || m.ID != id || m.Owner.TenantID != tenantID || m.Version != 1 {
		return errors.New("checkpoint: manifest ownership or version mismatch")
	}
	if sum, err := hex.DecodeString(m.SHA256); err != nil || len(sum) != sha256.Size {
		return errors.New("checkpoint: invalid filesystem digest")
	}
	if err := validateCheckpointOwner(m.Owner); err != nil {
		return err
	}
	if len(m.Chunks) == 0 || len(m.Chunks) > maxCheckpointChunks {
		return errors.New("checkpoint: invalid chunk count")
	}
	var logical, stored int64
	seen := map[string]CheckpointChunk{}
	for i, c := range m.Chunks {
		if err := validateCheckpointChunk(c); err != nil {
			return err
		}
		if i < len(m.Chunks)-1 && c.LogicalBytes != checkpointChunkBytes {
			return errors.New("checkpoint: incomplete interior chunk")
		}
		logical += c.LogicalBytes
		if prev, ok := seen[c.SHA256]; ok {
			if prev != c {
				return errors.New("checkpoint: contradictory chunk metadata")
			}
		} else {
			stored += c.StoredBytes
			seen[c.SHA256] = c
		}
	}
	if logical != m.LogicalBytes || stored != m.StoredBytes {
		return errors.New("checkpoint: manifest size mismatch")
	}
	return nil
}

func validateCheckpointChunk(c CheckpointChunk) error {
	for _, sum := range []string{c.SHA256, c.EncodedSHA256} {
		b, err := hex.DecodeString(sum)
		if err != nil || len(b) != sha256.Size || hex.EncodeToString(b) != sum {
			return errors.New("checkpoint: invalid checksum")
		}
	}
	if c.LogicalBytes <= 0 || c.LogicalBytes > checkpointChunkBytes || c.StoredBytes <= 0 || c.StoredBytes > checkpointChunkBytes+(1<<20) {
		return errors.New("checkpoint: invalid chunk size")
	}
	return nil
}

func (s *ObjectStoreBacked) copyCheckpointChunk(ctx context.Context, tenantID string, c CheckpointChunk, dest io.Writer) error {
	if err := validateOwnerSegment(tenantID); err != nil {
		return err
	}
	if err := validateCheckpointChunk(c); err != nil {
		return err
	}
	r, err := s.getObject(ctx, checkpointChunkKey(tenantID, c.SHA256))
	if err != nil {
		return err
	}
	defer r.Close()
	encoded, err := io.ReadAll(io.LimitReader(r, c.StoredBytes+1))
	if err != nil {
		return err
	}
	if int64(len(encoded)) != c.StoredBytes || storage.NewSHA256Checksum(encoded).Value != c.EncodedSHA256 {
		return errors.New("checkpoint: corrupt stored chunk")
	}
	zr, err := gzip.NewReader(bytes.NewReader(encoded))
	if err != nil {
		return err
	}
	defer zr.Close()
	raw, err := io.ReadAll(io.LimitReader(zr, c.LogicalBytes+1))
	if err != nil {
		return err
	}
	if int64(len(raw)) != c.LogicalBytes || storage.NewSHA256Checksum(raw).Value != c.SHA256 {
		return errors.New("checkpoint: corrupt decoded chunk")
	}
	n, err := dest.Write(raw)
	if err == nil && n != len(raw) {
		return io.ErrShortWrite
	}
	return err
}

// RestoreFilesystemCheckpoint verifies each chunk before releasing its bytes.
// The caller must keep the destination private until this function succeeds.
func (s *ObjectStoreBacked) RestoreFilesystemCheckpoint(ctx context.Context, tenantID, id string, dest io.Writer) error {
	m, err := s.GetFilesystemCheckpoint(ctx, tenantID, id)
	if err != nil {
		return err
	}
	h := sha256.New()
	for _, c := range m.Chunks {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.copyCheckpointChunk(ctx, tenantID, c, io.MultiWriter(dest, h)); err != nil {
			return fmt.Errorf("checkpoint: restore: %w", err)
		}
	}
	if hex.EncodeToString(h.Sum(nil)) != m.SHA256 {
		return errors.New("checkpoint: filesystem checksum mismatch")
	}
	return nil
}
