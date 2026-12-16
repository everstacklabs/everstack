package sandbox

import (
	"context"
	"errors"
	"path"
	"strings"
	"testing"
)

func TestIsProtectedSandboxPath(t *testing.T) {
	cases := []struct {
		path    string
		workDir string
		want    bool
	}{
		// The OS and the top level.
		{"/", "", true},
		{"/usr", "", true},
		{"/usr/bin/env", "", true},
		{"/usr/local/bin/sandbox-agent", "", true},
		{"/etc/passwd", "", true},
		{"/etc/sudoers.d/90-sandbox", "", true},
		{"/bin", "", true},
		{"/lib64/ld-linux-x86-64.so.2", "", true},
		{"/var/log/syslog", "", true},
		{"/opt/toolchain/bin/go", "", true},
		{"/.rock/metadata.yaml", "", true},
		{"/proc/1/environ", "", true},
		{"/workspace", "", true},
		{"/home", "", true},
		{"/home/sandbox", "", true},
		{"/root", "", true},
		{"/tmp", "", true},
		{"/var/tmp", "", true},
		{"/mydir", "", true},
		{"/workspace/../etc/passwd", "", true}, // cleaned to /etc/passwd

		// User files.
		{"/workspace/main.go", "", false},
		{"/workspace/.cargo", "", false},
		{"/workspace/node_modules/x/y", "", false},
		{"/home/sandbox/.bashrc", "", false},
		{"/home/sandbox/.npm-global/bin/pnpm", "", false},
		{"/root/notes.txt", "", false},
		{"/tmp/build.log", "", false},
		{"/var/tmp/cache", "", false},
		{"/mnt/bucket/file.csv", "", false},
		{"/data/vol/file", "", false},

		// Segment boundaries: a sibling with a shared prefix is not inside.
		{"/usrlocal/x", "", false},
		{"/etcetera/x", "", false},

		// A configured work dir inside a system tree makes its contents
		// user files, but never the dir itself.
		{"/opt/app/server.js", "/opt/app", false},
		{"/opt/app", "/opt/app", true},
		{"/opt/other/x", "/opt/app", true},

		// A work dir of "/" or inside the OS is ignored.
		{"/usr/bin/env", "/usr", true},
		{"/etc/passwd", "/", true},
		{"/usr/local/bin/sandbox-agent", "/usr/local", true},
		{"/etc/app/conf", "/etc/app", true},

		// Folders above the work dir take it with them.
		{"/srv/app", "/srv/app/src", true},
		{"/srv/app/src", "/srv/app/src", true},
		{"/srv/app/src/main.go", "/srv/app/src", false},
		{"/srv/other", "/srv/app/src", false},

		// Relative paths are never treated as user files.
		{"etc/passwd", "", true},
	}
	for _, c := range cases {
		if got := IsProtectedSandboxPath(c.path, c.workDir); got != c.want {
			t.Errorf("IsProtectedSandboxPath(%q, %q) = %v, want %v", c.path, c.workDir, got, c.want)
		}
	}
}

func TestCleanSandboxAbsPath(t *testing.T) {
	for _, bad := range []string{"", "  ", "-rf", "workspace/x", "/workspace/a\nb", "/workspace/a\x00"} {
		if _, err := CleanSandboxAbsPath(bad); err == nil {
			t.Errorf("CleanSandboxAbsPath(%q) accepted, want error", bad)
		}
	}
	// No trimming: a trailing space names a different file.
	if got, err := CleanSandboxAbsPath("/workspace/a "); err != nil || got != "/workspace/a " {
		t.Fatalf("CleanSandboxAbsPath kept-space = %q, %v", got, err)
	}
	got, err := CleanSandboxAbsPath("/workspace/./a/../b")
	if err != nil || got != "/workspace/b" {
		t.Fatalf("CleanSandboxAbsPath = %q, %v", got, err)
	}
}

// realpathBackend answers `realpath -m -- <dirs...>` from a symlink map
// (link dir -> target dir) and records every other exec.
type realpathBackend struct {
	Backend
	links     map[string]string
	failRP    bool
	busybox   bool // no `realpath -m` / "--", plain realpath only
	execCalls [][]string
}

func (b *realpathBackend) Exec(_ context.Context, _ string, req ExecRequest) (*ExecResult, error) {
	if len(req.Command) >= 1 && req.Command[0] == "realpath" {
		if b.failRP {
			return &ExecResult{ExitCode: 1, Stderr: "realpath: not found"}, nil
		}
		args := req.Command[1:]
		if len(args) >= 2 && args[0] == "-m" && args[1] == "--" {
			if b.busybox {
				return &ExecResult{ExitCode: 1, Stderr: "realpath: -m: No such file or directory"}, nil
			}
			args = args[2:]
		}
		var out []string
		for _, d := range args {
			out = append(out, b.resolve(d))
		}
		return &ExecResult{Stdout: strings.Join(out, "\n") + "\n"}, nil
	}
	b.execCalls = append(b.execCalls, req.Command)
	return &ExecResult{}, nil
}

func (b *realpathBackend) resolve(d string) string {
	for link, target := range b.links {
		if d == link {
			return target
		}
		if strings.HasPrefix(d, link+"/") {
			return path.Join(target, strings.TrimPrefix(d, link+"/"))
		}
	}
	return d
}

func newGuardManager(b *realpathBackend) (*SandboxManager, *Instance) {
	inst := &Instance{ID: "sbx_1", Config: InstanceConfig{WorkDir: "/workspace", SessionID: "sess-1"}}
	m := &SandboxManager{
		backend:            b,
		instances:          map[string]*Instance{"sess-1": inst},
		instancesBySandbox: map[string]*Instance{"sbx_1": inst},
	}
	return m, inst
}

func TestGuardDestructivePaths(t *testing.T) {
	ctx := context.Background()
	b := &realpathBackend{links: map[string]string{"/workspace/link": "/usr/lib"}}
	m, inst := newGuardManager(b)

	if err := m.GuardDestructivePaths(ctx, inst, "/workspace/a.txt", "/tmp/b"); err != nil {
		t.Fatalf("user files refused: %v", err)
	}
	if err := m.GuardDestructivePaths(ctx, inst, "/usr/bin/env"); !errors.Is(err, ErrProtectedPath) {
		t.Fatalf("/usr/bin/env: got %v, want ErrProtectedPath", err)
	}
	// Symlinked parent escapes into a system tree.
	if err := m.GuardDestructivePaths(ctx, inst, "/workspace/link/libc.so.6"); !errors.Is(err, ErrProtectedPath) {
		t.Fatalf("symlink escape: got %v, want ErrProtectedPath", err)
	}
	// The link itself is a user file: rm removes the link, not the target.
	if err := m.GuardDestructivePaths(ctx, inst, "/workspace/link"); err != nil {
		t.Fatalf("removing the link itself refused: %v", err)
	}
	// One bad path refuses the whole set.
	if err := m.GuardDestructivePaths(ctx, inst, "/workspace/a", "/etc/hosts"); !errors.Is(err, ErrProtectedPath) {
		t.Fatalf("mixed set: got %v, want ErrProtectedPath", err)
	}
	// Fails closed when the guest cannot resolve.
	b.failRP = true
	if err := m.GuardDestructivePaths(ctx, inst, "/workspace/a"); err == nil {
		t.Fatal("unresolvable path accepted, want error")
	}
}

func TestGuardedPathsRejectsOptionInjection(t *testing.T) {
	b := &realpathBackend{}
	m, inst := newGuardManager(b)
	_, err := m.guardedPaths(context.Background(), inst, "-rf", "/usr")
	if !errors.Is(err, ErrInvalidSandboxPath) {
		t.Fatalf("got %v, want ErrInvalidSandboxPath", err)
	}
	if len(b.execCalls) != 0 {
		t.Fatalf("exec ran on a refused set: %v", b.execCalls)
	}
}

func TestSessionFileHelpersGuardAndSeparateOptions(t *testing.T) {
	ctx := context.Background()
	b := &realpathBackend{}
	m, _ := newGuardManager(b)

	if err := m.DeleteFile(ctx, "sess-1", []string{"/etc/passwd"}); !errors.Is(err, ErrProtectedPath) {
		t.Fatalf("DeleteFile /etc/passwd: got %v, want ErrProtectedPath", err)
	}
	if err := m.DeleteDirectories(ctx, "sess-1", []string{"/usr"}); !errors.Is(err, ErrProtectedPath) {
		t.Fatalf("DeleteDirectories /usr: got %v, want ErrProtectedPath", err)
	}
	if err := m.MoveFile(ctx, "sess-1", "/workspace/x", "/etc/passwd"); !errors.Is(err, ErrProtectedPath) {
		t.Fatalf("MoveFile onto /etc/passwd: got %v, want ErrProtectedPath", err)
	}
	if err := m.MoveFile(ctx, "sess-1", "/usr/bin/env", "/workspace/env"); !errors.Is(err, ErrProtectedPath) {
		t.Fatalf("MoveFile /usr/bin/env away: got %v, want ErrProtectedPath", err)
	}
	if len(b.execCalls) != 0 {
		t.Fatalf("exec ran for refused operations: %v", b.execCalls)
	}

	if err := m.DeleteFile(ctx, "sess-1", []string{"/workspace/a.txt"}); err != nil {
		t.Fatalf("DeleteFile user file: %v", err)
	}
	if err := m.MoveFile(ctx, "sess-1", "/workspace/a", "/workspace/b"); err != nil {
		t.Fatalf("MoveFile user file: %v", err)
	}
	want := [][]string{
		{"rm", "-f", "--", "/workspace/a.txt"},
		{"mv", "-T", "--", "/workspace/a", "/workspace/b"},
	}
	if len(b.execCalls) != len(want) {
		t.Fatalf("exec calls: %v", b.execCalls)
	}
	for i := range want {
		if strings.Join(b.execCalls[i], " ") != strings.Join(want[i], " ") {
			t.Errorf("exec %d = %v, want %v", i, b.execCalls[i], want[i])
		}
	}
}

func TestGuardFallsBackToPlainRealpath(t *testing.T) {
	ctx := context.Background()
	b := &realpathBackend{busybox: true, links: map[string]string{"/workspace/link": "/usr/lib"}}
	m, inst := newGuardManager(b)
	if err := m.GuardDestructivePaths(ctx, inst, "/workspace/a.txt"); err != nil {
		t.Fatalf("BusyBox user file refused: %v", err)
	}
	if err := m.GuardDestructivePaths(ctx, inst, "/workspace/link/libc.so.6"); !errors.Is(err, ErrProtectedPath) {
		t.Fatalf("BusyBox symlink escape: got %v, want ErrProtectedPath", err)
	}
}

// find reads a leading "-", "(" or "!" as part of its expression, so a search
// or listing rooted at "-delete" used to remove files.
func TestFindRootIsNeverAnExpression(t *testing.T) {
	for in, want := range map[string]string{
		"-delete": "./-delete", "(": "./(", "!": "./!", "src": "./src", "": "./",
		".": ".", "./src": "./src", "../src": "./../src", "/": "/", "/workspace/-delete": "/workspace/-delete",
	} {
		if got := FindRoot(in); got != want {
			t.Errorf("FindRoot(%q) = %q, want %q", in, got, want)
		}
	}

	b := &silentRecordingBackend{}
	inst := &Instance{ID: "sbx_1", Config: InstanceConfig{SessionID: "sess-1"}}
	m := &SandboxManager{backend: b, instances: map[string]*Instance{"sess-1": inst}, instancesBySandbox: map[string]*Instance{"sbx_1": inst}}
	if _, err := m.SearchFiles(context.Background(), "sess-1", "-delete", "x", 10); err != nil {
		t.Fatal(err)
	}
	if got := b.reqs[0].Command[:2]; got[0] != "find" || got[1] != "./-delete" {
		t.Fatalf("search command = %q", got)
	}
}
