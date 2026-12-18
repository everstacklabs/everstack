package sandbox

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"
)

// ErrProtectedPath marks a destructive file operation (delete, or a move
// that removes or overwrites something) aimed at a sandbox's system
// files. Callers map it to 403.
//
// Scope: this guards the file API and the console's file browser only.
// The sandbox user still has sudo in the shell, so a person can still
// remove anything there on purpose. The point is that no click or API
// call on a file can break the sandbox's operating system by accident,
// and those calls run as root on the Firecracker guest.
var ErrProtectedPath = errors.New("protected system path")

// protectedSystemTrees are the operating system trees of a sandbox image.
// The tree root and everything under it is protected, apart from the
// carve-outs in userTreesInsideSystem.
var protectedSystemTrees = []string{
	"/bin", "/boot", "/dev", "/etc", "/lib", "/lib32", "/lib64", "/libx32",
	"/opt", "/proc", "/run", "/sbin", "/snap", "/sys", "/usr", "/var",
	"/.rock", "/lost+found",
}

// userTreesInsideSystem are user-writable trees that live under a
// protected system tree. Their contents are user files; the tree root
// itself stays protected.
var userTreesInsideSystem = []string{"/var/tmp"}

// IsProtectedSandboxPath reports whether p (an absolute, cleaned path
// inside the sandbox) must not be deleted, moved away or overwritten by
// the file API. workDir is the sandbox's configured working directory;
// its contents are always user files, its root is not deletable.
//
// Rules, in order:
//  1. "/" and every top-level entry (/workspace, /home, /tmp, /usr, ...)
//     is protected: those are the sandbox's anchors.
//  2. /home/<user> itself is protected (removing it breaks the login).
//  3. Anything strictly inside the work dir or a user tree is a user file.
//  4. Anything inside a system tree is protected.
//  5. Everything else (deeper than the top level, outside system trees)
//     is a user file.
func IsProtectedSandboxPath(p, workDir string) bool {
	p = path.Clean(p)
	if !strings.HasPrefix(p, "/") {
		// Relative paths resolve against an unknown cwd. Treat as protected;
		// callers clean and require absolute paths before getting here.
		return true
	}
	if p == "/" || path.Dir(p) == "/" {
		return true
	}
	if path.Dir(p) == "/home" {
		return true
	}
	if wd := userWorkDirAnchor(workDir); wd != "" {
		// The work dir and every folder above it: removing /srv/app takes
		// a /srv/app/src work dir with it.
		if p == wd || pathWithin(wd, p) {
			return true
		}
		if pathWithin(p, wd) {
			return false
		}
	}
	for _, t := range userTreesInsideSystem {
		if p == t {
			return true
		}
		if pathWithin(p, t) {
			return false
		}
	}
	for _, t := range protectedSystemTrees {
		if p == t || pathWithin(p, t) {
			return true
		}
	}
	return false
}

// userWorkDirAnchor returns the configured work dir when it is usable as
// a user tree. The tenant picks the work dir at create time, so one that
// sits in the OS (/, /usr/local, /etc/x) would turn system files into
// user files; those are ignored and the default rules apply. The one
// system tree that commonly holds apps, /opt, is accepted below its root
// (/opt/app).
func userWorkDirAnchor(workDir string) string {
	wd := strings.TrimSpace(workDir)
	if wd == "" {
		wd = DefaultWorkDir
	}
	if !strings.HasPrefix(wd, "/") {
		return ""
	}
	wd = path.Clean(wd)
	if wd == "/" {
		return ""
	}
	for _, t := range protectedSystemTrees {
		if wd == t {
			return ""
		}
		if pathWithin(wd, t) && t != "/opt" {
			return ""
		}
	}
	return wd
}

// pathWithin reports whether p is strictly inside dir, on a path-segment
// boundary (so /usrlocal is not inside /usr).
func pathWithin(p, dir string) bool {
	return strings.HasPrefix(p, dir+"/")
}

// CleanSandboxAbsPath validates an in-guest path for a file operation:
// absolute, no NUL or newline (resolution output is line based), cleaned.
func CleanSandboxAbsPath(p string) (string, error) {
	if p == "" {
		return "", fmt.Errorf("path is required")
	}
	if strings.ContainsAny(p, "\x00\n\r") {
		return "", fmt.Errorf("path contains invalid characters")
	}
	if !strings.HasPrefix(p, "/") {
		return "", fmt.Errorf("path must be absolute")
	}
	return path.Clean(p), nil
}

// FindRoot returns p in a form that find always reads as a starting point.
// find takes any leading argument beginning with "-", "(" or "!" as part of
// its expression, so a bare "-delete" would remove files. find has no "--"
// separator that prevents this. Relative paths keep their meaning.
func FindRoot(p string) string {
	if strings.HasPrefix(p, "/") || p == "." || strings.HasPrefix(p, "./") {
		return p
	}
	return "./" + p
}

// GuardDestructivePaths refuses a destructive operation when any of paths
// is, or resolves to, a protected system path. Each path must already be
// cleaned and absolute. Symlinks in the parent directories are resolved
// inside the guest (realpath), so /workspace/link/x with link -> /usr/lib
// is checked as /usr/lib/x. The final component is not followed: rm
// removes a symlink itself, and moves run as `mv -T`, which renames onto
// the destination path instead of following a symlinked folder into it.
//
// Fails closed: if the guest cannot resolve the parents, the operation is
// refused rather than run unchecked.
func (m *SandboxManager) GuardDestructivePaths(ctx context.Context, inst *Instance, paths ...string) error {
	if inst == nil {
		return fmt.Errorf("sandbox not found")
	}
	workDir := inst.Config.WorkDir
	parents := make([]string, 0, len(paths))
	for _, p := range paths {
		if IsProtectedSandboxPath(p, workDir) {
			return protectedPathError(p)
		}
		parents = append(parents, path.Dir(p))
	}
	if len(paths) == 0 {
		return nil
	}

	stdout, err := m.resolveGuestPaths(ctx, inst.ID, parents)
	if err != nil {
		return err
	}
	lines := strings.Split(strings.TrimRight(stdout, "\n"), "\n")
	if len(lines) != len(paths) {
		return fmt.Errorf("could not check the path inside the sandbox")
	}
	for i, p := range paths {
		resolvedParent := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(resolvedParent, "/") {
			return fmt.Errorf("could not check the path inside the sandbox")
		}
		resolved := path.Join(resolvedParent, path.Base(p))
		if IsProtectedSandboxPath(resolved, workDir) {
			return protectedPathError(p)
		}
	}
	return nil
}

// resolveGuestPaths prints the canonical form of each dir, one per line.
// GNU realpath (-m: the dir may not exist yet) first; BusyBox images have
// neither -m nor "--", so fall back to plain realpath, which needs the
// dirs to exist. Every path starts with "/", so none can be read as an
// option even without "--".
func (m *SandboxManager) resolveGuestPaths(ctx context.Context, sandboxID string, dirs []string) (string, error) {
	var lastErr string
	for _, argv := range [][]string{
		append([]string{"realpath", "-m", "--"}, dirs...),
		append([]string{"realpath"}, dirs...),
	} {
		res, err := m.backend.Exec(ctx, sandboxID, ExecRequest{
			Command:   argv,
			Timeout:   10 * time.Second,
			SilentLog: true,
		})
		if err != nil {
			return "", fmt.Errorf("could not check the path inside the sandbox: %w", err)
		}
		if res.ExitCode == 0 {
			return res.Stdout, nil
		}
		lastErr = strings.TrimSpace(res.Stderr)
	}
	return "", fmt.Errorf("could not check the path inside the sandbox: %s", lastErr)
}

func protectedPathError(p string) error {
	return fmt.Errorf("%w: %s is part of the sandbox system. Only your own files can be deleted or moved", ErrProtectedPath, p)
}

// guardedPaths cleans each raw caller path (absolute only) and refuses the
// set if any is a protected system path. Used by the session-keyed file
// helpers, whose callers pass paths straight from request bodies.
func (m *SandboxManager) guardedPaths(ctx context.Context, inst *Instance, raw ...string) ([]string, error) {
	cleaned := make([]string, 0, len(raw))
	for _, p := range raw {
		c, err := CleanSandboxAbsPath(p)
		if err != nil {
			return nil, fmt.Errorf("%w: %s", ErrInvalidSandboxPath, err.Error())
		}
		cleaned = append(cleaned, c)
	}
	if err := m.GuardDestructivePaths(ctx, inst, cleaned...); err != nil {
		return nil, err
	}
	return cleaned, nil
}

// ErrInvalidSandboxPath marks a file operation path that is empty,
// relative or malformed. Callers map it to 400.
var ErrInvalidSandboxPath = errors.New("invalid path")
