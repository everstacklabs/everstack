package v1

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/storageauth"
	storagepb "github.com/everstacklabs/everstack/pkg/grpc/everstack/storage/v1"
	"github.com/jmoiron/sqlx"
)

func TestGetUploadStatusReturnsCurrentStateAndTransitionHistory(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer rawDB.Close()
	db := sqlx.NewDb(rawDB, "sqlmock")

	now := time.Date(2026, time.August, 11, 11, 0, 0, 0, time.UTC)
	retryAt := now.Add(time.Minute)
	uploadColumns := []string{
		"id", "tenant_id", "config_id", "key", "filename", "content_type",
		"expected_size_bytes", "expected_checksum_sha256", "actual_size_bytes",
		"actual_checksum_sha256", "purpose", "reference_id", "reference_type",
		"metadata", "idempotency_key", "request_fingerprint", "state",
		"reservation_state", "last_error_code", "attempt_count", "last_error_at",
		"next_attempt_at", "multipart_upload_id", "expires_at", "created_at", "updated_at",
	}
	mock.ExpectQuery("SELECT .* FROM object_storage_uploads WHERE tenant_id").WillReturnRows(
		sqlmock.NewRows(uploadColumns).AddRow(
			"object-1", "tenant-1", "config-1", "tenants/tenant-1/upload/object-1/report.txt",
			"report.txt", "text/plain", int64(256), "", int64(256), "", "upload", "", "",
			[]byte(`{}`), "request-1", "fingerprint-1", "quarantined", "reserved",
			"checksum_mismatch", int64(1), now, retryAt, "", now.Add(time.Hour), now.Add(-time.Minute), now,
		),
	)
	mock.ExpectQuery("SELECT sequence, tenant_id, object_id, from_state, to_state, reason_code, created_at").
		WillReturnRows(
			sqlmock.NewRows([]string{
				"sequence", "tenant_id", "object_id", "from_state", "to_state", "reason_code", "created_at",
			}).
				AddRow(int64(1), "tenant-1", "object-1", "", "pending", "initiated", now.Add(-2*time.Minute)).
				AddRow(int64(2), "tenant-1", "object-1", "verifying", "quarantined", "checksum_mismatch", now),
		)

	server := CreateServerWithSecurityDeps(context.Background(), nil, db, nil, nil)
	ctx := storageauth.WithSystemPrincipal(context.Background(), "tenant-1")
	response, err := server.GetUploadStatus(ctx, connect.NewRequest(&storagepb.GetUploadStatusRequest{
		TenantId: "tenant-1",
		ObjectId: "object-1",
	}))
	if err != nil {
		t.Fatalf("GetUploadStatus() error = %v", err)
	}
	if response.Msg.GetUpload().GetState() != storagepb.UploadState_UPLOAD_STATE_QUARANTINED {
		t.Fatalf("upload state = %v, want quarantined", response.Msg.GetUpload().GetState())
	}
	if got := response.Msg.GetUpload().GetLastErrorCode(); got != "checksum_mismatch" {
		t.Fatalf("last error = %q, want checksum_mismatch", got)
	}
	transitions := response.Msg.GetUpload().GetTransitions()
	if len(transitions) != 2 || transitions[1].GetReasonCode() != "checksum_mismatch" {
		t.Fatalf("transitions = %+v, want visible verification failure", transitions)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
