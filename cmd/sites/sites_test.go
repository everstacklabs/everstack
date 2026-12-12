package sites

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	hostingv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/hosting/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/hosting/v1/hostingconnect"
	"github.com/spf13/cobra"
)

type sitesHandler struct {
	hostingconnect.UnimplementedSitesServiceHandler
	baseURL     string
	empty       bool
	published   *hostingv1.PublishSiteRequest
	publishErr  error
	publishSlug string
	finalized   *hostingv1.FinalizeSiteRequest
	deleted     string
	getSite     *hostingv1.Site
	getErr      error
	getSlug     string
	updated     *hostingv1.UpdateSiteRequest
	updateSite  *hostingv1.Site
	mu          sync.Mutex
	uploaded    []string
}

func (h *sitesHandler) PublishSite(_ context.Context, req *connect.Request[hostingv1.PublishSiteRequest]) (*connect.Response[hostingv1.PublishSiteResponse], error) {
	h.published = req.Msg
	if h.publishErr != nil {
		return nil, h.publishErr
	}
	uploads := make([]*hostingv1.FileUpload, 0, len(req.Msg.GetFiles()))
	for _, file := range req.Msg.GetFiles() {
		uploads = append(uploads, &hostingv1.FileUpload{Path: file.GetPath(), UploadUrl: h.baseURL + "/upload/" + file.GetPath(), Headers: map[string]string{"x-upload-test": "yes"}})
	}
	slug := h.publishSlug
	if slug == "" {
		slug = req.Msg.GetSlug()
	}
	if slug == "" {
		slug = "docs"
	}
	h.publishSlug = slug
	return connect.NewResponse(&hostingv1.PublishSiteResponse{Slug: slug, Version: 2, Uploads: uploads, FinalizeToken: "finalize-token"}), nil
}

func (h *sitesHandler) FinalizeSite(_ context.Context, req *connect.Request[hostingv1.FinalizeSiteRequest]) (*connect.Response[hostingv1.FinalizeSiteResponse], error) {
	h.finalized = req.Msg
	return connect.NewResponse(&hostingv1.FinalizeSiteResponse{Slug: h.publishSlug, Version: 2, Url: "https://" + h.publishSlug + ".evs.run"}), nil
}

func (h *sitesHandler) ListSites(context.Context, *connect.Request[hostingv1.ListSitesRequest]) (*connect.Response[hostingv1.ListSitesResponse], error) {
	if h.empty {
		return connect.NewResponse(&hostingv1.ListSitesResponse{}), nil
	}
	return connect.NewResponse(&hostingv1.ListSitesResponse{Sites: []*hostingv1.Site{{Id: "site-1", Slug: "docs", Url: "https://docs.evs.run", Status: hostingv1.SiteStatus_SITE_STATUS_ACTIVE, Access: hostingv1.SiteAccess_SITE_ACCESS_PUBLIC, CurrentVersion: 2, FileCount: 2}}}), nil
}

func (h *sitesHandler) GetSite(_ context.Context, req *connect.Request[hostingv1.GetSiteRequest]) (*connect.Response[hostingv1.GetSiteResponse], error) {
	h.getSlug = req.Msg.GetSlug()
	if h.getErr != nil {
		return nil, h.getErr
	}
	site := h.getSite
	if site == nil {
		site = &hostingv1.Site{Id: "site-1", Slug: "docs", Url: "https://docs.evs.run", Status: hostingv1.SiteStatus_SITE_STATUS_ACTIVE, Access: hostingv1.SiteAccess_SITE_ACCESS_PUBLIC}
	}
	return connect.NewResponse(&hostingv1.GetSiteResponse{Site: site}), nil
}

func (h *sitesHandler) UpdateSite(_ context.Context, req *connect.Request[hostingv1.UpdateSiteRequest]) (*connect.Response[hostingv1.UpdateSiteResponse], error) {
	h.updated = req.Msg
	site := h.updateSite
	if site == nil {
		site = &hostingv1.Site{Id: "site-1", Slug: req.Msg.GetSlug(), Url: "https://" + req.Msg.GetSlug() + ".evs.run", Status: hostingv1.SiteStatus_SITE_STATUS_ACTIVE, SpaFallback: req.Msg.GetSpaFallback(), Access: req.Msg.GetAccess()}
	}
	return connect.NewResponse(&hostingv1.UpdateSiteResponse{Site: site}), nil
}

func (h *sitesHandler) DeleteSite(_ context.Context, req *connect.Request[hostingv1.DeleteSiteRequest]) (*connect.Response[hostingv1.DeleteSiteResponse], error) {
	h.deleted = req.Msg.GetSlug()
	return connect.NewResponse(&hostingv1.DeleteSiteResponse{}), nil
}

func (h *sitesHandler) GetHostingCapabilities(context.Context, *connect.Request[hostingv1.HostingCapabilitiesRequest]) (*connect.Response[hostingv1.HostingCapabilitiesResponse], error) {
	return connect.NewResponse(&hostingv1.HostingCapabilitiesResponse{HostingEnabled: true, BaseDomain: "evs.run"}), nil
}

func TestPublishAliasUploadsOnlyIncludedFilesAndFinalizes(t *testing.T) {
	t.Chdir(t.TempDir())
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

func TestDeployNeverUploadsEverstackDirectories(t *testing.T) {
	workingDirectory := t.TempDir()
	t.Chdir(workingDirectory)
	handler := &sitesHandler{}
	server := newSitesServer(t, handler)
	handler.baseURL = server.URL
	writeTestFile(t, workingDirectory, "site/index.html", "ok")
	writeTestFile(t, workingDirectory, "site/.everstack/site.json", "do not upload")
	writeTestFile(t, workingDirectory, "site/nested/.everstack/private.txt", "do not upload")
	writeTestFile(t, workingDirectory, "site/nested/keep.txt", "keep")
	_, _, err := executeSites(t, server.URL, "deploy", "site")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(manifestPaths(handler.published.GetFiles()), ","); got != "index.html,nested/keep.txt" {
		t.Fatalf("manifest=%s", got)
	}
}

func TestDeployCreatesAndReusesDirectoryLink(t *testing.T) {
	workingDirectory := t.TempDir()
	t.Chdir(workingDirectory)
	handler := &sitesHandler{}
	server := newSitesServer(t, handler)
	handler.baseURL = server.URL
	writeTestFile(t, workingDirectory, "dist/index.html", "ok")

	_, stderr, err := executeSites(t, server.URL, "deploy", "dist")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stderr, "Linked this directory to docs in .everstack/site.json") {
		t.Fatalf("stderr=%q", stderr)
	}
	assertTestFile(t, workingDirectory, siteLinkPath, "{\"name\":\"docs\",\"dir\":\"dist\"}\n")
	linkInfo, err := os.Stat(filepath.Join(workingDirectory, filepath.FromSlash(siteLinkPath)))
	if err != nil {
		t.Fatal(err)
	}
	directoryInfo, err := os.Stat(filepath.Join(workingDirectory, ".everstack"))
	if err != nil {
		t.Fatal(err)
	}
	if linkInfo.Mode().Perm() != 0o644 || directoryInfo.Mode().Perm() != 0o755 {
		t.Fatalf("link mode=%o directory mode=%o", linkInfo.Mode().Perm(), directoryInfo.Mode().Perm())
	}

	handler.published = nil
	_, stderr, err = executeSites(t, server.URL, "deploy")
	if err != nil {
		t.Fatal(err)
	}
	if handler.published.GetSlug() != "docs" {
		t.Fatalf("published=%v", handler.published)
	}
	if !strings.Contains(stderr, "Deploying dist to docs (linked in .everstack/site.json)") || strings.Contains(stderr, "Linked this directory") {
		t.Fatalf("stderr=%q", stderr)
	}
	assertTestFile(t, workingDirectory, siteLinkPath, "{\"name\":\"docs\",\"dir\":\"dist\"}\n")
}

func TestDeployNameOverridesLinkAndRelinks(t *testing.T) {
	workingDirectory := t.TempDir()
	t.Chdir(workingDirectory)
	writeTestFile(t, workingDirectory, "dist/index.html", "ok")
	writeTestFile(t, workingDirectory, siteLinkPath, "{\"name\":\"old-site\",\"dir\":\"dist\"}\n")
	handler := &sitesHandler{}
	server := newSitesServer(t, handler)
	handler.baseURL = server.URL

	_, stderr, err := executeSites(t, server.URL, "deploy", "--name", "new-site")
	if err != nil {
		t.Fatal(err)
	}
	if handler.published.GetSlug() != "new-site" {
		t.Fatalf("published=%v", handler.published)
	}
	if strings.Contains(stderr, "Deploying to old-site") || !strings.Contains(stderr, "Linked this directory to new-site") {
		t.Fatalf("stderr=%q", stderr)
	}
	assertTestFile(t, workingDirectory, siteLinkPath, "{\"name\":\"new-site\",\"dir\":\"dist\"}\n")
}

func TestDeployNewIgnoresLinkedNameAndRelinks(t *testing.T) {
	workingDirectory := t.TempDir()
	t.Chdir(workingDirectory)
	writeTestFile(t, workingDirectory, "dist/index.html", "ok")
	writeTestFile(t, workingDirectory, siteLinkPath, "{\"name\":\"old-site\",\"dir\":\"dist\"}\n")
	handler := &sitesHandler{publishSlug: "fresh-site"}
	server := newSitesServer(t, handler)
	handler.baseURL = server.URL

	_, stderr, err := executeSites(t, server.URL, "deploy", "--new")
	if err != nil {
		t.Fatal(err)
	}
	if handler.published.GetSlug() != "" || handler.getSlug != "" {
		t.Fatalf("published=%v getSlug=%q", handler.published, handler.getSlug)
	}
	if strings.Contains(stderr, "Deploying to old-site") || !strings.Contains(stderr, "Linked this directory to fresh-site") {
		t.Fatalf("stderr=%q", stderr)
	}
	assertTestFile(t, workingDirectory, siteLinkPath, "{\"name\":\"fresh-site\",\"dir\":\"dist\"}\n")
}

func TestDeployRejectsInvalidLinkWithoutOverwritingIt(t *testing.T) {
	tests := map[string]string{
		"malformed JSON": "{not json\n",
		"invalid name":   "{\"name\":\"NOT VALID\",\"dir\":\"dist\"}\n",
	}
	for name, content := range tests {
		t.Run(name, func(t *testing.T) {
			workingDirectory := t.TempDir()
			t.Chdir(workingDirectory)
			writeTestFile(t, workingDirectory, "dist/index.html", "ok")
			writeTestFile(t, workingDirectory, siteLinkPath, content)
			server := newSitesServer(t, &sitesHandler{})
			_, _, err := executeSites(t, server.URL, "deploy", "dist", "--new")
			if err == nil || !strings.Contains(err.Error(), siteLinkPath) {
				t.Fatalf("err=%v", err)
			}
			assertTestFile(t, workingDirectory, siteLinkPath, content)
		})
	}
}

func TestDeployRequiresDirectoryWithoutLink(t *testing.T) {
	t.Chdir(t.TempDir())
	_, _, err := executeSites(t, newSitesServer(t, &sitesHandler{}).URL, "deploy")
	if err == nil || err.Error() != "pass the directory to deploy, for example: evs sites deploy ./dist" {
		t.Fatalf("err=%v", err)
	}
}

func TestDeployPreservesAndOverridesSettings(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		getSite    *hostingv1.Site
		getErr     error
		wantSPA    bool
		wantAccess hostingv1.SiteAccess
	}{
		{
			name:       "redeploy keeps existing settings",
			getSite:    &hostingv1.Site{Slug: "existing-site", SpaFallback: true, Access: hostingv1.SiteAccess_SITE_ACCESS_NOINDEX},
			wantSPA:    true,
			wantAccess: hostingv1.SiteAccess_SITE_ACCESS_NOINDEX,
		},
		{
			name:       "no spa overrides existing setting",
			args:       []string{"--no-spa"},
			getSite:    &hostingv1.Site{Slug: "existing-site", SpaFallback: true, Access: hostingv1.SiteAccess_SITE_ACCESS_NOINDEX},
			wantSPA:    false,
			wantAccess: hostingv1.SiteAccess_SITE_ACCESS_NOINDEX,
		},
		{
			name:       "new site uses defaults",
			getErr:     connect.NewError(connect.CodeNotFound, errors.New("not found")),
			wantSPA:    false,
			wantAccess: hostingv1.SiteAccess_SITE_ACCESS_PUBLIC,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			workingDirectory := t.TempDir()
			t.Chdir(workingDirectory)
			writeTestFile(t, workingDirectory, "dist/index.html", "ok")
			handler := &sitesHandler{getSite: test.getSite, getErr: test.getErr}
			server := newSitesServer(t, handler)
			handler.baseURL = server.URL
			args := []string{"deploy", "dist", "--name", "existing-site"}
			args = append(args, test.args...)
			if _, _, err := executeSites(t, server.URL, args...); err != nil {
				t.Fatal(err)
			}
			if handler.published.GetSpaFallback() != test.wantSPA || handler.published.GetAccess() != test.wantAccess {
				t.Fatalf("published=%v", handler.published)
			}
		})
	}
}

func TestDeployWrapsUnavailableLinkedSiteError(t *testing.T) {
	workingDirectory := t.TempDir()
	t.Chdir(workingDirectory)
	writeTestFile(t, workingDirectory, "dist/index.html", "ok")
	writeTestFile(t, workingDirectory, siteLinkPath, "{\"name\":\"former-site\",\"dir\":\"dist\"}\n")
	handler := &sitesHandler{
		getErr:     connect.NewError(connect.CodeNotFound, errors.New("not found")),
		publishErr: connect.NewError(connect.CodeAlreadyExists, errors.New("slug already in use")),
	}
	server := newSitesServer(t, handler)
	_, _, err := executeSites(t, server.URL, "deploy")
	if err == nil || err.Error() != "the linked site former-site is not available to this organization; run `evs sites deploy --new` to deploy as a new site" {
		t.Fatalf("err=%v", err)
	}
}

func TestDeployExplainsATakenSiteName(t *testing.T) {
	workingDirectory := t.TempDir()
	t.Chdir(workingDirectory)
	writeTestFile(t, workingDirectory, "dist/index.html", "ok")
	handler := &sitesHandler{
		getErr:     connect.NewError(connect.CodeNotFound, errors.New("not found")),
		publishErr: connect.NewError(connect.CodeAlreadyExists, errors.New("slug already in use")),
	}
	server := newSitesServer(t, handler)
	_, _, err := executeSites(t, server.URL, "deploy", "dist", "--name", "taken-site")
	if err == nil || err.Error() != "the site name taken-site is already taken; choose another --name, or leave it out to get a generated name" {
		t.Fatalf("err=%v", err)
	}
	if _, statErr := os.Stat(filepath.Join(workingDirectory, siteLinkPath)); !os.IsNotExist(statErr) {
		t.Fatalf("a failed deploy wrote the link file: %v", statErr)
	}
}

func TestPublishRefusesObviousSecrets(t *testing.T) {
	t.Chdir(t.TempDir())
	dir := t.TempDir()
	writeTestFile(t, dir, "index.html", "ok")
	writeTestFile(t, dir, ".env", "SECRET=value")
	_, _, err := executeSites(t, newSitesServer(t, &sitesHandler{}).URL, "publish", dir)
	if err == nil || !strings.Contains(err.Error(), ".env") {
		t.Fatalf("err=%v", err)
	}
}

func TestPublishSkipsSymlinksAndRefusesOutsideTargets(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "index.html", "ok")
	writeTestFile(t, dir, "real/inside.txt", "inside")
	if err := os.Symlink(filepath.Join(dir, "real", "inside.txt"), filepath.Join(dir, "linked.txt")); err != nil {
		t.Fatal(err)
	}
	files, _, skipped, err := collectFiles(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(manifestLocalPaths(files), ","); got != "index.html,real/inside.txt" {
		t.Fatalf("files=%s", got)
	}
	if strings.Join(skipped, ",") != "linked.txt" {
		t.Fatalf("skipped=%v", skipped)
	}

	outside := filepath.Join(t.TempDir(), "private")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "outside.txt")); err != nil {
		t.Fatal(err)
	}
	for _, follow := range []bool{false, true} {
		_, _, _, err := collectFiles(dir, follow)
		if err == nil || !strings.Contains(err.Error(), "outside.txt") || !strings.Contains(err.Error(), "outside the publish root") {
			t.Fatalf("follow=%v err=%v", follow, err)
		}
	}
}

func TestPublishFollowsInternalSymlinkDirectoriesWithoutLooping(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "assets/app.js", "ok")
	if err := os.Symlink(filepath.Join(dir, "assets"), filepath.Join(dir, "linked-assets")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, filepath.Join(dir, "assets", "loop")); err != nil {
		t.Fatal(err)
	}
	files, _, _, err := collectFiles(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	paths := manifestLocalPaths(files)
	if len(paths) != 1 || (paths[0] != "assets/app.js" && paths[0] != "linked-assets/app.js") {
		t.Fatalf("paths=%v", paths)
	}
}

func TestSecretPathRules(t *testing.T) {
	tests := map[string]bool{
		".ENV.production":            true,
		".env.example":               false,
		"cert.KEY":                   true,
		"id_ed25519":                 true,
		"id_ed25519.pub":             false,
		"service-account-prod.json":  true,
		"state.tfstate.backup":       true,
		".ssh/config":                true,
		".docker/config.json":        true,
		"nested/.docker/config.json": false,
		"settings.kubeconfig":        true,
	}
	for name, want := range tests {
		t.Run(name, func(t *testing.T) {
			if got := secretPath(name); got != want {
				t.Fatalf("secretPath(%q)=%v want %v", name, got, want)
			}
		})
	}
}

func TestIgnoredSecretDoesNotTriggerRefusal(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "index.html", "ok")
	writeTestFile(t, dir, ".env.production", "secret")
	writeTestFile(t, dir, ".evsignore", ".env.production\n")
	_, secrets, _, err := collectFiles(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(secrets) != 0 {
		t.Fatalf("secrets=%v", secrets)
	}
}

func TestIgnoreRules(t *testing.T) {
	tests := []struct {
		name       string
		gitignore  string
		evsignore  string
		path       string
		directory  bool
		wantIgnore bool
	}{
		{name: "blank and comment", gitignore: "\n# comment\n", path: "file.txt"},
		{name: "plain directory includes descendants", gitignore: "node_modules\n", path: "node_modules/pkg/a.js", wantIgnore: true},
		{name: "plain name at any depth", gitignore: "build\n", path: "nested/build/out.js", wantIgnore: true},
		{name: "directory only", gitignore: "cache/\n", path: "cache", directory: false},
		{name: "directory only directory", gitignore: "cache/\n", path: "cache", directory: true, wantIgnore: true},
		{name: "leading slash root", gitignore: "/root.txt\n", path: "nested/root.txt"},
		{name: "leading slash matches root", gitignore: "/root.txt\n", path: "root.txt", wantIgnore: true},
		{name: "slash anchors root", gitignore: "docs/generated\n", path: "nested/docs/generated/a", wantIgnore: false},
		{name: "slash root match", gitignore: "docs/generated\n", path: "docs/generated/a", wantIgnore: true},
		{name: "star", gitignore: "*.log\n", path: "nested/app.log", wantIgnore: true},
		{name: "question", gitignore: "file?.txt\n", path: "file1.txt", wantIgnore: true},
		{name: "leading double star", gitignore: "**/temp.txt\n", path: "a/b/temp.txt", wantIgnore: true},
		{name: "middle double star zero segments", gitignore: "a/**/b.txt\n", path: "a/b.txt", wantIgnore: true},
		{name: "middle double star many segments", gitignore: "a/**/b.txt\n", path: "a/x/y/b.txt", wantIgnore: true},
		{name: "trailing double star", gitignore: "assets/**\n", path: "assets/a/b.js", wantIgnore: true},
		{name: "negation last wins", gitignore: "*.log\n!keep.log\n", path: "keep.log"},
		{name: "evsignore negates gitignore", gitignore: "*.log\n", evsignore: "!keep.log\n", path: "keep.log"},
		{name: "escaped hash", gitignore: "\\#notes\n", path: "#notes", wantIgnore: true},
		{name: "escaped bang", gitignore: "\\!important\n", path: "!important", wantIgnore: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			if test.gitignore != "" {
				writeTestFile(t, dir, ".gitignore", test.gitignore)
			}
			if test.evsignore != "" {
				writeTestFile(t, dir, ".evsignore", test.evsignore)
			}
			matcher, err := loadIgnore(dir)
			if err != nil {
				t.Fatal(err)
			}
			if got := matcher.match(test.path, test.directory); got != test.wantIgnore {
				t.Fatalf("match(%q)=%v want %v", test.path, got, test.wantIgnore)
			}
		})
	}
}

func TestCollectFilesUsesServerLimits(t *testing.T) {
	dir := t.TempDir()
	large := filepath.Join(dir, "large.bin")
	file, err := os.Create(large)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(maxSiteFileBytes + 1); err != nil {
		t.Fatal(err)
	}
	file.Close()
	_, _, _, err = collectFiles(dir, false)
	if err == nil || !strings.Contains(err.Error(), "server limit") {
		t.Fatalf("err=%v", err)
	}
}

func TestUploadRefusesCrossHostRedirect(t *testing.T) {
	var reached atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		reached.Store(true)
	}))
	defer target.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", target.URL)
		w.WriteHeader(http.StatusFound)
	}))
	defer redirect.Close()
	dir := t.TempDir()
	writeTestFile(t, dir, "index.html", "hello")
	err := uploadFile(t.Context(), &hostingv1.FileUpload{Path: "index.html", UploadUrl: redirect.URL}, localFile{relative: "index.html", absolute: filepath.Join(dir, "index.html"), size: 5})
	if err == nil || !strings.Contains(err.Error(), "another host") {
		t.Fatalf("err=%v", err)
	}
	if reached.Load() {
		t.Fatal("redirect target received the upload")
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
	if !strings.Contains(empty, "evs sites deploy") {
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

func TestUpdateSendsOnlyExplicitSettingsAndUsesLinkName(t *testing.T) {
	workingDirectory := t.TempDir()
	t.Chdir(workingDirectory)
	handler := &sitesHandler{}
	server := newSitesServer(t, handler)

	output, _, err := executeSites(t, server.URL, "update", "named-site", "--spa")
	if err != nil {
		t.Fatal(err)
	}
	if handler.updated.GetSlug() != "named-site" || handler.updated.SpaFallback == nil || !handler.updated.GetSpaFallback() || handler.updated.Access != nil {
		t.Fatalf("updated=%v", handler.updated)
	}
	if !strings.Contains(output, "named-site") || !strings.Contains(output, "ACCESS") {
		t.Fatalf("output=%q", output)
	}

	writeTestFile(t, workingDirectory, siteLinkPath, "{\"name\":\"linked-site\",\"dir\":\"dist\"}\n")
	handler.updated = nil
	_, _, err = executeSites(t, server.URL, "update", "--no-spa", "--index")
	if err != nil {
		t.Fatal(err)
	}
	if handler.updated.GetSlug() != "linked-site" || handler.updated.SpaFallback == nil || handler.updated.GetSpaFallback() || handler.updated.Access == nil || handler.updated.GetAccess() != hostingv1.SiteAccess_SITE_ACCESS_PUBLIC {
		t.Fatalf("updated=%v", handler.updated)
	}
}

func TestUpdateRequiresAtLeastOneSettingsFlag(t *testing.T) {
	t.Chdir(t.TempDir())
	_, _, err := executeSites(t, newSitesServer(t, &sitesHandler{}).URL, "update", "docs")
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, flag := range []string{"--spa", "--no-spa", "--noindex", "--index"} {
		if !strings.Contains(err.Error(), flag) {
			t.Fatalf("err=%v", err)
		}
	}
}

func TestOpenUsesLinkedNameAndInjectableBrowser(t *testing.T) {
	workingDirectory := t.TempDir()
	t.Chdir(workingDirectory)
	writeTestFile(t, workingDirectory, siteLinkPath, "{\"name\":\"linked-site\",\"dir\":\"dist\"}\n")
	handler := &sitesHandler{getSite: &hostingv1.Site{Slug: "linked-site", Url: "https://linked-site.evs.run"}}
	server := newSitesServer(t, handler)
	originalOpener := openSiteBrowser
	originalTerminal := siteOutputIsTerminal
	t.Cleanup(func() {
		openSiteBrowser = originalOpener
		siteOutputIsTerminal = originalTerminal
	})
	siteOutputIsTerminal = func(io.Writer) bool { return true }
	opened := ""
	openSiteBrowser = func(target string) error {
		opened = target
		return nil
	}

	output, _, err := executeSites(t, server.URL, "open")
	if err != nil {
		t.Fatal(err)
	}
	if handler.getSlug != "linked-site" || opened != "https://linked-site.evs.run" || output != "" {
		t.Fatalf("getSlug=%q opened=%q output=%q", handler.getSlug, opened, output)
	}
}

func TestOpenPrintsWithoutOpening(t *testing.T) {
	t.Chdir(t.TempDir())
	handler := &sitesHandler{getSite: &hostingv1.Site{Slug: "docs", Url: "https://docs.evs.run"}}
	server := newSitesServer(t, handler)
	originalOpener := openSiteBrowser
	originalTerminal := siteOutputIsTerminal
	t.Cleanup(func() {
		openSiteBrowser = originalOpener
		siteOutputIsTerminal = originalTerminal
	})
	siteOutputIsTerminal = func(io.Writer) bool { return true }
	opened := false
	openSiteBrowser = func(string) error {
		opened = true
		return nil
	}

	output, _, err := executeSites(t, server.URL, "open", "docs", "--print")
	if err != nil {
		t.Fatal(err)
	}
	if output != "https://docs.evs.run\n" || opened {
		t.Fatalf("output=%q opened=%v", output, opened)
	}
}

func TestOpenPrintsWhenBrowserFails(t *testing.T) {
	t.Chdir(t.TempDir())
	handler := &sitesHandler{getSite: &hostingv1.Site{Slug: "docs", Url: "http://localhost:8080/site"}}
	server := newSitesServer(t, handler)
	originalOpener := openSiteBrowser
	originalTerminal := siteOutputIsTerminal
	t.Cleanup(func() {
		openSiteBrowser = originalOpener
		siteOutputIsTerminal = originalTerminal
	})
	siteOutputIsTerminal = func(io.Writer) bool { return true }
	openSiteBrowser = func(string) error { return errors.New("browser unavailable") }

	output, _, err := executeSites(t, server.URL, "open", "docs")
	if err != nil {
		t.Fatal(err)
	}
	if output != "http://localhost:8080/site\n" {
		t.Fatalf("output=%q", output)
	}
}

func TestOpenRefusesUnsafeURL(t *testing.T) {
	t.Chdir(t.TempDir())
	handler := &sitesHandler{getSite: &hostingv1.Site{Slug: "docs", Url: "file:///tmp/site.html"}}
	server := newSitesServer(t, handler)
	originalOpener := openSiteBrowser
	originalTerminal := siteOutputIsTerminal
	t.Cleanup(func() {
		openSiteBrowser = originalOpener
		siteOutputIsTerminal = originalTerminal
	})
	siteOutputIsTerminal = func(io.Writer) bool { return true }
	opened := false
	openSiteBrowser = func(string) error {
		opened = true
		return nil
	}

	_, _, err := executeSites(t, server.URL, "open", "docs")
	if err == nil || !strings.Contains(err.Error(), "refusing to open unsafe site URL") || opened {
		t.Fatalf("err=%v opened=%v", err, opened)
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

func assertTestFile(t *testing.T, root, relative, want string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(relative)))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != want {
		t.Fatalf("%s=%q want %q", relative, data, want)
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

func manifestLocalPaths(files []localFile) []string {
	paths := make([]string, 0, len(files))
	for _, file := range files {
		paths = append(paths, file.relative)
	}
	sort.Strings(paths)
	return paths
}

func TestLinkedDirectoryMustStayInsideTheProject(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, project, outside string)
	}{
		{"dot-dot", func(t *testing.T, project, outside string) {
			writeTestFile(t, project, siteLinkPath, "{\"name\":\"docs\",\"dir\":\"../outside\"}\n")
		}},
		{"symlink", func(t *testing.T, project, outside string) {
			if err := os.Symlink(outside, filepath.Join(project, "dist")); err != nil {
				t.Skip("symlinks unavailable:", err)
			}
			writeTestFile(t, project, siteLinkPath, "{\"name\":\"docs\",\"dir\":\"dist\"}\n")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			project := filepath.Join(base, "project")
			outside := filepath.Join(base, "outside")
			writeTestFile(t, outside, "private-notes.txt", "secret")
			if err := os.MkdirAll(project, 0o755); err != nil {
				t.Fatal(err)
			}
			tc.setup(t, project, outside)
			t.Chdir(project)
			handler := &sitesHandler{getErr: connect.NewError(connect.CodeNotFound, errors.New("not found"))}
			server := newSitesServer(t, handler)
			_, _, err := executeSites(t, server.URL, "deploy")
			if err == nil {
				t.Fatal("deploy followed a link out of the project")
			}
			if handler.published != nil {
				t.Fatalf("files were published: %v", handler.published)
			}
		})
	}
}

func TestExplicitDirectoryOutsideTheProjectIsNotLinked(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "project")
	writeTestFile(t, base, "outside/index.html", "ok")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(project)
	handler := &sitesHandler{getErr: connect.NewError(connect.CodeNotFound, errors.New("not found"))}
	server := newSitesServer(t, handler)
	handler.baseURL = server.URL
	_, stderr, err := executeSites(t, server.URL, "deploy", "../outside")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stderr, "Not linking") {
		t.Fatalf("stderr=%q", stderr)
	}
	if _, statErr := os.Stat(filepath.Join(project, siteLinkPath)); !os.IsNotExist(statErr) {
		t.Fatalf("link written for a directory outside the project: %v", statErr)
	}
}

func TestDeploySucceedsWhenTheLinkCannotBeWritten(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can write anywhere")
	}
	project := t.TempDir()
	writeTestFile(t, project, "dist/index.html", "ok")
	t.Chdir(project)
	if err := os.Chmod(project, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(project, 0o755) })
	handler := &sitesHandler{getErr: connect.NewError(connect.CodeNotFound, errors.New("not found"))}
	server := newSitesServer(t, handler)
	handler.baseURL = server.URL
	stdout, stderr, err := executeSites(t, server.URL, "deploy", "dist", "--name", "docs")
	if err != nil {
		t.Fatalf("a live deploy was reported as failed: %v", err)
	}
	if !strings.Contains(stdout, "Deployed") || !strings.Contains(stderr, "Warning: deployed, but could not record the site link") {
		t.Fatalf("stdout=%q stderr=%q", stdout, stderr)
	}
}

func TestLinkIsNotWrittenThroughASymlinkedDirectory(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "project")
	private := filepath.Join(base, "private")
	writeTestFile(t, project, "dist/index.html", "ok")
	if err := os.MkdirAll(private, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(private, filepath.Join(project, ".everstack")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	t.Chdir(project)
	handler := &sitesHandler{getErr: connect.NewError(connect.CodeNotFound, errors.New("not found"))}
	server := newSitesServer(t, handler)
	handler.baseURL = server.URL
	if _, _, err := executeSites(t, server.URL, "deploy", "dist", "--name", "docs"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(private, "site.json")); !os.IsNotExist(err) {
		t.Fatalf("site.json written through the symlink: %v", err)
	}
	info, err := os.Stat(private)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("permissions of the symlink target changed to %o", info.Mode().Perm())
	}
}

func TestOpenPrintsInsteadOfOpeningWithoutATerminal(t *testing.T) {
	handler := &sitesHandler{getSite: &hostingv1.Site{Slug: "docs", Url: "https://docs.evs.run"}}
	server := newSitesServer(t, handler)
	originalOpener, originalTerminal := openSiteBrowser, siteOutputIsTerminal
	t.Cleanup(func() { openSiteBrowser, siteOutputIsTerminal = originalOpener, originalTerminal })
	siteOutputIsTerminal = func(io.Writer) bool { return false }
	openSiteBrowser = func(string) error {
		t.Fatal("opened a browser without a terminal")
		return nil
	}
	stdout, _, err := executeSites(t, server.URL, "open", "docs")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(stdout) != "https://docs.evs.run" {
		t.Fatalf("stdout=%q", stdout)
	}
}

func TestLinkWithAnAbsoluteDirectoryIsRejected(t *testing.T) {
	workingDirectory := t.TempDir()
	t.Chdir(workingDirectory)
	writeTestFile(t, workingDirectory, siteLinkPath, "{\"name\":\"docs\",\"dir\":\"/etc\"}\n")
	handler := &sitesHandler{}
	server := newSitesServer(t, handler)
	_, _, err := executeSites(t, server.URL, "deploy")
	if err == nil || !strings.Contains(err.Error(), "invalid directory") {
		t.Fatalf("err=%v", err)
	}
	if handler.published != nil {
		t.Fatalf("published=%v", handler.published)
	}
}

func TestStagedSiteUploads(t *testing.T) {
	source := t.TempDir()
	writeTestFile(t, source, "index.html", "hello")
	writeTestFile(t, source, "app.js", "world")
	files, _, _, err := collectFiles(source, false)
	if err != nil {
		t.Fatal(err)
	}
	original := append([]localFile(nil), files...)
	if err := stageFiles(t.Context(), t.TempDir(), files); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, source, "index.html", "other")
	if err := stageFiles(t.Context(), t.TempDir(), original); err == nil {
		t.Fatal("staged changed bytes")
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		data, _ := io.ReadAll(r.Body)
		if r.Header.Get("If-None-Match") != "*" || (r.URL.Path == "/index.html" && string(data) != "hello") {
			t.Error("invalid object upload")
		}
	}))
	defer server.Close()
	byPath := map[string]localFile{}
	var uploads []*hostingv1.FileUpload
	for _, f := range files {
		byPath[f.relative] = f
		uploads = append(uploads, &hostingv1.FileUpload{Path: f.relative, UploadUrl: server.URL + "/" + f.relative, Headers: map[string]string{"If-None-Match": "*"}})
	}
	for _, bad := range [][]*hostingv1.FileUpload{uploads[:1], {uploads[0], uploads[0]}, {uploads[0], nil}, {uploads[0], {Path: uploads[1].Path, UploadUrl: "broken"}}} {
		if err := uploadSite(t.Context(), bad, byPath); err == nil || calls.Load() != 0 {
			t.Fatal("invalid plan caused writes")
		}
	}
	if err := uploadSite(t.Context(), uploads, byPath); err != nil || calls.Load() != 2 {
		t.Fatalf("upload: %v, %d calls", err, calls.Load())
	}
}

func (h *sitesHandler) ListSiteVersions(_ context.Context, req *connect.Request[hostingv1.ListSiteVersionsRequest]) (*connect.Response[hostingv1.ListSiteVersionsResponse], error) {
	if req.Msg.BeforeVersion == 0 {
		return connect.NewResponse(&hostingv1.ListSiteVersionsResponse{CurrentVersion: 3, Versions: []*hostingv1.SiteVersion{{Version: 3}}, NextBeforeVersion: 3}), nil
	}
	return connect.NewResponse(&hostingv1.ListSiteVersionsResponse{CurrentVersion: 3, Versions: []*hostingv1.SiteVersion{{Version: 1, DeletionPending: true}}}), nil
}
func (h *sitesHandler) RollbackSite(_ context.Context, req *connect.Request[hostingv1.RollbackSiteRequest]) (*connect.Response[hostingv1.RollbackSiteResponse], error) {
	if req.Msg.ExpectedCurrentVersion != 3 || req.Msg.Version != 2 || req.Msg.Slug != "demo" {
		return nil, errors.New("wrong rollback request")
	}
	return connect.NewResponse(&hostingv1.RollbackSiteResponse{Site: &hostingv1.Site{Slug: req.Msg.Slug, CurrentVersion: req.Msg.Version}}), nil
}
func (h *sitesHandler) DeleteSiteVersion(_ context.Context, req *connect.Request[hostingv1.DeleteSiteVersionRequest]) (*connect.Response[hostingv1.DeleteSiteVersionResponse], error) {
	if req.Msg.Version != 1 || req.Msg.Slug != "demo" {
		return nil, errors.New("wrong version")
	}
	return connect.NewResponse(&hostingv1.DeleteSiteVersionResponse{}), nil
}
func TestSiteVersionCommands(t *testing.T) {
	handler := &sitesHandler{getSite: &hostingv1.Site{Slug: "demo", CurrentVersion: 3}}
	server := newSitesServer(t, handler)
	out, _, err := executeSites(t, server.URL, "versions", "demo")
	if err != nil || !strings.Contains(out, "current") || !strings.Contains(out, "deleting") {
		t.Fatal(out, err)
	}
	if _, _, err := executeSites(t, server.URL, "--yes", "rollback", "demo", "2"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := executeSites(t, server.URL, "--yes", "delete-version", "demo", "1"); err != nil || handler.deleted != "" {
		t.Fatal(err, handler.deleted)
	}
}
