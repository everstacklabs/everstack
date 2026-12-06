package sandbox

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

type codingAgentProbeBackend struct {
	openAIDestroyBackend
	calls  int
	stdout string
	exit   int
	err    error
	cmds   [][]string
	silent []bool
}

func (b *codingAgentProbeBackend) Exec(_ context.Context, _ string, req ExecRequest) (*ExecResult, error) {
	b.calls++
	b.cmds = append(b.cmds, req.Command)
	b.silent = append(b.silent, req.SilentLog)
	if b.err != nil {
		return nil, b.err
	}
	return &ExecResult{Stdout: b.stdout, ExitCode: b.exit}, nil
}

// guestOutput formats probe output as if the agent printed ago before now.
func guestOutput(ago time.Duration) string {
	now := int64(1_800_000_000)
	return fmt.Sprintf("%d %d\n", now, now-int64(ago.Seconds()))
}

func TestCodingAgentKeepsAwakeWhileAgentPrints(t *testing.T) {
	t.Setenv(CodingAgentsEnvVar, "1")
	b := &codingAgentProbeBackend{stdout: guestOutput(2 * time.Minute)}
	m := &SandboxManager{backend: b}
	if !m.CodingAgentKeepsAwake(context.Background(), "sbx_1", time.Now().Add(-20*time.Minute), 15*time.Minute) {
		t.Fatal("agent printed 2m ago inside a 15m window; sandbox should stay awake")
	}
	if len(b.silent) != 1 || !b.silent[0] {
		t.Fatal("probe must be a silent exec so it never shows in the sandbox's logs")
	}
	if got := strings.Join(b.cmds[0], " "); !strings.Contains(got, "cursor-agent") || !strings.Contains(got, CodingAgentCatalog[0].Command) {
		t.Fatalf("probe does not match the catalog commands: %s", got)
	}
}

func TestCodingAgentKeepsAwakeSleepsWhenAgentQuiet(t *testing.T) {
	t.Setenv(CodingAgentsEnvVar, "1")
	for name, b := range map[string]*codingAgentProbeBackend{
		"quiet agent":   {stdout: guestOutput(20 * time.Minute)},
		"no agent":      {stdout: "1800000000 0\n"},
		"exec error":    {err: errors.New("guest unreachable")},
		"exit non-zero": {stdout: guestOutput(time.Minute), exit: 1},
		"garbage":       {stdout: "tmux: command not found"},
	} {
		m := &SandboxManager{backend: b}
		if m.CodingAgentKeepsAwake(context.Background(), "sbx_1", time.Now().Add(-20*time.Minute), 15*time.Minute) {
			t.Fatalf("%s: kept the sandbox awake", name)
		}
	}
}

func TestCodingAgentKeepsAwakeHasNoDefaultCeiling(t *testing.T) {
	t.Setenv(CodingAgentsEnvVar, "1")
	t.Setenv(CodingAgentMaxUnattendedEnvVar, "")
	b := &codingAgentProbeBackend{stdout: guestOutput(time.Second)}
	m := &SandboxManager{backend: b}
	if !m.CodingAgentKeepsAwake(context.Background(), "sbx_1", time.Now().Add(-48*time.Hour), 15*time.Minute) {
		t.Fatal("an agent that is still printing let its sandbox sleep without an operator cap")
	}
}

func TestCodingAgentKeepsAwakeHonoursOperatorCeiling(t *testing.T) {
	t.Setenv(CodingAgentsEnvVar, "1")
	t.Setenv(CodingAgentMaxUnattendedEnvVar, "1h")
	b := &codingAgentProbeBackend{stdout: guestOutput(time.Second)}
	m := &SandboxManager{backend: b}
	if m.CodingAgentKeepsAwake(context.Background(), "sbx_1", time.Now().Add(-61*time.Minute), 15*time.Minute) {
		t.Fatal("output alone kept a sandbox up past the unattended ceiling")
	}
	if b.calls != 0 {
		t.Fatal("probed a guest that is past the ceiling anyway")
	}
}

func TestCodingAgentKeepsAwakeCachesProbe(t *testing.T) {
	t.Setenv(CodingAgentsEnvVar, "1")
	b := &codingAgentProbeBackend{stdout: guestOutput(time.Minute)}
	m := &SandboxManager{backend: b}
	for i := 0; i < 4; i++ {
		m.CodingAgentKeepsAwake(context.Background(), "sbx_1", time.Now().Add(-20*time.Minute), 15*time.Minute)
	}
	if b.calls != 1 {
		t.Fatalf("probed %d times in one minute, want 1", b.calls)
	}
}

func TestCodingAgentKeepsAwakeOffWhenGateOff(t *testing.T) {
	t.Setenv(CodingAgentsEnvVar, "")
	b := &codingAgentProbeBackend{stdout: guestOutput(time.Second)}
	m := &SandboxManager{backend: b}
	if m.CodingAgentKeepsAwake(context.Background(), "sbx_1", time.Now().Add(-20*time.Minute), 15*time.Minute) || b.calls != 0 {
		t.Fatal("probed or kept awake while coding agents are off")
	}
}

func TestCodingAgentMaxUnattendedDefaultsToNoCap(t *testing.T) {
	for _, v := range []string{"", "nonsense", "-1h", "0"} {
		t.Setenv(CodingAgentMaxUnattendedEnvVar, v)
		if got := CodingAgentMaxUnattended(); got != 0 {
			t.Fatalf("%q: got %s, want no cap", v, got)
		}
	}
	t.Setenv(CodingAgentMaxUnattendedEnvVar, "8h")
	if got := CodingAgentMaxUnattended(); got != 8*time.Hour {
		t.Fatalf("8h: got %s", got)
	}
}

func TestParseCodingAgentProbeCancelsClockSkew(t *testing.T) {
	host := time.Unix(1_000, 0)
	// Guest clock runs an hour ahead; the agent printed 90s ago by it.
	got, err := parseCodingAgentProbe("4690 4600", host)
	if err != nil {
		t.Fatal(err)
	}
	if want := host.Add(-90 * time.Second); !got.Equal(want) {
		t.Fatalf("got %s, want %s", got, want)
	}
}

// The probe script parses and runs under /bin/sh. Without tmux's socket
// it reports no agent instead of failing.
func TestCodingAgentProbeScriptRunsWithoutTmux(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	if _, err := os.Stat(codingAgentTmuxSocket); err == nil {
		t.Skip("host has a real sandbox tmux socket")
	}
	out, err := exec.Command("sh", "-n", "-c", codingAgentProbeScript()).CombinedOutput()
	if err != nil {
		t.Fatalf("probe script does not parse: %v\n%s", err, out)
	}
	out, err = exec.Command("sh", "-c", codingAgentProbeScript()).Output()
	if err != nil {
		t.Fatalf("probe script failed: %v", err)
	}
	if f := strings.Fields(string(out)); len(f) != 2 || f[1] != "0" {
		t.Fatalf("probe output = %q, want \"<now> 0\"", out)
	}
}
