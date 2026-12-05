package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	storagev1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/storage/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/storage/v1/storageconnect"
	"github.com/spf13/cobra"
)

type storageHandler struct {
	storageconnect.UnimplementedObjectStorageServiceHandler
	empty      bool
	configured *storagev1.ConfigureStorageRequest
	deleted    string
}

func (h *storageHandler) ListStorageConfigs(context.Context, *connect.Request[storagev1.ListStorageConfigsRequest]) (*connect.Response[storagev1.ListStorageConfigsResponse], error) {
	if h.empty {
		return connect.NewResponse(&storagev1.ListStorageConfigsResponse{}), nil
	}
	return connect.NewResponse(&storagev1.ListStorageConfigsResponse{Configs: []*storagev1.StorageConfig{{Id: "storage-1", Provider: storagev1.StorageProvider_STORAGE_PROVIDER_S3, Bucket: "company-ai", Region: "eu-west-1", IsDefault: true, Enabled: true}}}), nil
}

func (h *storageHandler) ConfigureStorage(_ context.Context, req *connect.Request[storagev1.ConfigureStorageRequest]) (*connect.Response[storagev1.ConfigureStorageResponse], error) {
	h.configured = req.Msg
	return connect.NewResponse(&storagev1.ConfigureStorageResponse{Config: &storagev1.StorageConfig{Id: "storage-new", Provider: req.Msg.GetProvider(), Bucket: req.Msg.GetBucket(), Region: req.Msg.GetRegion(), IsDefault: req.Msg.GetIsDefault(), Enabled: true}}), nil
}

func (h *storageHandler) DeleteStorageConfig(_ context.Context, req *connect.Request[storagev1.DeleteStorageConfigRequest]) (*connect.Response[storagev1.DeleteStorageConfigResponse], error) {
	h.deleted = req.Msg.GetConfigId()
	return connect.NewResponse(&storagev1.DeleteStorageConfigResponse{}), nil
}

func TestListJSONAndEmptyState(t *testing.T) {
	server := newStorageServer(t, &storageHandler{})
	output, _, err := executeStorage(t, server.URL, nil, "list")
	if err != nil || !strings.Contains(output, "storage-1") {
		t.Fatalf("output=%q err=%v", output, err)
	}
	jsonOutput, _, err := executeStorage(t, server.URL, nil, "-o", "json", "list")
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(jsonOutput), &decoded); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(jsonOutput), "access_key") || strings.Contains(strings.ToLower(jsonOutput), "secret") {
		t.Fatalf("credentials leaked: %s", jsonOutput)
	}
	empty, _, err := executeStorage(t, newStorageServer(t, &storageHandler{empty: true}).URL, nil, "list")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(empty, "evs storage configure") {
		t.Fatalf("empty=%q", empty)
	}
}

func TestConfigureReadsCredentialsFromStdinAndMasksOutput(t *testing.T) {
	handler := &storageHandler{}
	secret := `{"access_key_id":"access-secret","secret_access_key":"top-secret"}`
	output, stderr, err := executeStorage(t, newStorageServer(t, handler).URL, strings.NewReader(secret), "-o", "json", "configure", "s3", "--bucket", "company-ai", "--region", "eu-west-1", "--default")
	if err != nil {
		t.Fatal(err)
	}
	if handler.configured.GetAccessKeyId() != "access-secret" || handler.configured.GetSecretAccessKey() != "top-secret" || !handler.configured.GetIsDefault() {
		t.Fatalf("request=%v", handler.configured)
	}
	if strings.Contains(output+stderr, "access-secret") || strings.Contains(output+stderr, "top-secret") {
		t.Fatalf("secret leaked: %q %q", output, stderr)
	}
}

func TestDeleteRequiresConfirmationAndHonorsYes(t *testing.T) {
	handler := &storageHandler{}
	server := newStorageServer(t, handler)
	original := os.Stdin
	reader, writer, _ := os.Pipe()
	_, _ = writer.WriteString("n\n")
	writer.Close()
	os.Stdin = reader
	_, _, err := executeStorage(t, server.URL, nil, "delete", "storage-1")
	os.Stdin = original
	reader.Close()
	if err == nil || handler.deleted != "" {
		t.Fatalf("err=%v deleted=%q", err, handler.deleted)
	}
	if _, _, err := executeStorage(t, server.URL, nil, "--yes", "delete", "storage-1"); err != nil {
		t.Fatal(err)
	}
	if handler.deleted != "storage-1" {
		t.Fatalf("deleted=%q", handler.deleted)
	}
}

func newStorageServer(t *testing.T, handler storageconnect.ObjectStorageServiceHandler) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	path, connectHandler := storageconnect.NewObjectStorageServiceHandler(handler)
	mux.Handle(path, connectHandler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func executeStorage(t *testing.T, apiURL string, input *strings.Reader, args ...string) (string, string, error) {
	return executeStorageContext(t, context.Background(), apiURL, input, args...)
}

func executeStorageContext(t *testing.T, ctx context.Context, apiURL string, input *strings.Reader, args ...string) (string, string, error) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	root := &cobra.Command{Use: "evs"}
	cmdutil.AddGlobalFlags(root)
	root.AddCommand(New())
	root.SetArgs(append([]string{"--api-url", apiURL, "--api-key", "test", "--tenant-id", "tenant-1", "storage"}, args...))
	if input != nil {
		root.SetIn(input)
	}
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	err := root.ExecuteContext(ctx)
	return stdout.String(), stderr.String(), err
}
