package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveLoginShell(t *testing.T) {
	has := func(paths ...string) func(string) bool {
		set := map[string]bool{}
		for _, p := range paths {
			set[p] = true
		}
		return func(p string) bool { return set[p] }
	}
	cases := []struct {
		name      string
		requested string
		passwd    string
		exec      func(string) bool
		want      string
	}{
		{"passwd shell wins", "", "/usr/bin/zsh", has("/usr/bin/zsh", "/bin/bash"), "/usr/bin/zsh"},
		{"explicit request wins", "/bin/bash", "/usr/bin/zsh", has("/usr/bin/zsh", "/bin/bash"), "/bin/bash"},
		{"missing request falls through", "/opt/fish", "/usr/bin/zsh", has("/usr/bin/zsh"), "/usr/bin/zsh"},
		{"legacy rootfs: passwd bash", "", "/bin/bash", has("/bin/bash", "/usr/bin/zsh"), "/bin/bash"},
		{"no passwd entry prefers zsh", "", "", has("/usr/bin/zsh", "/bin/bash", "/bin/sh"), "/usr/bin/zsh"},
		{"no zsh falls back to bash", "", "", has("/bin/bash", "/bin/sh"), "/bin/bash"},
		{"nologin is skipped", "", "/usr/sbin/nologin", has("/usr/sbin/nologin", "/bin/bash"), "/bin/bash"},
		{"false is skipped", "", "/bin/false", has("/bin/false", "/bin/zsh"), "/bin/zsh"},
		{"relative path is skipped", "zsh", "", has("zsh", "/bin/bash"), "/bin/bash"},
		{"nothing executable bottoms out at sh", "", "", has(), "/bin/sh"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveLoginShell(tc.requested, tc.passwd, tc.exec); got != tc.want {
				t.Fatalf("resolveLoginShell(%q, %q) = %q, want %q", tc.requested, tc.passwd, got, tc.want)
			}
		})
	}
}

func TestPasswdShell(t *testing.T) {
	path := filepath.Join(t.TempDir(), "passwd")
	data := "root:x:0:0:root:/root:/bin/bash\n" +
		"sandboxer:x:1001:1001::/home/sandboxer:/bin/sh\n" +
		"sandbox:x:1000:1000::/home/sandbox:/usr/bin/zsh\n" +
		"broken:line\n"
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"sandbox": "/usr/bin/zsh", // not confused by the "sandboxer" prefix
		"root":    "/bin/bash",
		"missing": "",
		"broken":  "",
	} {
		if got := passwdShell(path, name); got != want {
			t.Errorf("passwdShell(%q) = %q, want %q", name, got, want)
		}
	}
	if got := passwdShell(filepath.Join(t.TempDir(), "nope"), "sandbox"); got != "" {
		t.Errorf("missing file: got %q, want empty", got)
	}
}

func TestIsExecutableFile(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "exe")
	plain := filepath.Join(dir, "plain")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plain, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !isExecutableFile(exe) {
		t.Error("exe: want executable")
	}
	if isExecutableFile(plain) || isExecutableFile(dir) || isExecutableFile(filepath.Join(dir, "missing")) {
		t.Error("non-executables reported executable")
	}
}
