package firecracker

// Host-side systemd scope launcher for firecracker microVMs.
//
// Design rationale (full doc at docs/design/firecracker-host-systemd-scope.md):
// firecracker children launched as direct children of fcagent live in the
// fcagent pod's cgroup. kubelet uses cgroup membership to enforce kills, so
// any pod-cgroup teardown (rolling update, OOM kill, helm upgrade) takes the
// VMs with it. By launching each VM under its own host-side transient
// systemd scope, the firecracker process becomes a sibling of fcagent in
// the host's cgroup tree, not a child. Pod replacement no longer kills VMs.
//
// We talk to the host's systemd via `nsenter --target 1 --all -- systemd-run`
// rather than D-Bus + a bundled systemd-run binary. Reasons:
//   1. fcagent is Alpine; bundling systemd + dbus libs bloats the image.
//   2. nsenter is one binary from util-linux, dependency-free, no daemon.
//   3. Running with hostPID + privileged (which we already do for KVM and
//      iptables), nsenter can target PID 1's mount/PID/IPC namespaces and
//      invoke whatever PID 1 has installed — which is full systemd.
//
// Scope naming convention: `everstack-fc-<sandbox-id>.scope`. The prefix
// disambiguates from other transient scopes systemd might create on the
// host (e.g., user sessions). The full sandbox ID keeps the unit name
// stable across recovery and supports lookup by id.

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// scopeSlice is the systemd slice that owns every firecracker scope on
// the host. Grouping them under one slice lets ops impose aggregate
// limits (e.g. "no more than 80% of host RAM to user VMs") via a single
// slice-level cgroup property, and makes `systemctl list-units
// everstack-firecracker.slice --recursive` a one-shot enumeration of
// every VM on the node — which the recovery and orphan-reaper paths
// both depend on.
const scopeSlice = "everstack-firecracker.slice"

// scopeNamePrefix prefixes every transient scope unit name. The full
// pattern is `<scopeNamePrefix><sandboxID>.scope`.
const scopeNamePrefix = "everstack-fc-"

// scopeNameForSandbox returns the systemd unit name we use to spawn /
// stop / address the firecracker VM for a given sandbox.
func scopeNameForSandbox(sandboxID string) string {
	return scopeNamePrefix + sandboxID + ".scope"
}

// sandboxIDFromScopeName is the inverse of scopeNameForSandbox. Used by
// the recovery and orphan-reaper paths to extract a sandbox id from a
// systemd unit name. Returns ("", false) for unit names that don't
// match the convention — caller treats those as "not ours."
func sandboxIDFromScopeName(unit string) (string, bool) {
	if !strings.HasPrefix(unit, scopeNamePrefix) {
		return "", false
	}
	if !strings.HasSuffix(unit, ".scope") {
		return "", false
	}
	return strings.TrimSuffix(strings.TrimPrefix(unit, scopeNamePrefix), ".scope"), true
}

// hostScopeLauncher launches firecracker processes inside host-side
// systemd transient scopes. Stateless; safe to keep as a package-level
// helper or to embed on the backend.
type hostScopeLauncher struct {
	// memoryMB and cpuVCPUs are mirrored into the scope's
	// MemoryMax / CPUQuota properties so the kernel enforces the
	// per-VM resource cap independent of the pod's cgroup. Without
	// these, a VM could blow past its declared limits since it's
	// no longer constrained by the fcagent pod's resources.
	memoryMB int64
	vcpus    int
}

// LaunchOptions is everything the scope wrapper needs to know to spawn
// a firecracker process. Mirrors the arguments the old direct
// exec.Command in CreateVM was assembling.
type LaunchOptions struct {
	SandboxID    string
	BinaryPath   string // /usr/bin/firecracker (from cfg.BinaryPath)
	APISocket    string // path passed to firecracker via --api-sock
	WorkDir      string // VM workdir; firecracker is launched with cwd=WorkDir
	MemoryMB     int64
	VCPUs        int
}

// LaunchResult is what the caller needs after a successful launch to
// keep managing the VM: the unit name (for stop / status / recovery
// lookups) and the main PID (for the existing /proc-based health
// checks + state.json persistence).
type LaunchResult struct {
	ScopeName string
	MainPID   int
}

// Launch starts firecracker under a fresh systemd transient scope. The
// scope outlives this fcagent process: even if the pod is killed, the
// scope and its firecracker process keep running on the host.
//
// Resource limits are enforced via scope-level properties:
//   - MemoryMax: hard cap; kernel OOMs the VM if it exceeds.
//   - CPUQuota: limits CPU time as a percentage of one core's worth;
//     for N vCPUs we set N*100%, matching firecracker's vcpu_count.
//
// systemd-run with --scope returns once the scope is registered AND
// the leading command has been forked. We capture the main PID by
// querying `systemctl show -p MainPID <unit>` right after — `--scope`
// doesn't write it to a deterministic stream we can parse, so the
// post-launch query is the reliable path.
func (l *hostScopeLauncher) Launch(ctx context.Context, opts LaunchOptions) (*LaunchResult, error) {
	unit := scopeNameForSandbox(opts.SandboxID)
	memBytes := opts.MemoryMB * 1024 * 1024
	cpuQuota := opts.VCPUs * 100 // percent of one CPU; N vCPUs ⇒ N*100%

	// nsenter --target 1 --all enters PID 1's mount, PID, network,
	// IPC, UTS, and user namespaces. From there `systemd-run` talks
	// to PID 1's systemd manager over the host's private D-Bus
	// socket (which lives inside the host's mount ns). Running this
	// from a privileged + hostPID container is functionally
	// equivalent to running it on the host directly.
	args := []string{
		"--target", "1", "--all", "--",
		"systemd-run",
		"--scope",
		"--unit=" + unit,
		"--slice=" + scopeSlice,
		"--working-directory=" + opts.WorkDir,
		"--property=KillMode=mixed",
		// MemoryMax: hard ceiling. We deliberately do NOT use
		// MemoryHigh — that's a throttling threshold, not a kill
		// limit, and lets a runaway VM steal host memory by
		// reclaiming pages from its peers. Hard cap = predictable
		// per-VM blast radius.
		fmt.Sprintf("--property=MemoryMax=%d", memBytes),
		fmt.Sprintf("--property=CPUQuota=%d%%", cpuQuota),
		// Delegate=yes hands cgroup-controller management of the
		// scope's children to the scope itself. Firecracker doesn't
		// create child cgroups, but Delegate=yes is required to
		// keep the scope around if firecracker forks helper
		// processes that systemd would otherwise reap independently.
		"--property=Delegate=yes",
		"--",
		opts.BinaryPath,
		"--api-sock", opts.APISocket,
		"--level", "Warning",
	}

	launchCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(launchCtx, "nsenter", args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		// systemd-run prints the failure cause to stderr; bubble
		// it up verbatim so the caller can log + the test path can
		// match on specific systemd errors (e.g. unit-already-loaded).
		return nil, fmt.Errorf("systemd-run scope %s: %w (%s)", unit, err, strings.TrimSpace(string(out)))
	}

	// Query the scope's MainPID. systemd populates this once the
	// leading exec has fork+exec'd. Tiny retry loop in case we ask
	// before the manager has updated the property.
	mainPID, err := waitForScopeMainPID(ctx, unit, 5*time.Second)
	if err != nil {
		// Best-effort cleanup: stop the scope so we don't leak.
		// Ignore stop errors — there's nothing useful to do with
		// them at this layer; the orphan reaper will catch any
		// residual scope on the next sweep.
		_ = stopScope(context.Background(), unit)
		return nil, fmt.Errorf("read scope %s MainPID: %w", unit, err)
	}

	return &LaunchResult{
		ScopeName: unit,
		MainPID:   mainPID,
	}, nil
}

// scopeMainPIDRegexp matches `MainPID=12345` from `systemctl show`.
var scopeMainPIDRegexp = regexp.MustCompile(`(?m)^MainPID=(\d+)$`)

// waitForScopeMainPID polls `systemctl show` for the scope's MainPID
// until either it reports a non-zero value or the timeout expires.
// systemd updates this property asynchronously when the unit's
// leading exec fork+execs, so a tight poll is appropriate.
func waitForScopeMainPID(ctx context.Context, unit string, timeout time.Duration) (int, error) {
	deadline := time.Now().Add(timeout)
	for {
		pid, err := readScopeMainPID(ctx, unit)
		if err == nil && pid > 0 {
			return pid, nil
		}
		if time.Now().After(deadline) {
			if err != nil {
				return 0, err
			}
			return 0, fmt.Errorf("MainPID never became non-zero")
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// readScopeMainPID returns the systemd-reported main PID of the named
// scope. Returns (0, nil) when the unit exists but its MainPID is
// still zero — caller decides whether to retry or fail.
func readScopeMainPID(ctx context.Context, unit string) (int, error) {
	out, err := runOnHost(ctx, 3*time.Second, "systemctl", "show", "-p", "MainPID", unit)
	if err != nil {
		return 0, fmt.Errorf("systemctl show: %w", err)
	}
	m := scopeMainPIDRegexp.FindStringSubmatch(string(out))
	if len(m) < 2 {
		return 0, fmt.Errorf("MainPID not in `systemctl show` output: %q", strings.TrimSpace(string(out)))
	}
	pid, err := strconv.Atoi(m[1])
	if err != nil {
		return 0, fmt.Errorf("parse MainPID %q: %w", m[1], err)
	}
	return pid, nil
}

// stopScope asks systemd to stop the named scope. systemd sends
// SIGTERM to the scope's main PID, waits its KillMode-defined window,
// and then SIGKILLs if needed. For our purposes (deliberate VM
// teardown) this is the right primitive — firecracker handles
// SIGTERM as a clean halt.
func stopScope(ctx context.Context, unit string) error {
	if _, err := runOnHost(ctx, 10*time.Second, "systemctl", "stop", unit); err != nil {
		return fmt.Errorf("systemctl stop %s: %w", unit, err)
	}
	return nil
}

// listEverstackScopes returns the unit names of every active scope
// under our slice. Used by the recovery + orphan-reaper paths to
// enumerate VMs known to systemd (independently of what's in
// b.vms or on disk).
//
// Format: `systemctl list-units --type=scope --no-legend --plain` returns
// one unit per line with columns `UNIT LOAD ACTIVE SUB DESCRIPTION`.
// We only need the first field.
func listEverstackScopes(ctx context.Context) ([]string, error) {
	out, err := runOnHost(ctx, 5*time.Second,
		"systemctl", "list-units",
		"--type=scope",
		"--no-legend", "--plain",
		"--all",
		scopeNamePrefix+"*.scope",
	)
	if err != nil {
		return nil, fmt.Errorf("systemctl list-units: %w", err)
	}
	var units []string
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if _, ok := sandboxIDFromScopeName(fields[0]); !ok {
			continue
		}
		units = append(units, fields[0])
	}
	return units, nil
}

// runOnHost executes a command in PID 1's namespaces. Wraps the
// `nsenter --target 1 --all -- <cmd...>` invocation so each callsite
// stays focused on what it's asking systemd for.
//
// nsenter requires CAP_SYS_ADMIN and access to /proc/1/ns/* — both
// satisfied by the fcagent container's privileged: true + hostPID:
// true (see helm template). On a developer workstation without those
// caps, the call will fail with a clear error.
func runOnHost(ctx context.Context, timeout time.Duration, name string, args ...string) ([]byte, error) {
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	nsArgs := append([]string{"--target", "1", "--all", "--", name}, args...)
	cmd := exec.CommandContext(callCtx, "nsenter", nsArgs...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return out, fmt.Errorf("%s %s: %w (%s)", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return out, nil
}
