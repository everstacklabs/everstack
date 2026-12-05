package main

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

// fallbackLoginShells is the preference order when neither the caller nor
// /etc/passwd names a usable shell: zsh (completion, line editing and the
// prompt the images ship in /etc/everstack/shell.zsh), then bash, then sh.
var fallbackLoginShells = []string{
	"/usr/bin/zsh", "/bin/zsh",
	"/usr/bin/bash", "/bin/bash",
	"/bin/sh",
}

// resolveLoginShell picks the shell a console session runs. Order: an
// explicit request (shell_open's "shell" param), the user's passwd shell,
// then fallbackLoginShells. A candidate must be an absolute path to an
// executable file; nologin and false are skipped, since a console that
// exits immediately is never what the caller wants. The result is always
// non-empty (it bottoms out at /bin/sh).
func resolveLoginShell(requested, passwdShell string, executable func(string) bool) string {
	candidates := append([]string{requested, passwdShell}, fallbackLoginShells...)
	for _, c := range candidates {
		if !filepath.IsAbs(c) {
			continue
		}
		switch filepath.Base(c) {
		case "nologin", "false":
			continue
		}
		if executable(c) {
			return c
		}
	}
	return "/bin/sh"
}

// passwdShell returns the login shell field of name's entry in the passwd
// file at path, or "" when the file or entry is missing. os/user does not
// expose the shell, so this reads the file directly.
func passwdShell(path, name string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Split(sc.Text(), ":")
		if len(fields) == 7 && fields[0] == name {
			return strings.TrimSpace(fields[6])
		}
	}
	return ""
}

// isExecutableFile reports whether path is a regular file with any execute
// bit set.
func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}
