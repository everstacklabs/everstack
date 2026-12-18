package coding

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/loghistory"
	"github.com/google/uuid"
)

func runnerConfig() sandbox.SandboxConfig {
	cfg := sandbox.DefaultSandboxConfig()
	cfg.Enabled = true
	cfg.CPULimit = 1
	cfg.MemoryMB = 1024
	cfg.NetworkMode = string(sandbox.NetworkDeny)
	cfg.WorkDir = "/workspace"
	return cfg
}

func CheckRunner(ctx context.Context, m *sandbox.SandboxManager, owner string) error {
	if m == nil || owner == "" {
		return errors.New("a sandbox manager is required")
	}
	switch m.BackendName() {
	case "docker", "firecracker", "firecracker-agent":
	default:
		// The Kubernetes backend can mount a service-account token. Do not
		// support it until the pod template has a verified credential boundary.
		return errors.New("offline coding tasks require Docker or Firecracker")
	}
	if err := m.RequireSandboxBilling(owner); err != nil {
		return err
	}
	cfg := m.ClampToGlobalLimitsForTenant(runnerConfig(), owner)
	if err := m.ValidateSandboxMachineProfile(cfg, owner); err != nil {
		return err
	}
	return m.RequireConcurrentSandboxSlot(ctx, owner, "")
}

// The gateway never writes a provider config, prompt, git checkout, environment
// variable or shell command supplied by a model into a guest.
func OfflineRunner(m *sandbox.SandboxManager, owner, instance string) Runner {
	return func(ctx context.Context, src Source, allocated func(string) error) (out TestResult) {
		out = TestResult{Outcome: "runner_error", ComputeStatus: "not_started"}
		src, err := src.Canonical()
		if err != nil || ctx.Err() != nil || CheckRunner(ctx, m, owner) != nil {
			return
		}
		session := "coding-" + uuid.NewString()
		ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		start := time.Now()
		vm, err := m.GetOrCreateForInstance(ctx, session, owner, instance, runnerConfig())
		if err != nil || vm == nil {
			return
		}
		// A fresh task has no access to an existing machine. Recheck before
		// executing and cleaning up if the guest acquires a production app.
		ctx = sandbox.WithAgentSandbox(ctx)
		out.ComputeStatus = "pending"
		defer func() {
			cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 40*time.Second)
			defer stop()
			if m.Destroy(cleanup, session) != nil {
				out.ComputeStatus = "cleanup_pending"
			}
		}()
		if allocated(vm.ID) != nil || vm.Config.TenantID != owner || vm.Config.NetworkMode != sandbox.NetworkDeny ||
			len(vm.Config.EnvVars) != 0 || vm.Config.SSHEnabled || vm.Config.GitRepoURL != "" || vm.Config.RepoHostPath != "" || vm.Config.CodingAgent != "" || vm.Persistent {
			return
		}
		exec := func(argv ...string) (*sandbox.ExecResult, error) {
			return m.Exec(ctx, session, sandbox.ExecRequest{Command: argv, WorkDir: "/workspace", Timeout: 20 * time.Second, MaxOutputBytes: 8192, SilentLog: true})
		}
		first, err := exec("/bin/pwd")
		if err != nil || first == nil || first.ExitCode != 0 || first.TimedOut || strings.TrimSpace(first.Stdout) != "/workspace" {
			return
		}
		out.FirstCommandMS = max(1, int(time.Since(start).Milliseconds()))
		for _, f := range src.Files {
			if err = m.WriteFile(ctx, session, "/workspace/"+f.Path, []byte(f.Content)); err != nil {
				return
			}
		}
		runtime := []string{"/usr/bin/env", "-i", "PATH=/usr/local/bin:/usr/bin:/bin", "HOME=/tmp", "LANG=C.UTF-8"}
		probe := []string{"-c", "print(42)"}
		if src.Runner == "python" {
			runtime = append(runtime, "python3", "-B")
		} else {
			runtime = append(runtime, "node")
			probe = []string{"-e", "console.log(42)"}
		}
		ready, err := exec(append(runtime, probe...)...)
		if err != nil || ready == nil || ready.ExitCode != 0 || ready.TimedOut || strings.TrimSpace(ready.Stdout) != "42" {
			return
		}
		out.WorkloadReadyMS = max(1, int(time.Since(start).Milliseconds()))
		res, err := exec(append(runtime, "/workspace/"+src.TestPath)...)
		if err != nil || res == nil {
			return
		}
		out.Output = outputText(res)
		switch {
		case res.TimedOut:
			out.Outcome = "timed_out"
		case res.ExitCode == 0:
			out.Outcome = "passed"
		default:
			out.Outcome = "failed"
		}
		return
	}
}

func outputText(res *sandbox.ExecResult) string {
	text := loghistory.RedactString(strings.ToValidUTF8(res.Stdout+"\n"+res.Stderr, "�"))
	text = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Bidi_Control, r) || (unicode.IsControl(r) && r != '\n' && r != '\t') {
			return -1
		}
		return r
	}, text))
	trimmed := res.StdoutTruncated || res.StderrTruncated || len(text) > 4096
	if len(text) > 4096 {
		text = text[:4096]
		for !utf8.ValidString(text) {
			text = text[:len(text)-1]
		}
	}
	if trimmed {
		text += "\n[output truncated]"
	}
	if text == "" {
		return fmt.Sprintf("Exit code %d", res.ExitCode)
	}
	return text
}
