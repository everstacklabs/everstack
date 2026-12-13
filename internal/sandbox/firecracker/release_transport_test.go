package firecracker

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/toolbox"
)

func TestReleaseVMIdentityAndVsock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vm")
	// Darwin's Unix-domain path limit can be shorter than t.TempDir.
	if len(path) > 95 {
		path = fmt.Sprintf("/tmp/evs-vsock-%d", time.Now().UnixNano())
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	vm := &MicroVM{Config: sandbox.InstanceConfig{TenantID: "tenant", OwnerRunID: "boot"}, Vsock: NewVsockClient(3, path)}
	vm.Lifecycle.Init(LifecycleHealthy)
	b := &FirecrackerBackend{vms: map[string]*MicroVM{"main": vm}}
	target := sandbox.ReleaseTarget{SandboxID: "main", TenantID: "tenant", OwnerRunID: "boot", ReleaseID: "0b510176-67e8-4537-9f30-120b6c44a340"}
	for _, mutate := range []func(*sandbox.ReleaseTarget){
		func(t *sandbox.ReleaseTarget) { t.SandboxID = "other" },
		func(t *sandbox.ReleaseTarget) { t.OwnerRunID = "other" },
		func(t *sandbox.ReleaseTarget) { t.OwnerRunID = "" },
		func(t *sandbox.ReleaseTarget) { t.TenantID = "other" },
		func(t *sandbox.ReleaseTarget) { t.ReleaseID = "../tmp" },
	} {
		bad := target
		mutate(&bad)
		if err := b.InstallReleaseEnvironment(t.Context(), bad, []byte("secret")); !errors.Is(err, sandbox.ErrReleaseTarget) {
			t.Fatal("unchecked file delivery")
		}
		if _, err := b.DialReleaseLink(t.Context(), bad, []byte("config")); !errors.Is(err, sandbox.ErrReleaseTarget) {
			t.Fatal("unchecked link")
		}
	}
	served := make(chan error, 1)
	go func() {
		for _, method := range []string{toolbox.MethodInstallReleaseEnvironment, toolbox.MethodReleaseLink} {
			c, err := listener.Accept()
			if err != nil {
				served <- err
				return
			}
			defer c.Close()
			c.SetDeadline(time.Now().Add(3 * time.Second))
			if line, err := readLineUnbuffered(c, 64); err != nil || line != "CONNECT 1024" {
				served <- errors.New("bad vsock preamble")
				return
			}
			fmt.Fprint(c, "OK 22\n")
			var req struct {
				Method string
				Params json.RawMessage
			}
			var body struct {
				ReleaseID   string `json:"release_id"`
				Environment []byte
				GuestConfig []byte `json:"guest_config"`
			}
			if json.NewDecoder(c).Decode(&req) != nil || req.Method != method || json.Unmarshal(req.Params, &body) != nil || body.ReleaseID != target.ReleaseID ||
				(method == toolbox.MethodReleaseLink && string(body.GuestConfig) != "config") ||
				(method == toolbox.MethodInstallReleaseEnvironment && string(body.Environment) != "secret") {
				served <- errors.New("invalid host-only request")
				return
			}
			fmt.Fprint(c, "{\"result\":\"ok\"}\nSSH")
		}
		served <- nil
	}()
	if err = b.InstallReleaseEnvironment(t.Context(), target, []byte("secret")); err != nil {
		t.Fatal(err)
	}
	conn, err := b.DialReleaseLink(t.Context(), target, []byte("config"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err = <-served; err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 3)
	if _, err = io.ReadFull(conn, buf); err != nil || string(buf) != "SSH" {
		t.Fatal("lost first SSH bytes")
	}
	vm.Lifecycle.MustTransition("main", LifecycleTerminating)
	if err := b.InstallReleaseEnvironment(t.Context(), target, nil); !errors.Is(err, sandbox.ErrReleaseTarget) {
		t.Fatal("accepted terminating VM")
	}
}
