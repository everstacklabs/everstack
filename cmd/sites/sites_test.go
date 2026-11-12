package sites

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	hostingv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/hosting/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/hosting/v1/hostingconnect"
	"github.com/spf13/cobra"
)

type sitesHandler struct {
	hostingconnect.UnimplementedSitesServiceHandler
	baseURL   string
	empty     bool
	published *hostingv1.PublishSiteRequest
	finalized *hostingv1.FinalizeSiteRequest
	deleted   string
	mu        sync.Mutex
	uploaded  []string
}

func (h *sitesHandler) PublishSite(_ context.Context, req *connect.Request[hostingv1.PublishSiteRequest]) (*connect.Response[hostingv1.PublishSiteResponse], error) {
	h.published = req.Msg
	uploads := make([]*hostingv1.FileUpload, 0, len(req.Msg.GetFiles()))
	for _, file := range req.Msg.GetFiles() {
		uploads = append(uploads, &hostingv1.FileUpload{Path: file.GetPath(), UploadUrl: h.baseURL + "/upload/" + file.GetPath(), Headers: map[string]string{"x-upload-test": "yes"}})
	}
}

func (h *sitesHandler) FinalizeSite(_ context.Context, req *connect.Request[hostingv1.FinalizeSiteRequest]) (*connect.Response[hostingv1.FinalizeSiteResponse], error) {
	h.finalized = req.Msg
	return connect.NewResponse(&hostingv1.FinalizeSiteResponse{Slug: "docs", Version: 2, Url: "https://docs.evs.run"}), nil
}

func (h *sitesHandler) ListSites(context.Context, *connect.Request[hostingv1.ListSitesRequest]) (*connect.Response[hostingv1.ListSitesResponse], error) {
	if h.empty {
		return connect.NewResponse(&hostingv1.ListSitesResponse{}), nil
	}
	return connect.NewResponse(&hostingv1.ListSitesResponse{Sites: []*hostingv1.Site{{Id: "site-1", Slug: "docs", Url: "https://docs.evs.run", Status: hostingv1.SiteStatus_SITE_STATUS_ACTIVE, Access: hostingv1.SiteAccess_SITE_ACCESS_PUBLIC, CurrentVersion: 2, FileCount: 2}}}), nil
}

func (h *sitesHandler) GetSite(context.Context, *connect.Request[hostingv1.GetSiteRequest]) (*connect.Response[hostingv1.GetSiteResponse], error) {
	return connect.NewResponse(&hostingv1.GetSiteResponse{Site: &hostingv1.Site{Id: "site-1", Slug: "docs", Url: "https://docs.evs.run", Status: hostingv1.SiteStatus_SITE_STATUS_ACTIVE}}), nil
}

func (h *sitesHandler) DeleteSite(_ context.Context, req *connect.Request[hostingv1.DeleteSiteRequest]) (*connect.Response[hostingv1.DeleteSiteResponse], error) {
	h.deleted = req.Msg.GetSlug()
	return connect.NewResponse(&hostingv1.DeleteSiteResponse{}), nil
}

func (h *sitesHandler) GetHostingCapabilities(context.Context, *connect.Request[hostingv1.HostingCapabilitiesRequest]) (*connect.Response[hostingv1.HostingCapabilitiesResponse], error) {
	return connect.NewResponse(&hostingv1.HostingCapabilitiesResponse{HostingEnabled: true, BaseDomain: "evs.run"}), nil
}

func TestPublishUploadsOnlyIncludedFilesAndFinalizes(t *testing.T) {
	handler := &sitesHandler{}
	server := newSitesServer(t, handler)
	handler.baseURL = server.URL
	dir := t.TempDir()
	writeTestFile(t, dir, "index.html", "<h1>Hello</h1>")
	writeTestFile(t, dir, "assets/app.js", "console.log('ok')")
	writeTestFile(t, dir, "ignored.txt", "ignore")
	writeTestFile(t, dir, ".gitignore", "ignored.txt\n")
	output, _, err := executeSites(t, server.URL, "publish", dir, "--name", "docs")
	if err != nil {
		t.Fatal(err)
	}
	paths := manifestPaths(handler.published.GetFiles())
	if strings.Join(paths, ",") != "assets/app.js,index.html" {
		t.Fatalf("manifest=%v", paths)
	}
	handler.mu.Lock()
	uploaded := append([]string(nil), handler.uploaded...)
	handler.mu.Unlock()
	sort.Strings(uploaded)
	if strings.Join(uploaded, ",") != "assets/app.js,index.html" {
		t.Fatalf("uploaded=%v", uploaded)
	}
	if handler.finalized.GetFinalizeToken() != "finalize-token" || !strings.Contains(output, "https://docs.evs.run") {
		t.Fatalf("finalized=%v output=%q", handler.finalized, output)
	}
}

func TestPublishRefusesObviousSecrets(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "index.html", "ok")
	writeTestFile(t, dir, ".env", "SECRET=value")
	_, _, err := executeSites(t, newSitesServer(t, &sitesHandler{}).URL, "publish", dir)
	if err == nil || !strings.Contains(err.Error(), ".env") {
		t.Fatalf("err=%v", err)
	}
}

func TestListGetEmptyAndJSON(t *testing.T) {
	server := newSitesServer(t, &sitesHandler{})
	output, _, err := executeSites(t, server.URL, "list")
	if err != nil || !strings.Contains(output, "docs") {
		t.Fatalf("output=%q err=%v", output, err)
	}
	jsonOutput, _, err := executeSites(t, server.URL, "-o", "json", "get", "docs")
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(jsonOutput), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["name"] != "docs" {
		t.Fatalf("json=%s", jsonOutput)
	}
	empty, _, err := executeSites(t, newSitesServer(t, &sitesHandler{empty: true}).URL, "list")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(empty, "evs sites publish") {
		t.Fatalf("empty=%q", empty)
	}
}

func TestDeleteRequiresConfirmationAndHonorsYes(t *testing.T) {
	handler := &sitesHandler{}
	server := newSitesServer(t, handler)
	original := os.Stdin
	reader, writer, _ := os.Pipe()
	_, _ = writer.WriteString("n\n")
	writer.Close()
	os.Stdin = reader
	_, _, err := executeSites(t, server.URL, "delete", "docs")
	os.Stdin = original
	reader.Close()
	if err == nil || handler.deleted != "" {
		t.Fatalf("err=%v deleted=%q", err, handler.deleted)
	}
	if _, _, err := executeSites(t, server.URL, "--yes", "delete", "docs"); err != nil {
		t.Fatal(err)
	}
	if handler.deleted != "docs" {
		t.Fatalf("deleted=%q", handler.deleted)
	}
}

func newSitesServer(t *testing.T, handler *sitesHandler) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	path, connectHandler := hostingconnect.NewSitesServiceHandler(handler)
	mux.Handle(path, connectHandler)
	mux.HandleFunc("/upload/", func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodPut || req.Header.Get("x-upload-test") != "yes" {
			http.Error(w, "bad upload", http.StatusBadRequest)
			return
		}
		body, _ := io.ReadAll(req.Body)
		if len(body) == 0 {
			http.Error(w, "empty", http.StatusBadRequest)
			return
		}
		relative := strings.TrimPrefix(req.URL.Path, "/upload/")
		handler.mu.Lock()
		handler.uploaded = append(handler.uploaded, relative)
		handler.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func executeSites(t *testing.T, apiURL string, args ...string) (string, string, error) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	root := &cobra.Command{Use: "evs"}
	cmdutil.AddGlobalFlags(root)
	root.AddCommand(New())
	root.SetArgs(append([]string{"--api-url", apiURL, "--api-key", "test", "sites"}, args...))
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	err := root.Execute()
	return stdout.String(), stderr.String(), err
}

func writeTestFile(t *testing.T, root, relative, content string) {
	t.Helper()
	target := filepath.Join(root, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
func manifestPaths(files []*hostingv1.FileManifestEntry) []string {
	paths := make([]string, 0, len(files))
	for _, file := range files {
		paths = append(paths, file.GetPath())
	}
	sort.Strings(paths)
	return paths
}
