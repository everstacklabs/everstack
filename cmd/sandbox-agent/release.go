package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox/toolbox"
)

// Called only from the host's vsock dispatcher. The request has no directory,
// filename or permissions. systemd reads this file from /run (tmpfs) as root.
func installReleaseEnvironment(dir string, raw json.RawMessage, stop func(string) error) rpcResponse {
	failed := rpcResponse{Error: "release environment unavailable"}
	var req toolbox.InstallReleaseEnvironmentRequest
	if json.Unmarshal(raw, &req) != nil || !toolbox.ValidReleaseID(req.ReleaseID) || len(req.Environment) > toolbox.MaxEnvironmentFile {
		return failed
	}
	dir = filepath.Clean(dir)
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return failed
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 || int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
		return failed
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return failed
	}
	defer root.Close()
	name := req.ReleaseID + ".env"
	if len(req.Environment) == 0 {
		if err := root.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
			return failed
		}
		// Removing the required EnvironmentFile first fences a concurrent
		// start or systemd restart. Stop only the exact release on this boot.
		if err := stop(req.ReleaseID); err != nil {
			return failed
		}
		return rpcResponse{Result: "ok"}
	}
	tmp := "." + rand.Text()
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return failed
	}
	defer root.Remove(tmp)
	_, writeErr := f.Write(req.Environment)
	if f.Close() != nil || writeErr != nil || root.Rename(tmp, name) != nil {
		return failed
	}
	return rpcResponse{Result: "ok"}
}

func stopReleaseUnit(id string) error {
	if !toolbox.ValidReleaseID(id) {
		return errors.New("invalid release")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 9*time.Second)
	defer cancel()
	unit := "evs-release-" + id + ".service"
	if err := exec.CommandContext(ctx, "systemctl", "stop", unit).Run(); err == nil {
		return nil
	}
	// A transient --collect unit disappears after stopping. Treat only a
	// positive observation of an inactive or missing unit as success.
	state, err := exec.CommandContext(ctx, "systemctl", "show", "--property=ActiveState", "--value", unit).Output()
	if err == nil && strings.TrimSpace(string(state)) == "inactive" {
		return nil
	}
	return errors.New("could not confirm release stop")
}

// Avoid leaking runtime secrets via a file download, including symlinks.
// Inspect the file already opened. The VM administrator and any process
// deliberately copying out a credential remain trusted.
func privateGuestFile(f *os.File) bool {
	path := filepath.Clean(f.Name())
	if runtime.GOOS == "linux" {
		resolved, err := os.Readlink("/proc/self/fd/" + strconv.Itoa(int(f.Fd())))
		if err != nil {
			return true
		}
		path = resolved
	}
	return privateGuestPath(path)
}

func privateGuestPath(path string) bool {
	return strings.HasPrefix(path, toolbox.ReleaseDirectory) ||
		strings.HasPrefix(path, "/proc/") && (filepath.Base(path) == "environ" || filepath.Base(path) == "mem")
}
