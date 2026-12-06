package sandbox

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// Idle stop counts keystrokes only (activityConn), so a coding agent
// working through a long task on its own gets its sandbox stopped under
// it. Before the idle checker puts a sandbox to sleep it asks
// CodingAgentKeepsAwake, which looks inside the guest for a terminal
// that is running one of the catalog agents and has printed something
// within the idle window. tmux records that time per window whether or
// not a client is attached, so this also covers a closed browser tab and
// agents the user started by hand.
//
// The sandbox's idle window is the only limit: it stays up while an
// agent keeps printing and sleeps one window after the agent goes quiet.
// There is no default ceiling, because none of the nine agents print
// while they wait for input (measured on prod 2026-12-06, every agent
// left at its first screen for 8 to 12 minutes printed nothing).

// CodingAgentMaxUnattendedEnvVar optionally caps how long agent output
// alone may keep a sandbox up after its last real use (keystroke, exec,
// file op, request). Go duration, for example "8h". Unset, zero or
// invalid means no cap.
const CodingAgentMaxUnattendedEnvVar = "EVS_SANDBOX_CODING_AGENT_MAX_UNATTENDED"

const (
	// codingAgentProbeTTL is how long one probe answer is reused.
	codingAgentProbeTTL = time.Minute
	// codingAgentProbeTimeout bounds one exec into the guest. A guest
	// that does not answer in time is treated as having no agent.
	codingAgentProbeTimeout = 5 * time.Second
	// tmuxSocketPath is where the sandbox-agent runs its tmux server
	// (cmd/sandbox-agent/sessions.go).
	codingAgentTmuxSocket = "/run/everstack/tmux.sock"
)

// CodingAgentMaxUnattended returns the operator's cap on how long agent
// output alone may keep an otherwise idle sandbox running, or 0 for no
// cap.
func CodingAgentMaxUnattended() time.Duration {
	if v := strings.TrimSpace(os.Getenv(CodingAgentMaxUnattendedEnvVar)); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return 0
}

type codingAgentProbe struct {
	checkedAt time.Time
	// lastOutput is the agent terminal's last output in host time.
	lastOutput time.Time
}

// codingAgentProbeScript prints "<guest now> <last output>" in Unix
// seconds, where <last output> is the newest window_activity of any tmux
// pane whose processes include a catalog agent, or 0. The exec runs as
// root, so tmux is driven as the sandbox user against the agent's own
// socket. Matching is on the basename of every argv word, because the
// npm-installed CLIs run as `node .../bin/<name>`.
func codingAgentProbeScript() string {
	names := make([]string, 0, len(CodingAgentCatalog))
	for _, a := range CodingAgentCatalog {
		names = append(names, a.Command)
	}
	pattern := "^(" + strings.Join(names, "|") + ")$"
	return `now=$(date +%s)
sock=` + codingAgentTmuxSocket + `
if [ ! -S "$sock" ]; then echo "$now 0"; exit 0; fi
if [ "$(id -u)" = 0 ]; then T="runuser -u sandbox -- tmux -S $sock"; else T="tmux -S $sock"; fi
best=0
for line in $($T list-panes -a -F '#{pane_tty}:#{window_activity}' 2>/dev/null); do
	tty=${line%%:*}
	act=${line##*:}
	case "$act" in '' | *[!0-9]*) continue ;; esac
	if ps -o args= -t "${tty#/dev/}" 2>/dev/null | awk '{ for (i = 1; i <= NF; i++) { n = $i; sub(/.*\//, "", n); if (n ~ /` + pattern + `/) f = 1 } } END { exit !f }'; then
		if [ "$act" -gt "$best" ]; then best=$act; fi
	fi
done
echo "$now $best"
`
}

// parseCodingAgentProbe turns the script's output into the agent's last
// output time on the host clock. Using the guest's own "now" cancels
// any clock skew between guest and host.
func parseCodingAgentProbe(stdout string, hostNow time.Time) (time.Time, error) {
	fields := strings.Fields(stdout)
	if len(fields) != 2 {
		return time.Time{}, fmt.Errorf("unexpected probe output %q", stdout)
	}
	guestNow, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("probe now: %w", err)
	}
	last, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("probe activity: %w", err)
	}
	if last <= 0 {
		return time.Time{}, nil
	}
	age := time.Duration(guestNow-last) * time.Second
	if age < 0 {
		age = 0
	}
	return hostNow.Add(-age), nil
}

// CodingAgentKeepsAwake reports whether a sandbox that is idle by the
// usual rules should stay running because a coding agent in one of its
// terminals printed output within window. lastUsedAt is the sandbox's
// last real activity. Any failure answers false, so the sandbox sleeps
// exactly as it did before this check existed.
func (m *SandboxManager) CodingAgentKeepsAwake(ctx context.Context, sandboxID string, lastUsedAt time.Time, window time.Duration) bool {
	if m == nil || m.backend == nil || sandboxID == "" || window <= 0 || !CodingAgentsEnabled() {
		return false
	}
	now := time.Now()
	if limit := CodingAgentMaxUnattended(); limit > 0 && !lastUsedAt.IsZero() && now.Sub(lastUsedAt) > limit {
		m.codingAgentProbes.Delete(sandboxID)
		return false
	}

	var lastOutput time.Time
	fresh := false
	if v, ok := m.codingAgentProbes.Load(sandboxID); ok && now.Sub(v.(codingAgentProbe).checkedAt) < codingAgentProbeTTL {
		lastOutput = v.(codingAgentProbe).lastOutput
	} else {
		lastOutput = m.probeCodingAgentOutput(ctx, sandboxID)
		fresh = true
	}
	if lastOutput.IsZero() || now.Sub(lastOutput) > window {
		// Only "keep awake" answers are cached. A sandbox that is going
		// to sleep needs no second probe, and the map stays as small as
		// the set of sandboxes with a working agent.
		m.codingAgentProbes.Delete(sandboxID)
		return false
	}
	if fresh {
		m.codingAgentProbes.Store(sandboxID, codingAgentProbe{checkedAt: now, lastOutput: lastOutput})
	}
	if !fresh {
		return true
	}
	logger.WithFields(
		"sandbox_id", sandboxID,
		"agent_output_age_s", int(now.Sub(lastOutput).Seconds()),
		"idle_s", int(now.Sub(lastUsedAt).Seconds()),
	).Info("sandbox: coding agent still working; keeping idle sandbox awake")
	return true
}

// probeCodingAgentOutput execs the probe through the backend directly,
// not the manager's Exec, which would count as user activity and write
// to the sandbox's log tab.
func (m *SandboxManager) probeCodingAgentOutput(ctx context.Context, sandboxID string) time.Time {
	probeCtx, cancel := context.WithTimeout(ctx, codingAgentProbeTimeout)
	defer cancel()
	res, err := m.backend.Exec(probeCtx, sandboxID, ExecRequest{
		Command:   []string{"sh", "-c", codingAgentProbeScript()},
		Timeout:   codingAgentProbeTimeout,
		SilentLog: true,
	})
	if err == nil && res != nil && res.ExitCode != 0 {
		err = fmt.Errorf("probe exited %d", res.ExitCode)
	}
	if err != nil {
		logger.WithFields("sandbox_id", sandboxID, "error", err.Error()).
			Debug("sandbox: coding agent idle probe failed; sandbox may sleep")
		return time.Time{}
	}
	last, err := parseCodingAgentProbe(res.Stdout, time.Now())
	if err != nil {
		logger.WithFields("sandbox_id", sandboxID, "error", err.Error()).
			Debug("sandbox: coding agent idle probe unreadable; sandbox may sleep")
		return time.Time{}
	}
	return last
}
