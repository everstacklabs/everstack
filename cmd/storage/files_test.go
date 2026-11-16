package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	storagev1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/storage/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/storage/v1/storageconnect"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type fileStorageHandler struct {
	storageconnect.UnimplementedObjectStorageServiceHandler

	mu               sync.Mutex
	uploadURL        string
	uploadHeaders    map[string]string
	uploadRequest    *storagev1.GetPresignedUploadURLRequest
	completeRequest  *storagev1.CompleteUploadRequest
	downloadURL      string
	downloadExpiry   int64
	downloadURLCalls int
	listRequests     []*storagev1.ListObjectsRequest
	listResponse     func(*storagev1.ListObjectsRequest) *storagev1.ListObjectsResponse
	deletedObject    string
	usage            *storagev1.StorageUsage
}

func (h *fileStorageHandler) GetPresignedUploadURL(_ context.Context, req *connect.Request[storagev1.GetPresignedUploadURLRequest]) (*connect.Response[storagev1.GetPresignedUploadURLResponse], error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.uploadRequest = req.Msg
	return connect.NewResponse(&storagev1.GetPresignedUploadURLResponse{
		UploadUrl:        h.uploadURL,
		ObjectId:         "object-uploaded",
		Headers:          h.uploadHeaders,
		ExpiresInSeconds: 900,
		State:            storagev1.UploadState_UPLOAD_STATE_PENDING,
	}), nil
}

func (h *fileStorageHandler) CompleteUpload(_ context.Context, req *connect.Request[storagev1.CompleteUploadRequest]) (*connect.Response[storagev1.CompleteUploadResponse], error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.completeRequest = req.Msg
	return connect.NewResponse(&storagev1.CompleteUploadResponse{
		Object: &storagev1.StorageObject{
			Id:        req.Msg.GetObjectId(),
			Filename:  "payload.txt",
			SizeBytes: req.Msg.GetSizeBytes(),
			Purpose:   storagev1.ObjectPurpose_OBJECT_PURPOSE_UPLOAD,
		},
		State: storagev1.UploadState_UPLOAD_STATE_READY,
	}), nil
}

func (h *fileStorageHandler) GetPresignedDownloadURL(_ context.Context, _ *connect.Request[storagev1.GetPresignedDownloadURLRequest]) (*connect.Response[storagev1.GetPresignedDownloadURLResponse], error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.downloadURLCalls++
	return connect.NewResponse(&storagev1.GetPresignedDownloadURLResponse{
		DownloadUrl:      h.downloadURL,
		ExpiresInSeconds: h.downloadExpiry,
	}), nil
}

func (h *fileStorageHandler) ListObjects(_ context.Context, req *connect.Request[storagev1.ListObjectsRequest]) (*connect.Response[storagev1.ListObjectsResponse], error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	copyRequest := &storagev1.ListObjectsRequest{
		TenantId:      req.Msg.GetTenantId(),
		Purpose:       req.Msg.GetPurpose(),
		ReferenceId:   req.Msg.GetReferenceId(),
		ReferenceType: req.Msg.GetReferenceType(),
		PageSize:      req.Msg.GetPageSize(),
		PageToken:     req.Msg.GetPageToken(),
	}
	h.listRequests = append(h.listRequests, copyRequest)
	if h.listResponse == nil {
		return connect.NewResponse(&storagev1.ListObjectsResponse{}), nil
	}
	return connect.NewResponse(h.listResponse(req.Msg)), nil
}

func (h *fileStorageHandler) DeleteObject(_ context.Context, req *connect.Request[storagev1.DeleteObjectRequest]) (*connect.Response[storagev1.DeleteObjectResponse], error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.deletedObject = req.Msg.GetObjectId()
	return connect.NewResponse(&storagev1.DeleteObjectResponse{State: storagev1.UploadState_UPLOAD_STATE_DELETED}), nil
}

func (h *fileStorageHandler) GetStorageUsage(context.Context, *connect.Request[storagev1.GetStorageUsageRequest]) (*connect.Response[storagev1.GetStorageUsageResponse], error) {
	return connect.NewResponse(&storagev1.GetStorageUsageResponse{Usage: h.usage}), nil
}

func TestFilesUploadSendsChecksumSizeHeadersAndCompletes(t *testing.T) {
	content := "storage payload\n"
	wantDigest := sha256.Sum256([]byte(content))
	var method, header, body string
	uploadServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method = r.Method
		header = r.Header.Get("x-upload-token")
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		body = string(data)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(uploadServer.Close)

	handler := &fileStorageHandler{
		uploadURL:     uploadServer.URL + "/put?signature=secret",
		uploadHeaders: map[string]string{"x-upload-token": "expected"},
	}
	server := newStorageServer(t, handler)
	file := filepath.Join(t.TempDir(), "payload.txt")
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, err := executeStorage(t, server.URL, nil, "files", "upload", file, "--purpose", "dataset", "--storage", "storage-1")
	if err != nil {
		t.Fatalf("stdout=%q stderr=%q err=%v", stdout, stderr, err)
	}
	digest := hex.EncodeToString(wantDigest[:])
	if handler.uploadRequest.GetExpectedChecksumSha256() != digest || handler.uploadRequest.GetSizeBytes() != int64(len(content)) {
		t.Fatalf("upload request=%v", handler.uploadRequest)
	}
	if handler.uploadRequest.GetPurpose() != storagev1.ObjectPurpose_OBJECT_PURPOSE_DATASET || handler.uploadRequest.GetConfigId() != "storage-1" || handler.uploadRequest.GetIdempotencyKey() == "" {
		t.Fatalf("upload request=%v", handler.uploadRequest)
	}
	if handler.completeRequest.GetChecksumSha256() != digest || handler.completeRequest.GetSizeBytes() != int64(len(content)) || handler.completeRequest.GetObjectId() != "object-uploaded" {
		t.Fatalf("complete request=%v", handler.completeRequest)
	}
	if method != http.MethodPut || header != "expected" || body != content {
		t.Fatalf("method=%q header=%q body=%q", method, header, body)
	}
	if !strings.Contains(stdout, "Uploaded payload.txt (16 B) as object-uploaded") {
		t.Fatalf("stdout=%q", stdout)
	}
}

func TestFilesUploadFailureDoesNotLeakPresignedURL(t *testing.T) {
	uploadServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(uploadServer.Close)
	presignedURL := uploadServer.URL + "/put?X-Amz-Signature=do-not-leak"
	handler := &fileStorageHandler{uploadURL: presignedURL}
	file := filepath.Join(t.TempDir(), "payload.bin")
	if err := os.WriteFile(file, []byte("payload"), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, err := executeStorage(t, newStorageServer(t, handler).URL, nil, "files", "upload", file)
	if err == nil || !strings.Contains(err.Error(), "403 Forbidden") {
		t.Fatalf("err=%v", err)
	}
	if strings.Contains(stdout+stderr+err.Error(), presignedURL) || strings.Contains(stdout+stderr+err.Error(), "do-not-leak") {
		t.Fatalf("presigned URL leaked: stdout=%q stderr=%q err=%v", stdout, stderr, err)
	}
	if handler.completeRequest != nil {
		t.Fatalf("completion called after failed upload: %v", handler.completeRequest)
	}
}

func TestFilesDownloadUsesSafeBaseNameAndRefusesOverwrite(t *testing.T) {
	downloadServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "downloaded")
	}))
	t.Cleanup(downloadServer.Close)
	handler := &fileStorageHandler{
		downloadURL: downloadServer.URL + "/get?signature=secret",
		listResponse: func(*storagev1.ListObjectsRequest) *storagev1.ListObjectsResponse {
			return &storagev1.ListObjectsResponse{Objects: []*storagev1.StorageObject{{Id: "object-1", Filename: "../../etc/passwd", SizeBytes: 10}}}
		},
	}
	workingDirectory := t.TempDir()
	t.Chdir(workingDirectory)
	stdout, _, err := executeStorage(t, newStorageServer(t, handler).URL, nil, "files", "download", "object-1")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(workingDirectory, "passwd"))
	if err != nil || string(data) != "downloaded" {
		t.Fatalf("data=%q err=%v", data, err)
	}
	if !strings.Contains(stdout, "Downloaded object-1 to passwd") {
		t.Fatalf("stdout=%q", stdout)
	}
	_, _, err = executeStorage(t, newStorageServer(t, handler).URL, nil, "files", "download", "object-1")
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("err=%v", err)
	}
	data, readErr := os.ReadFile(filepath.Join(workingDirectory, "passwd"))
	if readErr != nil || string(data) != "downloaded" {
		t.Fatalf("overwrite changed destination: data=%q err=%v", data, readErr)
	}
}

func TestFilesDownloadRefusesUnsafeBaseName(t *testing.T) {
	handler := &fileStorageHandler{
		downloadURL: "https://storage.example.test/get?signature=secret",
		listResponse: func(*storagev1.ListObjectsRequest) *storagev1.ListObjectsResponse {
			return &storagev1.ListObjectsResponse{Objects: []*storagev1.StorageObject{{Id: "object-unsafe", Filename: ".."}}}
		},
	}
	_, _, err := executeStorage(t, newStorageServer(t, handler).URL, nil, "files", "download", "object-unsafe")
	if err == nil || !strings.Contains(err.Error(), "unsafe filename") {
		t.Fatalf("err=%v", err)
	}
	if handler.downloadURLCalls != 0 {
		t.Fatalf("download URL requested for unsafe filename")
	}
}

func TestFilesDownloadIsAtomicOnFailure(t *testing.T) {
	downloadServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "10")
		_, _ = io.WriteString(w, "bad")
	}))
	t.Cleanup(downloadServer.Close)
	handler := &fileStorageHandler{downloadURL: downloadServer.URL + "/get?signature=secret"}
	directory := t.TempDir()
	destination := filepath.Join(directory, "existing.bin")
	if err := os.WriteFile(destination, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := executeStorage(t, newStorageServer(t, handler).URL, nil, "files", "download", "object-1", "--to", destination, "--force")
	if err == nil {
		t.Fatal("expected download failure")
	}
	data, readErr := os.ReadFile(destination)
	if readErr != nil || string(data) != "original" {
		t.Fatalf("destination=%q err=%v", data, readErr)
	}
	entries, readDirErr := os.ReadDir(directory)
	if readDirErr != nil || len(entries) != 1 {
		t.Fatalf("entries=%v err=%v", entries, readDirErr)
	}
}

func TestFilesDownloadToDirectory(t *testing.T) {
	downloadServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "directory download")
	}))
	t.Cleanup(downloadServer.Close)
	handler := &fileStorageHandler{
		downloadURL: downloadServer.URL,
		listResponse: func(*storagev1.ListObjectsRequest) *storagev1.ListObjectsResponse {
			return &storagev1.ListObjectsResponse{Objects: []*storagev1.StorageObject{{Id: "object-2", Filename: "report.txt", SizeBytes: 18}}}
		},
	}
	directory := t.TempDir()
	_, _, err := executeStorage(t, newStorageServer(t, handler).URL, nil, "files", "download", "object-2", "--to", directory)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(directory, "report.txt"))
	if err != nil || string(data) != "directory download" {
		t.Fatalf("data=%q err=%v", data, err)
	}
}

func TestFilesListPaginatesToLimit(t *testing.T) {
	created := timestamppb.New(time.Date(2026, time.November, 16, 12, 0, 0, 0, time.UTC))
	handler := &fileStorageHandler{
		listResponse: func(req *storagev1.ListObjectsRequest) *storagev1.ListObjectsResponse {
			if req.GetPageToken() == "" {
				return &storagev1.ListObjectsResponse{
					Objects: []*storagev1.StorageObject{
						{Id: "object-1", Filename: "one.txt", SizeBytes: 1024, ContentType: "text/plain", Purpose: storagev1.ObjectPurpose_OBJECT_PURPOSE_EVAL_RESULT, CreatedAt: created},
						{Id: "object-2", Filename: "two.txt", SizeBytes: 2048, ContentType: "text/plain", Purpose: storagev1.ObjectPurpose_OBJECT_PURPOSE_EVAL_RESULT, CreatedAt: created},
					},
					NextPageToken: "page-2",
				}
			}
			return &storagev1.ListObjectsResponse{Objects: []*storagev1.StorageObject{
				{Id: "object-3", Filename: "three.txt", SizeBytes: 3, Purpose: storagev1.ObjectPurpose_OBJECT_PURPOSE_EVAL_RESULT},
				{Id: "object-4", Filename: "four.txt", SizeBytes: 4, Purpose: storagev1.ObjectPurpose_OBJECT_PURPOSE_EVAL_RESULT},
			}}
		},
	}
	stdout, _, err := executeStorage(t, newStorageServer(t, handler).URL, nil, "files", "list", "--purpose", "eval-result", "--limit", "3")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout, "object-1") || !strings.Contains(stdout, "object-3") || strings.Contains(stdout, "object-4") || !strings.Contains(stdout, "1.0 KiB") {
		t.Fatalf("stdout=%q", stdout)
	}
	if len(handler.listRequests) != 2 || handler.listRequests[0].GetPageSize() != 3 || handler.listRequests[1].GetPageSize() != 1 || handler.listRequests[1].GetPageToken() != "page-2" {
		t.Fatalf("requests=%v", handler.listRequests)
	}
	if handler.listRequests[0].GetPurpose() != storagev1.ObjectPurpose_OBJECT_PURPOSE_EVAL_RESULT {
		t.Fatalf("purpose=%v", handler.listRequests[0].GetPurpose())
	}

	jsonOutput, _, err := executeStorage(t, newStorageServer(t, handler).URL, nil, "-o", "json", "files", "list", "--limit", "1")
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]json.RawMessage
	if err := json.Unmarshal([]byte(jsonOutput), &decoded); err != nil || decoded["objects"] == nil {
		t.Fatalf("json=%q err=%v", jsonOutput, err)
	}
}

func TestFilesDeleteRequiresConfirmation(t *testing.T) {
	handler := &fileStorageHandler{}
	server := newStorageServer(t, handler)
	original := os.Stdin
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	_, _ = writer.WriteString("n\n")
	_ = writer.Close()
	os.Stdin = reader
	_, _, commandErr := executeStorage(t, server.URL, nil, "files", "delete", "object-1")
	os.Stdin = original
	_ = reader.Close()
	if commandErr == nil || handler.deletedObject != "" {
		t.Fatalf("err=%v deleted=%q", commandErr, handler.deletedObject)
	}
	if _, _, err := executeStorage(t, server.URL, nil, "--yes", "files", "delete", "object-1"); err != nil {
		t.Fatal(err)
	}
	if handler.deletedObject != "object-1" {
		t.Fatalf("deleted=%q", handler.deletedObject)
	}
}

func TestStorageUsageTableAndJSON(t *testing.T) {
	handler := &fileStorageHandler{usage: &storagev1.StorageUsage{
		TenantId:            "tenant-1",
		TotalBytes:          1536,
		ObjectCount:         3,
		QuotaBytes:          4096,
		ReservedBytes:       512,
		ReservedObjectCount: 1,
		UpdatedAt:           timestamppb.New(time.Date(2026, time.November, 16, 12, 0, 0, 0, time.UTC)),
	}}
	server := newStorageServer(t, handler)
	stdout, _, err := executeStorage(t, server.URL, nil, "usage")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"1.5 KiB", "512 B", "4.0 KiB", "3"} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("stdout=%q missing %q", stdout, want)
		}
	}
	jsonOutput, _, err := executeStorage(t, server.URL, nil, "-o", "json", "usage")
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(jsonOutput), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["total_bytes"] != float64(1536) || decoded["reserved_object_count"] != float64(1) {
		t.Fatalf("json=%s", jsonOutput)
	}
}

func TestFilesURLPrintsLinkAndWarning(t *testing.T) {
	link := "https://storage.example.test/get?signature=deliberate"
	handler := &fileStorageHandler{downloadURL: link, downloadExpiry: 900}
	stdout, stderr, err := executeStorage(t, newStorageServer(t, handler).URL, nil, "files", "url", "object-1")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(stdout) != link || !strings.Contains(stderr, "15m0s") || !strings.Contains(stderr, "anyone with the link") {
		t.Fatalf("stdout=%q stderr=%q", stdout, stderr)
	}
}
