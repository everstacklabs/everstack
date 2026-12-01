package snapshot

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/everstacklabs/everstack/internal/storage"
)

// uploadStream uses bounded multipart buffers. A single object-store PUT can
// stage the entire disk on the gateway and cannot handle large root images.
func (s *ObjectStoreBacked) uploadStream(ctx context.Context, objectKey, contentType string, body io.Reader) (StreamRecord, error) {
	blob, err := storage.RequireBlobPlane(s.store)
	if err != nil {
		return StreamRecord{}, err
	}
	partSize := int64(8 << 20)
	if f, ok := body.(*os.File); ok {
		info, err := f.Stat()
		if err != nil {
			return StreamRecord{}, err
		}
		// Keep below the provider's 10,000 part ceiling, up to 1 TiB.
		if info.Size() > 1<<40 {
			return StreamRecord{}, errors.New("snapshot: disk exceeds maximum stream size")
		}
		for partSize*9000 < info.Size() {
			partSize *= 2
		}
	}
	upload, err := blob.BeginMultipart(ctx, s.bucket, objectKey, storage.MultipartOptions{ContentType: contentType})
	if err != nil {
		return StreamRecord{}, err
	}
	done := false
	defer func() {
		if !done {
			cleanup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			_ = blob.AbortMultipart(cleanup, upload)
		}
	}()
	buf := make([]byte, partSize)
	h := sha256.New()
	var size int64
	var parts []storage.UploadedPart
	for number := int32(1); ; number++ {
		if err := ctx.Err(); err != nil {
			return StreamRecord{}, err
		}
		n, readErr := io.ReadFull(body, buf)
		if n == 0 && readErr == io.EOF {
			break
		}
		if readErr != nil && readErr != io.ErrUnexpectedEOF {
			return StreamRecord{}, readErr
		}
		if number > 10000 {
			return StreamRecord{}, errors.New("snapshot: multipart stream exceeds limit")
		}
		size += int64(n)
		_, _ = h.Write(buf[:n])
		partBytes := int64(n)
		part, err := blob.UploadPart(ctx, upload, number, bytes.NewReader(buf[:n]), storage.PutOptions{ExpectedSize: &partBytes, Checksum: storage.NewSHA256Checksum(buf[:n])})
		if err != nil {
			return StreamRecord{}, err
		}
		parts = append(parts, part)
		if readErr == io.ErrUnexpectedEOF {
			break
		}
	}
	if size == 0 {
		return StreamRecord{}, errors.New("snapshot: empty stream")
	}
	sum := hex.EncodeToString(h.Sum(nil))
	// CompleteMultipart verifies the assembled object against these final
	// values. They are known only after consuming a streaming source.
	upload.Options.ExpectedSize = &size
	upload.Options.Checksum = storage.Checksum{Algorithm: storage.ChecksumSHA256, Value: sum}
	info, err := blob.CompleteMultipart(ctx, upload, parts)
	if err != nil {
		return StreamRecord{}, fmt.Errorf("snapshot: verify upload: %w", err)
	}
	done = true
	if info.SizeBytes != size || info.Checksum.Value != sum {
		return StreamRecord{}, errors.New("snapshot: storage did not confirm integrity")
	}
	return StreamRecord{Key: objectKey, SHA256: sum, SizeBytes: size, ETag: info.ETag, ContentType: contentType}, nil
}
