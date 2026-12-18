package docker

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/docker/docker/api/types/container"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/egress"
)

func TestSandboxInitOverridesOnlyIdleEntrypoint(t *testing.T) {
	for _, tc := range []struct {
		name     string
		entry    []string
		override bool
	}{
		{"published fullstack", []string{"sleep", "infinity"}, true},
		{"absolute sleep", []string{"/bin/sleep", "infinity"}, true},
		{"embedded base", nil, false},
		{"browser", []string{"/entrypoint.sh"}, false},
		{"custom script", []string{"sh", "-c", "sleep infinity"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &container.Config{}
			setSandboxInit(cfg, tc.entry, "init")
			if tc.override {
				if !slices.Equal(cfg.Entrypoint, []string{"/bin/sh", "-c"}) || !slices.Equal(cfg.Cmd, []string{"init"}) {
					t.Fatalf("idle entrypoint not replaced: %q %q", cfg.Entrypoint, cfg.Cmd)
				}
			} else if cfg.Entrypoint != nil || !slices.Equal(cfg.Cmd, []string{"sh", "-c", "init"}) {
				t.Fatalf("custom image startup changed: %q %q", cfg.Entrypoint, cfg.Cmd)
			}
		})
	}
}

func TestStartEgressControlFailsClosedForWhitelist(t *testing.T) {
	t.Parallel()

	b := &DockerBackend{}
	err := b.startEgressControl(context.Background(), "sbx-a", sandbox.InstanceConfig{NetworkMode: sandbox.NetworkWhitelist})
	if !errors.Is(err, sandbox.ErrAllowlistedNetworkUnavailable) {
		t.Fatalf("error = %v, want allowlisted network setup error", err)
	}
	if err.Error() != "Allowlisted network access is not available on this gateway: no egress controller is configured." {
		t.Fatalf("error = %q", err)
	}
}

func TestDestroyFunctionEnvironmentSkipsGracefulStop(t *testing.T) {
	stopCalls := 0
	removeCalls := 0
	backend := &DockerBackend{
		stop: func(context.Context, string, container.StopOptions) error {
			stopCalls++
			return nil
		},
		remove: func(_ context.Context, id string, options container.RemoveOptions) error {
			removeCalls++
			if id != "fn-function-a-1234" || !options.Force {
				t.Fatalf("remove id=%q options=%+v", id, options)
			}
			return nil
		},
	}
	if err := backend.Destroy(context.Background(), "fn-function-a-1234"); err != nil {
		t.Fatalf("destroy: %v", err)
	}
	if stopCalls != 0 || removeCalls != 1 {
		t.Fatalf("stop calls=%d remove calls=%d", stopCalls, removeCalls)
	}
}

func TestDestroyOrdinarySandboxKeepsGracefulStop(t *testing.T) {
	stopCalls := 0
	backend := &DockerBackend{
		stop: func(_ context.Context, id string, options container.StopOptions) error {
			stopCalls++
			if id != "sbx-session-a" || options.Timeout == nil || *options.Timeout != 5 {
				t.Fatalf("stop id=%q options=%+v", id, options)
			}
			return nil
		},
		remove: func(context.Context, string, container.RemoveOptions) error { return nil },
	}
	if err := backend.Destroy(context.Background(), "sbx-session-a"); err != nil {
		t.Fatalf("destroy: %v", err)
	}
	if stopCalls != 1 {
		t.Fatalf("stop calls=%d, want 1", stopCalls)
	}
}

func TestStartEgressControlSkipsUnrestrictedModes(t *testing.T) {
	t.Parallel()

	b := &DockerBackend{}
	for _, mode := range []sandbox.NetworkMode{sandbox.NetworkAllow, sandbox.NetworkDeny} {
		if err := b.startEgressControl(context.Background(), "sbx-a", sandbox.InstanceConfig{NetworkMode: mode}); err != nil {
			t.Fatalf("mode %s: %v", mode, err)
		}
	}
}

func TestStartEgressControlPropagatesSidecarFailure(t *testing.T) {
	t.Parallel()

	wantErr := errors.New("boom")
	b := &DockerBackend{egress: fakeEgressController{err: wantErr}}
	err := b.startEgressControl(context.Background(), "sbx-a", sandbox.InstanceConfig{NetworkMode: sandbox.NetworkWhitelist})
	if !errors.Is(err, wantErr) {
		t.Fatalf("error = %v, want wrapped %v", err, wantErr)
	}
}

func TestStartEgressControlPassesWhitelistConfig(t *testing.T) {
	t.Parallel()

	fake := &recordingEgressController{}
	b := &DockerBackend{egress: fake}
	cfg := sandbox.InstanceConfig{
		NetworkMode:  sandbox.NetworkWhitelist,
		AllowedHosts: []string{"example.com"},
		DNSServers:   []string{"1.1.1.1:53"},
	}
	if err := b.startEgressControl(context.Background(), "sbx-a", cfg); err != nil {
		t.Fatalf("startEgressControl: %v", err)
	}
	if fake.sandboxID != "sbx-a" || fake.cfg.Mode != egress.EgressWhitelist || fake.cfg.AllowedHosts[0] != "example.com" || fake.cfg.DNSServers[0] != "1.1.1.1:53" {
		t.Fatalf("unexpected egress call: id=%q cfg=%+v", fake.sandboxID, fake.cfg)
	}
}

type fakeEgressController struct {
	err error
}

func (f fakeEgressController) Start(context.Context, string, egress.EgressConfig) error {
	return f.err
}

func (f fakeEgressController) Stop(context.Context, string) error {
	return nil
}

type recordingEgressController struct {
	sandboxID string
	cfg       egress.EgressConfig
}

func (r *recordingEgressController) Start(_ context.Context, sandboxID string, cfg egress.EgressConfig) error {
	r.sandboxID = sandboxID
	r.cfg = cfg
	return nil
}

func (r *recordingEgressController) Stop(context.Context, string) error {
	return nil
}

// TestBuildContextTar_ShipsShellSetup guards the embedded AutoBuild: the
// Dockerfile COPYs common/shell/, so the tar context must carry it.
func TestBuildContextTar_ShipsShellSetup(t *testing.T) {
	buf, err := buildContextTar()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	tr := tar.NewReader(buf)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		got[h.Name] = true
	}
	for _, want := range []string{
		"Dockerfile",
		"common/shell/install.sh",
		"common/shell/shell.zsh",
		"common/shell/shell.bash",
	} {
		if !got[want] {
			t.Errorf("build context missing %s (have %v)", want, got)
		}
	}
	if !bytes.Contains(EmbeddedDockerfile, []byte("COPY common/shell/")) {
		t.Error("Dockerfile.base no longer COPYs common/shell/; update this test with it")
	}
}
