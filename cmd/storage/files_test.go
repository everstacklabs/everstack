package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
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
	statusRequests   []*storagev1.GetUploadStatusRequest
	status           *storagev1.StorageUpload
	listRequests     []*storagev1.ListObjectsRequest
	listResponse     func(*storagev1.ListObjectsRequest) *storagev1.ListObjectsResponse
	deletedObject    string
	usage            *storagev1.StorageUsage
}

func (h *fileStorageHandler) GetUploadStatus(_ context.Context, req *connect.Request[storagev1.GetUploadStatusRequest]) (*connect.Response[storagev1.GetUploadStatusResponse], error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.statusRequests = append(h.statusRequests, req.Msg)
	status := h.status
	if status == nil {
		status = &storagev1.StorageUpload{ObjectId: req.Msg.GetObjectId(), Filename: req.Msg.GetObjectId(), ExpectedSizeBytes: -1}
	}
	return connect.NewResponse(&storagev1.GetUploadStatusResponse{Upload: status}), nil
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

func TestFilesUploadEmptyFileUsesZeroLengthBody(t *testing.T) {
	var contentLength int64
	var transferEncoding []string
	uploadServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		contentLength = r.ContentLength
		transferEncoding = append([]string(nil), r.TransferEncoding...)
		if data, err := io.ReadAll(r.Body); err != nil || len(data) != 0 {
			t.Fatalf("body=%q err=%v", data, err)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(uploadServer.Close)

	handler := &fileStorageHandler{uploadURL: uploadServer.URL + "/put?signature=secret"}
	file := filepath.Join(t.TempDir(), "empty.bin")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := executeStorage(t, newStorageServer(t, handler).URL, nil, "files", "upload", file); err != nil {
		t.Fatal(err)
	}
	if contentLength != 0 || len(transferEncoding) != 0 {
		t.Fatalf("content length=%d transfer encoding=%v", contentLength, transferEncoding)
	}
}

func TestFilesUploadFailureDoesNotLeakPresignedURL(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	presignedURL := "http://" + listener.Addr().String() + "/put?X-Amz-Signature=do-not-leak"
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	handler := &fileStorageHandler{uploadURL: presignedURL}
	file := filepath.Join(t.TempDir(), "payload.bin")
	if err := os.WriteFile(file, []byte("payload"), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, err := executeStorage(t, newStorageServer(t, handler).URL, nil, "files", "upload", file)
	if err == nil || !strings.Contains(err.Error(), "transfer failed") {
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
		status:      &storagev1.StorageUpload{ObjectId: "object-1", Filename: "../../etc/passwd", ActualSizeBytes: 10},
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
	if len(handler.statusRequests) != 1 || handler.statusRequests[0].GetObjectId() != "object-1" || len(handler.listRequests) != 0 {
		t.Fatalf("status requests=%v list requests=%v", handler.statusRequests, handler.listRequests)
	}
	probe := filepath.Join(workingDirectory, "mode-probe")
	probeFile, err := os.OpenFile(probe, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o666)
	if err != nil {
		t.Fatal(err)
	}
	if err := probeFile.Close(); err != nil {
		t.Fatal(err)
	}
	wantMode, err := os.Stat(probe)
	if err != nil {
		t.Fatal(err)
	}
	downloadMode, err := os.Stat(filepath.Join(workingDirectory, "passwd"))
	if err != nil {
		t.Fatal(err)
	}
	if downloadMode.Mode().Perm() != wantMode.Mode().Perm() {
		t.Fatalf("download mode=%#o want=%#o", downloadMode.Mode().Perm(), wantMode.Mode().Perm())
	}
	if err := os.Remove(probe); err != nil {
		t.Fatal(err)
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

func TestFilesDownloadRefusesHostileAndWindowsReservedNames(t *testing.T) {
	for _, name := range []string{".env", "CON", "con.txt", "PRN.log", "AUX", "NUL.bin", "COM1.txt", "COM9", "LPT1", "LPT9.txt", "C:\\payload.txt", "bad:name", "line\nfeed", "escape\x1b[31m.txt"} {
		t.Run(strings.ReplaceAll(name, "/", "_"), func(t *testing.T) {
			handler := &fileStorageHandler{
				downloadURL: "https://storage.example.test/get?signature=secret",
				status:      &storagev1.StorageUpload{ObjectId: "object-unsafe", Filename: name, ActualSizeBytes: 1},
			}
			_, _, err := executeStorage(t, newStorageServer(t, handler).URL, nil, "files", "download", "object-unsafe")
			if err == nil || !strings.Contains(err.Error(), "unsafe filename") {
				t.Fatalf("name=%q err=%v", name, err)
			}
			if handler.downloadURLCalls != 0 {
				t.Fatalf("download URL requested for %q", name)
			}
		})
	}
}

func TestFilesDownloadRefusesUnsafeBaseName(t *testing.T) {
	handler := &fileStorageHandler{
		downloadURL: "https://storage.example.test/get?signature=secret",
		status:      &storagev1.StorageUpload{ObjectId: "object-unsafe", Filename: "..", ActualSizeBytes: 1},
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
		status:      &storagev1.StorageUpload{ObjectId: "object-2", Filename: "report.txt", ActualSizeBytes: 18},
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

func TestFilesDownloadStructuredOutputIncludesPathAndBytes(t *testing.T) {
	const body = "downloaded"
	digest := sha256.Sum256([]byte(body))
	downloadServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(downloadServer.Close)
	destination := filepath.Join(t.TempDir(), "result.bin")
	handler := &fileStorageHandler{
		downloadURL: downloadServer.URL,
		status: &storagev1.StorageUpload{
			ObjectId: "object-1", Filename: "result.bin", ActualSizeBytes: int64(len(body)), ActualChecksumSha256: hex.EncodeToString(digest[:]),
		},
	}
	stdout, _, err := executeStorage(t, newStorageServer(t, handler).URL, nil, "-o", "json", "files", "download", "object-1", "--to", destination)
	if err != nil {
		t.Fatal(err)
	}
	var result fileDownloadView
	if err := json.Unmarshal([]byte(stdout), &result); err != nil || result.ID != "object-1" || result.Path != destination || result.Bytes != int64(len(body)) {
		t.Fatalf("output=%q result=%+v err=%v", stdout, result, err)
	}
}

func TestFilesDownloadRejectsSizeAndChecksumMismatch(t *testing.T) {
	tests := []struct {
		name     string
		body     string
		size     int64
		checksum string
		want     string
	}{
		{name: "size cap", body: "too-long", size: 3, want: "size mismatch"},
		{name: "checksum", body: "payload", size: 7, checksum: strings.Repeat("0", 64), want: "checksum mismatch"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			downloadServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, tt.body)
			}))
			t.Cleanup(downloadServer.Close)
			directory := t.TempDir()
			destination := filepath.Join(directory, "payload.bin")
			handler := &fileStorageHandler{
				downloadURL: downloadServer.URL,
				status: &storagev1.StorageUpload{
					ObjectId: "object-1", Filename: "payload.bin", ActualSizeBytes: tt.size, ActualChecksumSha256: tt.checksum,
				},
			}
			_, _, err := executeStorage(t, newStorageServer(t, handler).URL, nil, "files", "download", "object-1", "--to", destination)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err=%v", err)
			}
			if _, statErr := os.Stat(destination); !os.IsNotExist(statErr) {
				t.Fatalf("destination exists after failure: %v", statErr)
			}
			entries, readErr := os.ReadDir(directory)
			if readErr != nil || len(entries) != 0 {
				t.Fatalf("entries=%v err=%v", entries, readErr)
			}
		})
	}
}

func TestFilesDownloadCancellationRemovesTemporaryFile(t *testing.T) {
	started := make(chan struct{})
	downloadServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		flusher := w.(http.Flusher)
		_, _ = io.WriteString(w, "part")
		flusher.Flush()
		close(started)
		<-r.Context().Done()
	}))
	t.Cleanup(downloadServer.Close)
	directory := t.TempDir()
	destination := filepath.Join(directory, "payload.bin")
	handler := &fileStorageHandler{downloadURL: downloadServer.URL, status: &storagev1.StorageUpload{ObjectId: "object-1", Filename: "payload.bin", ActualSizeBytes: 8}}
	server := newStorageServer(t, handler)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-started
		cancel()
	}()
	if _, _, err := executeStorageContext(t, ctx, server.URL, nil, "files", "download", "object-1", "--to", destination); err == nil {
		t.Fatal("expected cancellation error")
	}
	entries, err := os.ReadDir(directory)
	if err != nil || len(entries) != 0 {
		t.Fatalf("entries=%v err=%v", entries, err)
	}
}

func TestFilesDownloadNoForceDoesNotReplaceDestinationCreatedDuringTransfer(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	downloadServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		flusher := w.(http.Flusher)
		_, _ = io.WriteString(w, "new")
		flusher.Flush()
		close(started)
		<-release
	}))
	t.Cleanup(downloadServer.Close)
	directory := t.TempDir()
	destination := filepath.Join(directory, "payload.bin")
	handler := &fileStorageHandler{downloadURL: downloadServer.URL, status: &storagev1.StorageUpload{ObjectId: "object-1", Filename: "payload.bin", ActualSizeBytes: 3}}
	server := newStorageServer(t, handler)
	created := make(chan error, 1)
	go func() {
		<-started
		created <- os.WriteFile(destination, []byte("winner"), 0o600)
		close(release)
	}()
	_, _, err := executeStorage(t, server.URL, nil, "files", "download", "object-1", "--to", destination)
	if createErr := <-created; createErr != nil {
		t.Fatal(createErr)
	}
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("err=%v", err)
	}
	if err != nil && !strings.Contains(err.Error(), "already exists") {
		t.Fatal(err)
	}
	data, err := os.ReadFile(destination)
	if err != nil || string(data) != "winner" {
		t.Fatalf("destination=%q err=%v", data, err)
	}
}

func TestPresignedURLRequiresHTTPSExceptLoopback(t *testing.T) {
	for _, value := range []string{"http://localhost/object", "http://127.0.0.1/object", "http://[::1]/object", "https://storage.example.test/object"} {
		if _, err := validatePresignedURL(value); err != nil {
			t.Fatalf("validate %q: %v", value, err)
		}
	}
	if _, err := validatePresignedURL("http://storage.example.test/object?secret=value"); err == nil || !strings.Contains(err.Error(), "plain HTTP") || strings.Contains(err.Error(), "secret=value") {
		t.Fatalf("err=%v", err)
	}
	original, err := validatePresignedURL("http://localhost/object")
	if err != nil {
		t.Fatal(err)
	}
	redirect, err := http.NewRequest(http.MethodGet, "http://storage.example.test/object", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := transferRedirectPolicy(original)(redirect, []*http.Request{{URL: original}}); err == nil {
		t.Fatal("allowed a loopback presigned URL to redirect to non-loopback HTTP")
	}
}

func TestFilesDownloadIdleTimeoutNamesStageWithoutURL(t *testing.T) {
	downloadServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	t.Cleanup(downloadServer.Close)
	destination := filepath.Join(t.TempDir(), "payload.bin")
	cmd := newFilesDownloadCmd()
	cmd.SetContext(context.Background())
	err := downloadFileWithIdleTimeout(cmd, downloadServer.URL+"/get?secret=value", destination, -1, "", false, 20*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "timed out downloading data") || strings.Contains(err.Error(), "secret=value") {
		t.Fatalf("err=%v", err)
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
					NextPageToken: "2",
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
	if len(handler.listRequests) != 2 || handler.listRequests[0].GetPageSize() != 3 || handler.listRequests[1].GetPageSize() != 1 || handler.listRequests[1].GetPageToken() != "2" {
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
	jsonOut, _, err := executeStorage(t, newStorageServer(t, handler).URL, nil, "-o", "json", "files", "url", "object-1")
	if err != nil {
		t.Fatal(err)
	}
	var result fileURLView
	if err := json.Unmarshal([]byte(jsonOut), &result); err != nil || result.ID != "object-1" || result.URL != link || result.ExpiresInSeconds != 900 {
		t.Fatalf("output=%q result=%+v err=%v", jsonOut, result, err)
	}
}
