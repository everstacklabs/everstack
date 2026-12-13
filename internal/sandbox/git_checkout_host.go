package sandbox

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/everstacklabs/everstack/internal/github"
	"github.com/google/uuid"
)

// CheckoutAuthenticatedGitHubRelease fetches on the gateway. Firecracker gives
// the sandbox login passwordless sudo, so a separate uid inside the VM cannot
// protect an installation credential. The guest receives only the checkout.
func (m *SandboxManager) CheckoutAuthenticatedGitHubRelease(ctx context.Context, id, dir, url, ref string, access *github.RepositoryAccess, output func(string)) (string, error) {
	if access == nil || !strings.EqualFold(url, "https://github.com/"+access.RepositoryName()+".git") {
		return "", ErrGitImportFailed
	}
	return m.copyAuthenticatedCheckout(ctx, id, dir, url, ref, access, true, output)
}

func (m *SandboxManager) copyAuthenticatedCheckout(ctx context.Context, id, dir, url, ref string, access *github.RepositoryAccess, release bool, output func(string)) (string, error) {
	if !SupportsGuestGitCheckout(m.BackendName()) {
		return "", ErrUnsupportedBackend
	}
	if access == nil {
		return "", ErrGitImportFailed
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	tmp, err := os.MkdirTemp("", "evs-git-checkout-")
	if err != nil {
		return "", ErrGitImportFailed
	}
	defer os.RemoveAll(tmp)

	repo := filepath.Join(tmp, "repo")
	maxKB := int64(envInt("EVS_SANDBOX_GIT_MAX_REPO_MB", 500)) * 1024
	script := gitCloneScript + gitCloneSizeMonitor + `
checkout_with_size_limit "$1" "$4" clone_repo "$1" "$2" "$3"
git -C "$1" rev-parse HEAD`
	if release {
		script = gitFetch + gitCloneSizeMonitor + `
mkdir -- "$1"
cd "$1"
checkout_with_size_limit "$1" "$4" fetch_release "$2" "$3"
git rev-parse HEAD`
	}
	cmd := exec.CommandContext(ctx, "bash", "-ec", gitNetworking+script, "git-source", repo, url, ref, strconv.FormatInt(maxKB, 10))
	cmd.Dir = tmp
	cmd.Env = append(os.Environ(), "EVS_GIT_HTTP_HEADER="+access.HTTPHeader())
	// Give the supervisor time to signal Git's process group on cancellation.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 5 * time.Second
	var stderr gitCheckoutTail
	if output != nil {
		cmd.Stderr = &stderr
	}
	stdout, err := cmd.Output()
	// Child diagnostics can reflect the credential. Scrub the exact token
	// and derived Basic header before diagnostics can leave this method.
	if output != nil {
		output(access.Redact(stderr.String()))
	}
	if err != nil {
		return "", ErrGitImportFailed
	}
	sha, err := gitCommandResult(&ExecResult{Stdout: string(stdout)}, nil)
	if err != nil {
		return "", err
	}
	if size, err := directorySizeBytes(repo); err != nil || size > maxKB*1024 {
		return "", ErrGitImportFailed
	}
	if err := m.copyGitCheckout(ctx, id, dir, repo, release); err != nil {
		return "", ErrGitImportFailed
	}
	return sha, nil
}

func (m *SandboxManager) copyGitCheckout(ctx context.Context, id, dir, repo string, replace bool) error {
	// Keep each WriteFile request well below the remote agent's gRPC limit.
	const chunkSize = 1 << 20
	staging := "/tmp/evs-git-" + uuid.NewString()
	execQuiet := func(ctx context.Context, command ...string) error {
		result, err := m.execWithGitCredentialGuard(ctx, id, ExecRequest{
			Command: command, WorkDir: "/workspace", Timeout: 45 * time.Second, SilentLog: true,
		})
		if err != nil || result == nil || result.ExitCode != 0 || result.TimedOut {
			return ErrGitImportFailed
		}
		return nil
	}
	if err := execQuiet(ctx, "mkdir", "-m", "0711", "--", staging); err != nil {
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = execQuiet(cleanup, "rm", "-rf", "--", staging)
	}()

	tarCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	tar := exec.CommandContext(tarCtx, "tar", "-czf", "-", "-C", repo, ".")
	stream, err := tar.StdoutPipe()
	if err != nil {
		return err
	}
	if err := tar.Start(); err != nil {
		return err
	}
	buf := make([]byte, chunkSize)
	for i := 0; ; i++ {
		n, readErr := io.ReadFull(stream, buf)
		if n > 0 {
			path := fmt.Sprintf("%s/%08d.part", staging, i)
			if err := m.backend.WriteFile(ctx, id, path, buf[:n]); err != nil {
				cancel()
				_ = tar.Wait()
				return err
			}
		}
		if readErr != nil {
			if readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
				cancel()
				_ = tar.Wait()
				return readErr
			}
			break
		}
	}
	if err := tar.Wait(); err != nil {
		return err
	}
	install := `mv -T -- "$tmp" "$2"`
	if replace {
		install = `rm -rf -- "$2"
mv -T -- "$tmp" "$2"`
	} else {
		install = `mv -nT -- "$tmp" "$2"
test ! -d "$tmp"`
	}
	return execQuiet(ctx, "runuser", "-u", "sandbox", "--", "/bin/bash", "-euc", `
set -o pipefail
export LC_ALL=C
parent=$(dirname -- "$2")
mkdir -p -- "$parent"
tmp=$(mktemp -d "$parent/.checkout.XXXXXXXX")
trap 'rm -rf -- "$tmp"' EXIT
cat -- "$1"/*.part | tar -xzf - -C "$tmp" --no-same-owner --no-same-permissions
`+install, "git-tree", staging, dir)
}

// gitCheckoutTail drains Git's diagnostics while retaining a bounded tail.
type gitCheckoutTail struct {
	data []byte
	cut  bool
}

func (t *gitCheckoutTail) Write(p []byte) (int, error) {
	const limit = 256 << 10
	n := len(p)
	if n >= limit {
		t.cut = t.cut || len(t.data) != 0 || n > limit
		t.data = append(t.data[:0], p[n-limit:]...)
		return n, nil
	}
	if discard := len(t.data) + n - limit; discard > 0 {
		t.cut = true
		t.data = t.data[:copy(t.data, t.data[discard:])]
	}
	t.data = append(t.data, p...)
	return n, nil
}

func (t *gitCheckoutTail) String() string {
	if t.cut {
		// The first bytes may start partway through a credential.
		_, tail, _ := bytes.Cut(t.data, []byte{'\n'})
		return string(tail)
	}
	return string(t.data)
}
