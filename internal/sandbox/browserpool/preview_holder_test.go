package browserpool

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Opt in with a local build of Dockerfile.browser. This probes whether a
// same-uid process can open the holder's memory for writing, without writing
// any data, attaching a debugger, or running any untrusted code.
func TestPreviewHolderIsolation(t *testing.T) {
	image := os.Getenv("EVS_TEST_PREVIEW_IMAGE")
	if image == "" {
		t.Skip("set EVS_TEST_PREVIEW_IMAGE to test the Linux holder in Docker")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	docker := func(args ...string) string {
		t.Helper()
		b, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
		require.NoError(t, err, "%s", b)
		return strings.TrimSpace(string(b))
	}
	start := func(entry string, args ...string) string {
		t.Helper()
		cmd := []string{"run", "--pull=never", "-d", "--rm", "--read-only", "--network=none",
			"--tmpfs=/tmp:rw,size=16m,mode=1777", "--user=10001:10001", "--cap-drop=ALL",
			"--security-opt=no-new-privileges", "--entrypoint", entry, image}
		id := docker(append(cmd, args...)...)
		require.Regexp(t, "^[a-f0-9]{64}$", id)
		t.Cleanup(func() {
			cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
			defer stop()
			_ = exec.CommandContext(cleanup, "docker", "rm", "-f", id).Run()
		})
		return id
	}
	filters := func(id string) int {
		t.Helper()
		for _, line := range strings.Split(docker("exec", id, "/bin/cat", "/proc/1/status"), "\n") {
			if count, ok := strings.CutPrefix(line, "Seccomp_filters:"); ok {
				n, err := strconv.Atoi(strings.TrimSpace(count))
				require.NoError(t, err)
				return n
			}
		}
		t.Fatal("kernel does not expose Seccomp_filters")
		return 0
	}
	writable := func(id string) bool {
		t.Helper()
		// count=0, conv=notrunc: only exercise the kernel's open check.
		b, err := exec.CommandContext(ctx, "docker", "exec", id, "/bin/dd", "if=/dev/null", "of=/proc/1/mem",
			"count=0", "conv=notrunc", "status=none").CombinedOutput()
		if err != nil {
			require.Contains(t, string(b), "Permission denied")
		}
		return err == nil
	}
	old := start("/bin/sleep", "45")
	scope := docker("exec", old, "/bin/cat", "/proc/sys/kernel/yama/ptrace_scope")
	before := writable(old)
	if scope == "0" {
		require.True(t, before, "legacy control did not reproduce on this host")
	}
	cfg := testConfig()
	cfg.PreviewNamespace = previewNS
	pod := (&kubernetesRuntime{cfg: cfg}).previewPod("hold")
	holder := pod.Spec.Containers[0]
	id := start(holder.Command[0], holder.Args...)
	require.Eventually(t, func() bool {
		return exec.CommandContext(ctx, "docker", "exec", id, "/usr/bin/test", "-f", "/tmp/.capture-ready").Run() == nil
	}, 5*time.Second, 100*time.Millisecond)
	after := writable(id)
	require.False(t, after)
	oldFilters, newFilters := filters(old), filters(id)
	require.Greater(t, newFilters, oldFilters)
	t.Logf("ptrace_scope=%s writable old=%t new=%t filters old=%d new=%d", scope, before, after, oldFilters, newFilters)
	// The single exec path must also fail closed if PID 1 never signalled.
	cmd := exec.CommandContext(ctx, "docker", "exec", old, previewLauncher, "--capture")
	started := time.Now()
	out, err := cmd.CombinedOutput()
	var failure *exec.ExitError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, 1, failure.ExitCode())
	require.Empty(t, out)
	require.GreaterOrEqual(t, time.Since(started), 2*time.Second)
}
