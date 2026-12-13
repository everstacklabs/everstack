package sandbox

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/github"
)

type gitTreeGuest struct {
	Backend
	t        *testing.T
	token    string
	requests []ExecRequest
	archive  bytes.Buffer
	chunks   []string
}

func (*gitTreeGuest) Name() string { return "firecracker-agent" }

func (b *gitTreeGuest) Exec(_ context.Context, _ string, req ExecRequest) (*ExecResult, error) {
	b.requests = append(b.requests, req)
	if len(req.Env) != 0 || !req.SilentLog || strings.Contains(strings.Join(req.Command, " "), b.token) {
		b.t.Fatal("guest exec saw checkout credentials or enabled recording")
	}
	return &ExecResult{}, nil
}

func (b *gitTreeGuest) WriteFile(_ context.Context, _, path string, data []byte) error {
	b.chunks = append(b.chunks, path)
	_, err := b.archive.Write(data)
	return err
}

func assertHostGitTransfer(t *testing.T, access *github.RepositoryAccess, token string) {
	t.Helper()
	t.Setenv("NO_PROXY", "127.0.0.1")
	t.Setenv("no_proxy", "127.0.0.1")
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
	// Incompressible data exercises ordering of more than one transfer chunk.
	payload := make([]byte, 2<<20)
	if _, err := rand.Read(payload); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "payload"), payload, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "index.txt"), []byte("checked out\n"), 0644); err != nil {
		t.Fatal(err)
	}
	git("-C", source, "add", "index.txt", "payload")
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
	checkoutDir := t.TempDir()
	repo := filepath.Join(checkoutDir, "repo")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := hostGitCheckoutCommand(ctx, checkoutDir, repo, server.URL+"/source.git", "main", 16*1024, access.HTTPHeader(), true)
	// Only the local test server uses HTTP.
	cmd.Env = append(cmd.Env, "GIT_ALLOW_PROTOCOL=http")
	out, err := runHostGitCheckout(ctx, cancel, cmd, 16*1024)
	if err != nil || strings.TrimSpace(string(out)) != want || authenticated.Load() == 0 {
		t.Fatalf("gateway Git checkout: sha=%q authenticated requests=%d err=%v", out, authenticated.Load(), err)
	}
	const destination = "/workspace/release"
	if err := m.copyGitCheckout(ctx, "id", destination, repo, true); err != nil {
		t.Fatal(err)
	}
	if len(guest.requests) != 3 || !slices.Equal(guest.requests[0].Command[:3], []string{"mkdir", "-m", "0711"}) {
		t.Fatal("expected traversal-only staging, sandbox-owned extraction and cleanup")
	}
	extract := guest.requests[1].Command
	if len(guest.chunks) < 2 || len(extract) < 9 ||
		!slices.Equal(extract[:6], []string{"runuser", "-u", "sandbox", "--", "/bin/bash", "-euc"}) ||
		!strings.Contains(extract[6], `cat -- "$@" | tar -xzf -`) || strings.Contains(extract[6], "*.part") ||
		extract[8] != destination || !slices.Equal(extract[9:], guest.chunks) {
		t.Fatalf("extraction must enumerate the written chunks in order without listing staging: %q", extract)
	}

	gzipReader, err := gzip.NewReader(&guest.archive)
	if err != nil {
		t.Fatal(err)
	}
	defer gzipReader.Close()
	tree := tar.NewReader(gzipReader)
	var file, largeFile, gitConfig bool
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
		case "./payload":
			largeFile = bytes.Equal(data, payload)
		case "./.git/config":
			gitConfig = true
		}
	}
	if !file || !largeFile || !gitConfig {
		t.Fatal("guest archive did not contain the checkout and Git metadata")
	}
}

func TestHostGitCheckoutStopsOverBudget(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	const maxKB = 64
	cmd := hostGitCheckoutCommand(ctx, dir, filepath.Join(dir, "repo"), "", "", maxKB, "", true)
	// Keep the writer alive after several individually permitted files have
	// exceeded the aggregate budget. The final size check alone cannot pass.
	cmd.Args[2] = `
dd if=/dev/zero of=a bs=1024 count=48 2>/dev/null
dd if=/dev/zero of=b bs=1024 count=48 2>/dev/null
sleep 10
`
	if _, err := runHostGitCheckout(ctx, cancel, cmd, maxKB); !errors.Is(err, errHostGitCheckoutTooLarge) {
		t.Fatalf("expected live checkout size limit, got %v", err)
	}
}

func TestHostGitCheckoutLimitsPackFile(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	const maxKB = 64
	cmd := hostGitCheckoutCommand(ctx, dir, filepath.Join(dir, "repo"), "", "", maxKB, "", true)
	setup, _, ok := strings.Cut(cmd.Args[2], gitNetworking)
	if !ok {
		t.Fatal("missing Git setup")
	}
	cmd.Args[2] = setup + `dd if=/dev/zero of=pack bs=1024 count=128 2>/dev/null`
	_, err := runHostGitCheckout(ctx, cancel, cmd, maxKB)
	stat, statErr := os.Stat(filepath.Join(dir, "pack"))
	if err == nil || statErr != nil || stat.Size() != maxKB*1024 {
		t.Fatalf("expected write to stop at %d KiB: file=%v statErr=%v err=%v", maxKB, stat, statErr, err)
	}
}

func TestHostGitCheckoutIsolatesEnvironment(t *testing.T) {
	startup := filepath.Join(t.TempDir(), "startup.sh")
	if err := os.WriteFile(startup, []byte("exit 99\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BASH_ENV", startup)
	t.Setenv("GATEWAY_TEST_SECRET", "do-not-inherit")
	t.Setenv("GIT_ALLOW_PROTOCOL", "file:http")
	t.Setenv("GIT_TERMINAL_PROMPT", "1")
	t.Setenv("GIT_CONFIG_COUNT", "99")
	t.Setenv("ALL_PROXY", "http://unlisted.example.test")
	for key, value := range map[string]string{
		"HTTPS_PROXY":   "http://upper-tls.example.test",
		"HTTP_PROXY":    "http://upper.example.test",
		"NO_PROXY":      "",
		"https_proxy":   "http://lower-tls.example.test",
		"http_proxy":    "http://lower.example.test",
		"no_proxy":      "localhost",
		"SSL_CERT_FILE": "/test/ca.pem",
		"SSL_CERT_DIR":  "/test/certs",
	} {
		t.Setenv(key, value)
	}
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cmd := hostGitCheckoutCommand(ctx, dir, filepath.Join(dir, "repo"), "", "", 64, "test-header", true)
	cmd.Args[2] = `
test -z "${GATEWAY_TEST_SECRET-}${BASH_ENV-}${GIT_CONFIG_COUNT-}${ALL_PROXY-}"
test "$HOME" -ef .
test "$GIT_ALLOW_PROTOCOL" = https
test "$GIT_TERMINAL_PROMPT" = 0
test "$HTTPS_PROXY" = http://upper-tls.example.test
test "$HTTP_PROXY" = http://upper.example.test
test "${NO_PROXY-unset}" = ''
test "$https_proxy" = http://lower-tls.example.test
test "$http_proxy" = http://lower.example.test
test "$no_proxy" = localhost
test "$SSL_CERT_FILE" = /test/ca.pem
test "$SSL_CERT_DIR" = /test/certs
IFS= read -r header
test "$header" = test-header
`
	if _, err := runHostGitCheckout(ctx, cancel, cmd, 64); err != nil {
		t.Fatalf("Git command inherited gateway environment or missed its allowlist: %v", err)
	}
}

func TestHostGitCheckoutLimitsGitMemory(t *testing.T) {
	for _, release := range []bool{false, true} {
		dir := t.TempDir()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		cmd := hostGitCheckoutCommand(ctx, dir, filepath.Join(dir, "repo"), "", "", 64, "", release)
		setup, _, ok := strings.Cut(cmd.Args[2], gitNetworking)
		if !ok {
			cancel()
			t.Fatal("missing Git setup")
		}
		cmd.Args[2] = setup + `
test "$(git config --get pack.threads)" = 1
test "$(git config --get core.bigFileThreshold)" = 16m
`
		_, err := runHostGitCheckout(ctx, cancel, cmd, 64)
		cancel()
		if err != nil {
			t.Fatalf("Git memory settings for release=%t: %v", release, err)
		}
	}
}

func TestHostGitCheckoutCancellationStopsGitTransport(t *testing.T) {
	t.Setenv("NO_PROXY", "127.0.0.1")
	t.Setenv("no_proxy", "127.0.0.1")
	started, disconnected := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		close(disconnected)
	}))
	defer server.Close()
	defer server.CloseClientConnections()

	dir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd := hostGitCheckoutCommand(ctx, dir, filepath.Join(dir, "repo"), server.URL+"/repo.git", "main", 1024, "", true)
	cmd.Env = append(cmd.Env, "GIT_ALLOW_PROTOCOL=http")
	done := make(chan error, 1)
	go func() {
		_, err := runHostGitCheckout(ctx, cancel, cmd, 1024)
		done <- err
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("Git exited before reaching the server: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("Git did not reach the server")
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("canceled checkout succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("checkout did not return after cancellation")
	}
	select {
	case <-disconnected:
	case <-time.After(2 * time.Second):
		t.Fatal("Git transport survived cancellation of its shell")
	}
}

func TestHostGitCheckoutSlotsBoundTenantAndGateway(t *testing.T) {
	var slots hostGitCheckoutSlots
	hold := func(tenant string) func() {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		free, err := slots.acquire(ctx, tenant, hostGitCheckoutSlotWait)
		if err != nil {
			t.Fatal(err)
		}
		return free
	}
	blocked := func(tenant string) {
		t.Helper()
		free, err := slots.acquire(t.Context(), tenant, 50*time.Millisecond)
		if err == nil {
			free()
		}
		if !errors.Is(err, ErrGitCheckoutBusy) {
			t.Fatalf("tenant %s unexpectedly acquired a slot: %v", tenant, err)
		}
	}
	freeFirst := hold("first")
	defer hold("first")()
	blocked("first")

	for i := 2; i < 8; i++ {
		defer hold(fmt.Sprint(i))()
	}
	blocked("extra")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := slots.acquire(ctx, "extra", hostGitCheckoutSlotWait); !errors.Is(err, context.Canceled) {
		t.Fatalf("parent cancellation was reported as slot exhaustion: %v", err)
	}
	freeFirst()
	defer hold("extra")()
}
