package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestInteractiveShellCommand_Shape(t *testing.T) {
	argv := InteractiveShellCommand()
	if len(argv) != 3 || argv[0] != "/bin/sh" || argv[1] != "-c" {
		t.Fatalf("argv = %q, want /bin/sh -c <script>", argv)
	}
	if strings.Contains(argv[2], "PS1") {
		t.Fatal("the console command must not inject a prompt; the image's shell config owns it")
	}
}

// TestInteractiveShellCommand_ParsesUnderSh checks the probe is valid POSIX
// sh (dash on Ubuntu, busybox on Alpine), not just bash.
func TestInteractiveShellCommand_ParsesUnderSh(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh on PATH")
	}
	if out, err := exec.Command(sh, "-n", "-c", InteractiveShellCommand()[2]).CombinedOutput(); err != nil {
		t.Fatalf("sh -n: %v: %s", err, out)
	}
}

// TestInteractiveShellCommand_Fallback runs the probe's candidate loop with
// the exec replaced by an echo, against a fake filesystem layout.
func TestInteractiveShellCommand_Fallback(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh on PATH")
	}
	dir := t.TempDir()
	mk := func(name string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	zsh, bash, nologin := mk("zsh"), mk("bash"), mk("nologin")
	script := InteractiveShellCommand()[2]
	// Point the candidates at the fake files and print instead of exec.
	script = strings.NewReplacer(
		// An empty getent result also probes /etc/passwd. Keep that fallback
		// empty even when the machine running the test has a login shell.
		"/etc/passwd", os.DevNull,
		"/usr/bin/zsh /bin/zsh", zsh,
		"/usr/bin/bash /bin/bash", bash,
		`exec "$c" -l`, `{ echo "$c"; exit 0; }`,
		"exec /bin/sh -l", "echo /bin/sh",
	).Replace(script)
	run := func(passwdShell string) string {
		// Stub the passwd lookup by overriding getent.
		stub := filepath.Join(dir, "bin")
		_ = os.MkdirAll(stub, 0o755)
		getent := "#!/bin/sh\necho 'me:x:1:1::/h:" + passwdShell + "'\n"
		if err := os.WriteFile(filepath.Join(stub, "getent"), []byte(getent), 0o755); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("sh", "-c", script)
		cmd.Env = append(os.Environ(), "PATH="+stub+":"+os.Getenv("PATH"))
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("probe: %v", err)
		}
		return strings.TrimSpace(string(out))
	}
	if got := run(bash); got != bash {
		t.Errorf("passwd bash: got %q, want %q", got, bash)
	}
	if got := run(nologin); got != zsh {
		t.Errorf("passwd nologin: got %q, want zsh %q", got, zsh)
	}
	if got := run(""); got != zsh {
		t.Errorf("no passwd shell: got %q, want zsh %q", got, zsh)
	}
	if got := run(filepath.Join(dir, "missing")); got != zsh {
		t.Errorf("missing passwd shell: got %q, want zsh %q", got, zsh)
	}
	if err := os.Remove(zsh); err != nil {
		t.Fatal(err)
	}
	if got := run(""); got != bash {
		t.Errorf("no zsh: got %q, want bash %q", got, bash)
	}
	if err := os.Remove(bash); err != nil {
		t.Fatal(err)
	}
	if got := run(""); got != "/bin/sh" {
		t.Errorf("no bash: got %q, want /bin/sh", got)
	}
}
