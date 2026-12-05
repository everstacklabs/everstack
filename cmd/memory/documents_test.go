package memory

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
	memorypb "github.com/everstacklabs/everstack/pkg/grpc/everstack/memory/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/memory/v1/memorypbconnect"
	"github.com/spf13/cobra"
)

type documentsHandler struct {
	memorypbconnect.UnimplementedMemoryServiceHandler
	deleted *memorypb.DeleteDocumentRequest
}

func (h *documentsHandler) DeleteDocument(_ context.Context, req *connect.Request[memorypb.DeleteDocumentRequest]) (*connect.Response[memorypb.DeleteDocumentResponse], error) {
	h.deleted = req.Msg
	return connect.NewResponse(&memorypb.DeleteDocumentResponse{Success: true}), nil
}

func TestDocumentsDeleteRequiresConfirmationAndPrintsTableAndJSON(t *testing.T) {
	handler := &documentsHandler{}
	server := newDocumentsServer(t, handler)
	withClosedMemoryStdin(t, func() {
		_, err := executeMemory(t, server.URL, "documents", "delete", "support", "doc-1")
		if err == nil || !strings.Contains(err.Error(), "cancelled") {
			t.Fatalf("delete without confirmation error = %v", err)
		}
	})
	if handler.deleted != nil {
		t.Fatalf("delete ran without confirmation: %+v", handler.deleted)
	}
	out, err := executeMemory(t, server.URL, "--yes", "documents", "delete", "support", "doc-1")
	if err != nil || !strings.Contains(out, "DOCUMENT ID") || !strings.Contains(out, "doc-1") {
		t.Fatalf("table output = %s, err = %v", out, err)
	}
	jsonOut, err := executeMemory(t, server.URL, "-o", "json", "--yes", "documents", "delete", "support", "doc-1")
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(jsonOut), &decoded); err != nil || decoded["collection"] != "support" || decoded["document_id"] != "doc-1" || decoded["deleted"] != true {
		t.Fatalf("JSON output = %s, err = %v", jsonOut, err)
	}
	if handler.deleted.GetCollectionName() != "support" || handler.deleted.GetDocumentId() != "doc-1" {
		t.Fatalf("delete request = %+v", handler.deleted)
	}
}

func newDocumentsServer(t *testing.T, handler memorypbconnect.MemoryServiceHandler) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	path, connectHandler := memorypbconnect.NewMemoryServiceHandler(handler)
	mux.Handle(path, connectHandler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func executeMemory(t *testing.T, apiURL string, args ...string) (string, error) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_API_URL", "")
	t.Setenv("EVS_API_KEY", "")
	t.Setenv("EVS_OUTPUT", "")
	root := &cobra.Command{Use: "evs", SilenceUsage: true, SilenceErrors: true}
	cmdutil.AddGlobalFlags(root)
	root.AddCommand(New())
	root.SetArgs(append([]string{"--api-url", apiURL, "--api-key", "test-key", "memory"}, args...))
	var output bytes.Buffer
	root.SetOut(&output)
	root.SetErr(&output)
	err := root.ExecuteContext(context.Background())
	return output.String(), err
}

func withClosedMemoryStdin(t *testing.T, run func()) {
	t.Helper()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := write.Close(); err != nil {
		t.Fatal(err)
	}
	original := os.Stdin
	os.Stdin = read
	t.Cleanup(func() {
		os.Stdin = original
		_ = read.Close()
	})
	run()
	os.Stdin = original
}
