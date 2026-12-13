package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/everstacklabs/everstack/internal/sandbox/toolbox"
)

func TestReleaseEnvironmentPrivateAndAtomic(t *testing.T) {
	const id = "0b510176-67e8-4537-9f30-120b6c44a340"
	parent := t.TempDir()
	dir := filepath.Join(parent, "releases")
	path := filepath.Join(dir, id+".env")
	stopped := 0
	write := func(release, content string) rpcResponse {
		raw, err := json.Marshal(toolbox.InstallReleaseEnvironmentRequest{ReleaseID: release, Environment: []byte(content)})
		if err != nil {
			t.Fatal(err)
		}
		return installReleaseEnvironment(dir, raw, func(release string) error {
			if release != id {
				t.Fatal("stopped wrong unit")
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatal("unit can still restart with credentials")
			}
			stopped++
			return nil
		})
	}
	if write("../other", "invalid").Error == "" || write(id, "a").Error != "" {
		t.Fatal("bad release path validation")
	}
	for name, want := range map[string]os.FileMode{dir: 0700, path: 0600} {
		info, err := os.Stat(name)
		if err != nil || info.Mode().Perm() != want {
			t.Fatal("wrong permissions", name, err)
		}
	}
	old, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	if write(id, "b").Error != "" {
		t.Fatal("failed to replace file")
	}
	buf := make([]byte, 1)
	if _, err = old.Read(buf); err != nil || string(buf) != "a" {
		t.Fatal("changed in place")
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "b" {
		t.Fatal("missing replacement")
	}
	for range 2 {
		if write(id, "").Error != "" {
			t.Fatal("retire failed")
		}
	}
	if stopped != 2 {
		t.Fatal("cleanup must also stop the release on retries")
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatal("leftover files")
	}
	link := filepath.Join(parent, "symlink")
	if err = os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	dir = link + "/"
	if write(id, "x").Error == "" {
		t.Fatal("followed directory symlink")
	}
	if handleRequest(rpcRequest{Method: toolbox.MethodInstallReleaseEnvironment}).Error == "" ||
		handleRequest(rpcRequest{Method: toolbox.MethodReleaseLink}).Error == "" {
		t.Fatal("exposed operation on shared dispatcher")
	}
	for _, p := range []string{"/run/evs-releases/" + id + ".env", "/proc/42/environ", "/proc/31/task/32/mem"} {
		if !privateGuestPath(p) {
			t.Fatal("downloadable", p)
		}
	}
	if privateGuestPath("/workspace/environ") {
		t.Fatal("unrelated file unavailable")
	}
}
