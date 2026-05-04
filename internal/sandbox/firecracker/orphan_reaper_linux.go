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
		ppid, err := readPPID(pid)
		if err != nil || ppid != parentPID {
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

func readPPID(pid int) (int, error) {
	data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return 0, err
	}
	// Field 2 is comm in parens and may itself contain spaces, so
	// split off everything up to the last ')' before splitting on
	// whitespace. PPID is field 4 → index 1 of the remaining fields.
	s := string(data)
	rparen := strings.LastIndex(s, ")")
	if rparen < 0 || rparen+2 > len(s) {
		return 0, fmt.Errorf("malformed stat line")
	}
	fields := strings.Fields(s[rparen+2:])
	if len(fields) < 2 {
		return 0, fmt.Errorf("stat too short: %d fields", len(fields))
	}
	return strconv.Atoi(fields[1])
}
