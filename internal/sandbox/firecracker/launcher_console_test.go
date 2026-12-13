package firecracker

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestDirectStopJoinsLauncherReaper(t *testing.T) {
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	reaped := make(chan struct{})
	vm := &MicroVM{Process: cmd.Process, procDone: reaped}
	returned := make(chan struct{})
	go func() {
		defer close(returned)
		stopVMProcess(t.Context(), vm)
	}()
	// Delay completion after the launcher collects the child. The destroyer
	// cannot remove console.log until the launcher has recorded the exit.
	err := cmd.Wait()
	if err == nil || cmd.ProcessState == nil || cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		close(reaped)
		t.Fatalf("launcher lost the exit status: %v", err)
	}
	select {
	case <-returned:
		t.Error("stop returned before the launcher finished")
	case <-time.After(20 * time.Millisecond):
	}
	close(reaped)
	select {
	case <-returned:
	case <-time.After(2 * time.Second):
		t.Fatal("stop did not join the launcher")
	}
	stopVMProcess(t.Context(), vm)
}

func TestDirectLauncherSignalsCompletion(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("shell fixture unavailable")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "vmm")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexec sleep 30\n"), 0700); err != nil {
		t.Fatal(err)
	}
	launch, err := launchViaDirectExec(FirecrackerConfig{}, LaunchOptions{BinaryPath: path, WorkDir: dir, SandboxID: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	defer launch.killAndReap()
	if launch.procDone == nil {
		t.Fatal("no completion signal for the direct process")
	}
	stopVMProcess(t.Context(), &MicroVM{Process: launch.Process, procDone: launch.procDone})
	select {
	case <-launch.procDone:
	default:
		t.Fatal("teardown raced the direct process monitor")
	}
}

func TestReadConsoleTail(t *testing.T) {
	dir := t.TempDir()

	t.Run("missing file", func(t *testing.T) {
		got := readConsoleTail(filepath.Join(dir, "nope.log"), 1024)
		if !strings.HasPrefix(got, "<unavailable") {
			t.Fatalf("want <unavailable...>, got %q", got)
		}
	})

	t.Run("empty file", func(t *testing.T) {
		p := filepath.Join(dir, "empty.log")
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if got := readConsoleTail(p, 1024); got != "<empty>" {
			t.Fatalf("want <empty>, got %q", got)
		}
	})

	t.Run("whitespace only", func(t *testing.T) {
		p := filepath.Join(dir, "ws.log")
		if err := os.WriteFile(p, []byte("\n\n   \n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := readConsoleTail(p, 1024); got != "<empty>" {
			t.Fatalf("want <empty>, got %q", got)
		}
	})

	t.Run("short file returned whole", func(t *testing.T) {
		p := filepath.Join(dir, "short.log")
		if err := os.WriteFile(p, []byte("Kernel panic - not syncing"), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := readConsoleTail(p, 1024); got != "Kernel panic - not syncing" {
			t.Fatalf("unexpected: %q", got)
		}
	})

	t.Run("long file truncated to tail", func(t *testing.T) {
		p := filepath.Join(dir, "long.log")
		// 5000 'a' bytes then a distinctive panic marker at the very end.
		body := strings.Repeat("a", 5000) + "OOM-KILLER-MARKER"
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		got := readConsoleTail(p, 64)
		if int64(len(got)) > 64 {
			t.Fatalf("tail longer than cap: %d bytes", len(got))
		}
		// The end of the file (the part that matters for a crash) must
		// survive truncation; the head must be dropped.
		if !strings.HasSuffix(got, "OOM-KILLER-MARKER") {
			t.Fatalf("tail dropped the end-of-file marker: %q", got)
		}
	})
}
