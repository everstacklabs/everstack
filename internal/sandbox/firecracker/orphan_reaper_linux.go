//go:build linux

package firecracker

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// findFirecrackerChildren scans /proc and returns every process that
// is named "firecracker" AND has parentPID as its PPID. The
// "child of us" check is what distinguishes a VM we are responsible
// for from a peer fcagent's VM (which we must never touch — different
// lifetime, different state).
//
// StartedAt is derived from os.Stat ModTime of /proc/<pid>, the same
// source the cluster CronJob used (`stat -c %Y /proc/$pid`). Avoids
// parsing /proc/<pid>/stat starttime + CLK_TCK + boot time which
// would buy nothing here.
func findFirecrackerChildren(parentPID int) ([]firecrackerChild, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, fmt.Errorf("read /proc: %w", err)
	}
	var out []firecrackerChild
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		comm, err := os.ReadFile(filepath.Join("/proc", e.Name(), "comm"))
		if err != nil {
			// Process exited between ReadDir and Read — fine.
			continue
		}
		if strings.TrimSpace(string(comm)) != "firecracker" {
			continue
		}
		ppid, state, err := readPPIDAndState(pid)
		if err != nil || ppid != parentPID {
			continue
		}
		// Skip zombies. SIGKILL on a defunct process is a no-op
		// (kernel only drops the entry once the parent wait()s),
		// so re-killing it every sweep just spams the log. The
		// real fix for the zombie source is in vm.go (killAndReap
		// in CreateVM error paths); this is the defensive belt.
		if state == "Z" {
			continue
		}
		info, err := os.Stat(filepath.Join("/proc", e.Name()))
		if err != nil {
			continue
		}
		out = append(out, firecrackerChild{PID: pid, StartedAt: info.ModTime()})
	}
	return out, nil
}

// readPPIDAndState parses /proc/<pid>/stat for fields 3 (state) and
// 4 (PPID). Field 2 (comm) is in parens and may itself contain
// spaces and parens — split off everything up to the LAST ')' first.
// After the prefix, field 3 → index 0, field 4 → index 1.
func readPPIDAndState(pid int) (int, string, error) {
	data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return 0, "", err
	}
	s := string(data)
	rparen := strings.LastIndex(s, ")")
	if rparen < 0 || rparen+2 > len(s) {
		return 0, "", fmt.Errorf("malformed stat line")
	}
	fields := strings.Fields(s[rparen+2:])
	if len(fields) < 2 {
		return 0, "", fmt.Errorf("stat too short: %d fields", len(fields))
	}
	ppid, err := strconv.Atoi(fields[1])
	if err != nil {
		return 0, "", err
	}
	return ppid, fields[0], nil
}
