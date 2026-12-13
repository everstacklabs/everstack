package sandbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/everstacklabs/everstack/internal/github"
	"github.com/google/uuid"
)

const (
	hostGitCheckoutLimit          = 8
	hostGitCheckoutLimitPerTenant = 2
	hostGitCheckoutSlotWait       = 60 * time.Second
	hostGitCheckoutTimeout        = 90 * time.Second
)

var (
	ErrGitCheckoutBusy            = errors.New("too many deployments are running on this gateway; try again shortly")
	ErrHostGitCheckoutUnsupported = errors.New("authenticated Git checkout is unsupported on this gateway platform")
	errHostGitCheckoutTooLarge    = errors.New("repository exceeded clone size limit")
)

// hostGitCheckoutSlots shares the gateway disk budget between sandbox imports
// and application releases. Waiters for a busy tenant hold no gateway slot.
type hostGitCheckoutSlots struct {
	mu       sync.Mutex
	total    int
	byTenant map[string]int
	changed  chan struct{}
}

func (s *hostGitCheckoutSlots) acquire(ctx context.Context, tenant string, wait time.Duration) (func(), error) {
	ctx, cancel := context.WithTimeoutCause(ctx, wait, ErrGitCheckoutBusy)
	defer cancel()
	for {
		s.mu.Lock()
		if err := context.Cause(ctx); err != nil {
			s.mu.Unlock()
			return nil, err
		}
		if s.total < hostGitCheckoutLimit && s.byTenant[tenant] < hostGitCheckoutLimitPerTenant {
			if s.byTenant == nil {
				s.byTenant = make(map[string]int)
				s.changed = make(chan struct{})
			}
			s.total++
			s.byTenant[tenant]++
			s.mu.Unlock()
			return func() {
				s.mu.Lock()
				defer s.mu.Unlock()
				s.total--
				s.byTenant[tenant]--
				if s.byTenant[tenant] == 0 {
					delete(s.byTenant, tenant)
				}
				close(s.changed)
				s.changed = make(chan struct{})
			}, nil
		}
		changed := s.changed
		s.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
			return nil, context.Cause(ctx)
		}
	}
}

// CheckoutAuthenticatedGitHubRelease fetches on the gateway. Firecracker gives
// the sandbox login passwordless sudo, so a separate uid inside the VM cannot
// protect an installation credential. The guest receives only the checkout.
func (m *SandboxManager) CheckoutAuthenticatedGitHubRelease(ctx context.Context, tenant, id, dir, url, ref string, access *github.RepositoryAccess, output func(string)) (string, error) {
	if access == nil || !strings.EqualFold(url, "https://github.com/"+access.RepositoryName()+".git") {
		return "", ErrGitImportFailed
	}
	return m.copyAuthenticatedCheckout(ctx, tenant, id, dir, url, ref, access, true, output)
}

func (m *SandboxManager) copyAuthenticatedCheckout(ctx context.Context, tenant, id, dir, url, ref string, access *github.RepositoryAccess, release bool, output func(string)) (string, error) {
	if !SupportsGuestGitCheckout(m.BackendName()) {
		return "", ErrUnsupportedBackend
	}
	if tenant == "" || access == nil {
		return "", ErrGitImportFailed
	}
	if !hostGitCheckoutSupported {
		return "", ErrHostGitCheckoutUnsupported
	}
	freeSlot, err := m.hostGitCheckouts.acquire(ctx, tenant, hostGitCheckoutSlotWait)
	if errors.Is(err, ErrGitCheckoutBusy) {
		return "", err
	}
	if err != nil {
		return "", ErrGitImportFailed
	}
	defer freeSlot()
	ctx, cancel := context.WithTimeout(ctx, hostGitCheckoutTimeout)
	defer cancel()

	maxKB := gitMaxRepoKB()
	info, err := access.Repository(ctx)
	if err != nil || int64(info.Size) > maxKB {
		return "", ErrGitImportFailed
	}
	tmp, err := os.MkdirTemp("", "evs-git-checkout-")
	if err != nil {
		return "", ErrGitImportFailed
	}
	defer os.RemoveAll(tmp)

	repo := filepath.Join(tmp, "repo")
	fetchCtx, cancelFetch := context.WithCancel(ctx)
	defer cancelFetch()
	cmd := hostGitCheckoutCommand(fetchCtx, tmp, repo, url, ref, maxKB, access.HTTPHeader(), release)
	var stderr gitCheckoutTail
	if output != nil {
		cmd.Stderr = &stderr
	}
	stdout, err := runHostGitCheckout(fetchCtx, cancelFetch, cmd, maxKB)
	// Child diagnostics can reflect the credential. Scrub the exact token
	// and derived Basic header before diagnostics can leave this method.
	if output != nil {
		if errors.Is(err, errHostGitCheckoutTooLarge) {
			output(errHostGitCheckoutTooLarge.Error())
		}
		output(access.Redact(stderr.String()))
	}
	if err != nil {
		return "", ErrGitImportFailed
	}
	sha, err := gitCommandResult(&ExecResult{Stdout: string(stdout)}, nil)
	if err != nil {
		return "", err
	}
	if err := m.copyGitCheckout(ctx, id, dir, repo, release); err != nil {
		return "", ErrGitImportFailed
	}
	return sha, nil
}

func hostGitCheckoutCommand(ctx context.Context, tmp, repo, url, ref string, maxKB int64, header string, release bool) *exec.Cmd {
	// Cap individual pack and worktree files in KiB. The directory monitor
	// also accounts for growth spread across multiple files.
	const setup = `
ulimit -f "$4"
IFS= read -r EVS_GIT_HTTP_HEADER
# Keep index-pack single-threaded and stream large checkout blobs.
git() {
  command git -c pack.threads=1 -c core.bigFileThreshold=16m "$@"
}
`
	script := gitCloneScript + `
clone_repo "$1" "$2" "$3"
git -C "$1" rev-parse HEAD`
	if release {
		script = gitFetch + `
mkdir -- "$1"
cd "$1"
fetch_release "$2" "$3"
git rev-parse HEAD`
	}
	cmd := exec.CommandContext(ctx, "/bin/bash", "-ec", setup+gitNetworking+script, "git-source", repo, url, ref, strconv.FormatInt(maxKB, 10))
	cmd.Dir = tmp
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + tmp, "LANG=C", "GIT_ALLOW_PROTOCOL=https", "GIT_TERMINAL_PROMPT=0"}
	for _, key := range []string{"HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "https_proxy", "http_proxy", "no_proxy", "SSL_CERT_FILE", "SSL_CERT_DIR"} {
		if value, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	cmd.Stdin = strings.NewReader(header + "\n")
	return cmd
}

func runHostGitCheckout(ctx context.Context, cancel context.CancelFunc, cmd *exec.Cmd, maxKB int64) ([]byte, error) {
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := startHostGitCheckout(cmd); err != nil {
		return nil, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case err := <-done:
			if err != nil {
				return nil, err
			}
			return stdout.Bytes(), checkHostGitCheckoutSize(ctx, cmd.Dir, maxKB*1024)
		case <-ctx.Done():
			<-done
			return nil, ctx.Err()
		case <-ticker.C:
			if err := checkHostGitCheckoutSize(ctx, cmd.Dir, maxKB*1024); err != nil {
				cancel()
				<-done
				return nil, err
			}
		}
	}
}

func checkHostGitCheckoutSize(ctx context.Context, dir string, remaining int64) error {
	return filepath.WalkDir(dir, func(_ string, entry fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil {
			var info fs.FileInfo
			info, err = entry.Info()
			if err == nil {
				// Count filesystem allocation as well as logical bytes, including
				// directories and small files that round up to full disk blocks.
				remaining -= max(info.Size(), hostGitAllocatedBytes(info))
				if remaining < 0 {
					return errHostGitCheckoutTooLarge
				}
			}
		}
		if errors.Is(err, fs.ErrNotExist) {
			// Git may rename a temporary pack while it is being measured.
			return nil
		}
		return err
	})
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
	tar.Env = []string{"PATH=/usr/bin:/bin", "LANG=C"}
	stream, err := tar.StdoutPipe()
	if err != nil {
		return err
	}
	if err := tar.Start(); err != nil {
		return err
	}
	buf := make([]byte, chunkSize)
	args := []string{dir}
	for i := 0; ; i++ {
		n, readErr := io.ReadFull(stream, buf)
		if n > 0 {
			path := fmt.Sprintf("%s/%08d.part", staging, i)
			if err := m.backend.WriteFile(ctx, id, path, buf[:n]); err != nil {
				cancel()
				_ = tar.Wait()
				return err
			}
			args = append(args, path)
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
	install := `mv -nT -- "$tmp" "$dir"
test ! -d "$tmp"`
	if replace {
		install = `rm -rf -- "$dir"
mv -T -- "$tmp" "$dir"`
	}
	command := []string{"runuser", "-u", "sandbox", "--", "/bin/bash", "-euc", `
set -o pipefail
export LC_ALL=C
dir=$1
shift
parent=$(dirname -- "$dir")
mkdir -p -- "$parent"
tmp=$(mktemp -d "$parent/.checkout.XXXXXXXX")
trap 'rm -rf -- "$tmp"' EXIT
cat -- "$@" | tar -xzf - -C "$tmp" --no-same-owner --no-same-permissions
` + install, "git-tree"}
	return execQuiet(ctx, append(command, args...)...)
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
