package storage

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/storageauth"
	"github.com/jmoiron/sqlx"
)

const (
	directWriteTimeout = time.Minute
	writerGrace        = time.Minute
	signedWriter       = "presign_issued"
	directWriter       = "direct_write_started"
)

// PresignReserved exposes a capability only after confirming the signer bound
// the reserved size and recording that the URL can outlive the HTTP request.
// A concurrent completion or deletion fences the reply under the upload lock.
func (r *PostgresUploadLifecycle) PresignReserved(ctx context.Context, store ObjectStore, bucket string, upload *Upload, ttl time.Duration) (string, map[string]string, error) {
	if upload == nil || store == nil || isNilInterface(store) || !r.SharedQuotaEnabled(upload.TenantID) || upload.ExpectedSizeBytes <= 0 {
		return "", nil, ErrInvalidUploadState
	}
	if _, err := storageauth.AuthorizeTenant(ctx, storageauth.ActionUploadInitiate, upload.TenantID); err != nil {
		return "", nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ttl = min(ttl, time.Until(upload.ExpiresAt))
	if ttl < time.Second {
		return "", nil, ErrInvalidUploadState
	}
	url, signed, err := store.PutPresignedURL(ctx, bucket, upload.Key, upload.ContentType, upload.ExpectedSizeBytes, ttl)
	if err != nil || url == "" || ctx.Err() != nil {
		return "", nil, ErrQuotaUnavailable
	}
	length, found := "", false
	for k, v := range signed {
		if strings.EqualFold(k, "Content-Length") {
			if found {
				return "", nil, ErrQuotaUnavailable
			}
			length, found = v, true
		}
	}
	if length != strconv.FormatInt(upload.ExpectedSizeBytes, 10) {
		return "", nil, ErrQuotaUnavailable
	}
	if err := r.markWriter(ctx, upload, signedWriter); err != nil {
		return "", nil, err
	}
	return url, signed, nil
}

// Serialize issuing a URL or starting a direct write with deletion. The
// marker survives request cancellation and crashes. A presign replay for
// the same immutable reservation never extends its expiry.
func (r *PostgresUploadLifecycle) markWriter(ctx context.Context, upload *Upload, kind string) error {
	ctx, tx, finish, err := r.begin(ctx, upload.TenantID)
	if err != nil {
		return ErrQuotaUnavailable
	}
	defer finish()
	row, err := getUploadForUpdate(ctx, tx, upload.TenantID, upload.ObjectID)
	if err != nil || row.State != UploadStatePending || row.ReservationState != ReservationStateReserved ||
		row.ExpectedSizeBytes != upload.ExpectedSizeBytes || row.Key != upload.Key || row.ConfigID != upload.ConfigID ||
		!row.ExpiresAt.Equal(upload.ExpiresAt) || !row.ExpiresAt.After(time.Now()) {
		return ErrInvalidUploadState
	}
	writer, _, err := uploadWriter(ctx, tx, row)
	if err != nil {
		return err
	}
	if writer == "" {
		if err := recordUploadTransition(ctx, tx, row.TenantID, row.ObjectID, UploadStatePending, UploadStatePending, kind, time.Now().UTC()); err != nil {
			return ErrQuotaUnavailable
		}
	} else if writer != signedWriter || kind != signedWriter {
		return ErrUploadBusy
	}
	if tx.Commit() != nil {
		return ErrQuotaUnavailable
	}
	return nil
}

// Upload row lock is held. Preserve a charge while an issued URL can still
// write, or a direct PUT could be in flight. Direct publication already
// requires the PUT to have returned and an independent read to have succeeded.
func uploadWriter(ctx context.Context, tx *sqlx.Tx, upload *Upload) (string, time.Time, error) {
	var kind string
	var started time.Time
	err := tx.QueryRowxContext(ctx, `SELECT reason_code, created_at FROM object_storage_upload_events
		WHERE tenant_id=$1 AND object_id=$2 AND reason_code IN ($3,$4)
		ORDER BY sequence LIMIT 1`, upload.TenantID, upload.ObjectID, signedWriter, directWriter).Scan(&kind, &started)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", time.Time{}, nil
	case err != nil:
		return "", time.Time{}, ErrQuotaUnavailable
	case kind == signedWriter:
		return kind, upload.ExpiresAt.Add(writerGrace), nil
	case upload.ReservationState == ReservationStateReserved:
		return kind, started.Add(directWriteTimeout + writerGrace), nil
	default:
		return kind, time.Time{}, nil
	}
}

// DeleteUploadBytes preserves the original delete contract outside the
// rollout. Inside it, a generic 404 or a lost DELETE reply is ambiguous.
// Require independent, key-specific absence before releasing a charge.
func DeleteUploadBytes(ctx context.Context, db *sqlx.DB, store ObjectStore, bucket string, upload *Upload) error {
	if upload == nil || store == nil || isNilInterface(store) {
		return ErrInvalidUploadState
	}
	if quotaFor(db, upload.TenantID) == nil {
		err := store.Delete(ctx, bucket, upload.Key)
		if IsCode(err, ErrorNotFound) {
			return nil
		}
		return err
	}
	if _, err := storageauth.AuthorizeTenant(ctx, storageauth.ActionObjectDelete, upload.TenantID); err != nil {
		return err
	}
	if upload.State != UploadStateDeleting || upload.Key == "" {
		return ErrInvalidUploadState
	}
	blob, err := RequireBlobPlane(store)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	_ = blob.Delete(ctx, bucket, upload.Key)
	reader, err := blob.Get(ctx, bucket, upload.Key)
	if reader != nil && reader.Body != nil {
		_ = reader.Body.Close()
	}
	var op *OperationError
	if reader == nil && ctx.Err() == nil && errors.As(err, &op) && op != nil &&
		op.Code == ErrorNotFound && op.HTTPStatus == 404 && op.ProviderCode == "NoSuchKey" {
		return nil
	}
	return NewOperationError("confirm deletion", ErrorUnavailable, true, "", 0)
}
