package firecracker

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// guestTmuxSocket is the tmux server socket every guest shell session lives
// on (tmuxSocketPath in cmd/sandbox-agent/sessions.go).
const guestTmuxSocket = "/run/everstack/tmux.sock"

// altScreenProbeTimeout bounds the guest exec. The shell's log model holds
// its attach state until the answer arrives or shellAltProbeWait passes.
const altScreenProbeTimeout = 1500 * time.Millisecond

// guestSessionID matches the guest's tmux session IDs (32 hex characters,
// newSessionID in cmd/sandbox-agent). The ID comes from the guest, so it is
// checked before it is used as a tmux target.
var guestSessionID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// altScreenProbeScript runs `capture-pane -a` on socket $1 for target $2.
// Guest exec runs as root and the tmux server as the sandbox user, so tmux
// is driven as that user, as the coding-agent idle probe does
// (internal/sandbox/coding_agents_idle.go). The target is an argument, never
// part of the script.
const altScreenProbeScript = `if [ "$(id -u)" = 0 ]; then exec runuser -u sandbox -- tmux -S "$1" capture-pane -a -p -t "$2"; fi
exec tmux -S "$1" capture-pane -a -p -t "$2"`

// altScreenResult is what probeAltScreen learned. alt reports a program on
// the alternate screen; main is the shell screen behind it.
type altScreenResult struct {
	alt  bool
	main []string
}

// probeAltScreen asks the guest's tmux whether a program owns the screen of
// shell session sessionID. `capture-pane -a` prints the saved normal screen
// and exits 0 only while the pane is on the alternate screen; otherwise it
// fails with "no alternate screen" (tmux 3.2a in the rootfs through 3.8).
// Any failure (an old guest without the shared socket, a timeout, no tmux)
// reads as "no", which is how shell logs behaved before the probe existed.
func probeAltScreen(ctx context.Context, vm *MicroVM, sessionID string) altScreenResult {
	if vm == nil || !guestSessionID.MatchString(sessionID) {
		return altScreenResult{}
	}
	ctx, cancel := context.WithTimeout(ctx, altScreenProbeTimeout)
	defer cancel()
	res, err := vm.ToolboxExec(ctx, ExecCommand{
		Command:   []string{"sh", "-c", altScreenProbeScript, "sh", guestTmuxSocket, "=" + sessionID + ":"},
		TimeoutMS: int(altScreenProbeTimeout / time.Millisecond),
	})
	if err != nil {
		logger.WithFields("sandbox_id", vm.ID, "error", err.Error()).
			Debug("firecracker_shell: alternate-screen probe failed")
		return altScreenResult{}
	}
	if res == nil || res.ExitCode != 0 || res.TimedOut {
		return altScreenResult{}
	}
	return altScreenResult{alt: true, main: captureRows(res.Stdout)}
}

// captureRows splits capture-pane output into at most maxShellRows rows.
func captureRows(out string) []string {
	out = strings.TrimSuffix(out, "\n")
	rows := strings.SplitN(out, "\n", maxShellRows+1)
	if len(rows) > maxShellRows {
		rows = rows[:maxShellRows]
	}
	return rows
}
