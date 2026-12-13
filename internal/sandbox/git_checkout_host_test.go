package sandbox

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/everstacklabs/everstack/internal/github"
)

type gitTreeGuest struct {
	Backend
	t        *testing.T
	token    string
	requests []ExecRequest
	archive  bytes.Buffer
}

func (*gitTreeGuest) Name() string { return "firecracker-agent" }

func (b *gitTreeGuest) Exec(_ context.Context, _ string, req ExecRequest) (*ExecResult, error) {
	b.requests = append(b.requests, req)
	if len(req.Env) != 0 || !req.SilentLog || strings.Contains(strings.Join(req.Command, " "), b.token) {
		b.t.Fatal("guest exec saw checkout credentials or enabled recording")
	}
	return &ExecResult{}, nil
}

func (b *gitTreeGuest) WriteFile(_ context.Context, _, _ string, data []byte) error {
	_, err := b.archive.Write(data)
	return err
}

func assertHostGitTransfer(t *testing.T, access *github.RepositoryAccess, token string) {
	t.Helper()
	root := t.TempDir()
	source := filepath.Join(root, "source")
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v %s", args[0], err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main", source)
	if err := os.WriteFile(filepath.Join(source, "index.txt"), []byte("checked out\n"), 0644); err != nil {
		t.Fatal(err)
	}
	git("-C", source, "add", "index.txt")
	git("-C", source, "-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "-qm", "test")
	want := git("-C", source, "rev-parse", "HEAD")
	git("clone", "-q", "--bare", source, filepath.Join(root, "source.git"))
	backend := &cgi.Handler{
		Path: filepath.Join(git("--exec-path"), "git-http-backend"),
		Env:  []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"},
	}
	var authenticated atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "x-access-token" || pass != token {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		authenticated.Add(1)
		backend.ServeHTTP(w, r)
	}))
	defer server.Close()

	guest := &gitTreeGuest{t: t, token: token}
	m := &SandboxManager{backend: guest}
	got, err := m.copyAuthenticatedCheckout(t.Context(), "id", "/workspace/release", server.URL+"/source.git", "main", access, true, nil)
	if err != nil || got != want || authenticated.Load() == 0 {
		t.Fatalf("gateway Git checkout: sha=%q authenticated requests=%d err=%v", got, authenticated.Load(), err)
	}
	if len(guest.requests) != 3 || guest.requests[1].Command[0] != "runuser" || guest.requests[1].Command[2] != "sandbox" {
		t.Fatal("expected staging, sandbox-owned extraction and cleanup")
	}

	gzipReader, err := gzip.NewReader(&guest.archive)
	if err != nil {
		t.Fatal(err)
	}
	defer gzipReader.Close()
	tree := tar.NewReader(gzipReader)
	var file, gitConfig bool
	for {
		header, err := tree.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(tree)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), token) || strings.Contains(string(data), strings.TrimPrefix(access.HTTPHeader(), "Authorization: Basic ")) {
			t.Fatal("checkout archive contained the credential")
		}
		switch header.Name {
		case "./index.txt":
			file = string(data) == "checked out\n"
		case "./.git/config":
			gitConfig = true
		}
	}
	if !file || !gitConfig {
		t.Fatal("guest archive did not contain the checkout and Git metadata")
	}
}
