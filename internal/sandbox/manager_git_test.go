package sandbox

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDockerGitCloneSizeMonitorStopsActiveWriter(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "repo")
	finished := filepath.Join(dir, "finished")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "bash", "-ec", gitCloneSizeMonitor+`
clone_repo() {
  mkdir -- "$1"
  dd if=/dev/zero of="$1/pack" bs=1024 count=128 2>/dev/null
  sleep 10
  touch -- "$2"
}
checkout_with_size_limit "$1" 16 clone_repo "$1" "$2" ""
`, "test", target, finished)
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil || err == nil || !strings.Contains(string(out), "repository exceeded clone size limit") {
		t.Fatalf("expected the size monitor to kill an active clone: %v (%v) %s", err, ctx.Err(), out)
	}
	if _, err := os.Stat(finished); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("oversize clone continued after the monitor fired: %v", err)
	}
}
