package sandbox

import (
	"strconv"
	"strings"
)

// ParseListeningSockets parses the output of `ss -tlnp` into ListeningPort entries.
// Example line: "LISTEN 0 128 0.0.0.0:5173 0.0.0.0:* users:(("node",pid=42,fd=19))"
func ParseListeningSockets(output string) []ListeningPort {
	var ports []ListeningPort
	lines := strings.Split(output, "\n")

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "LISTEN") {
			continue
		}

		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}

		// fields[3] is the local address:port (e.g., "0.0.0.0:5173", "127.0.0.1:3000", "[::]:8080")
		localAddr := fields[3]
		addr, portStr := parseSSAddr(localAddr)
		portNum, err := strconv.Atoi(portStr)
		if err != nil || portNum == 0 {
			continue
		}
		if isResolverStub(addr) {
			continue
		}

		protocol := "tcp"
		if strings.HasPrefix(addr, "[") || addr == "::" || addr == "::1" {
			protocol = "tcp6"
		}

		lp := ListeningPort{
			Port:     portNum,
			Protocol: protocol,
			Address:  addr,
		}

		// Try to extract process info from the users:(...) field
		for _, f := range fields {
			if strings.HasPrefix(f, "users:") {
				lp.Process, lp.PID = parseSSUsers(f)
				break
			}
		}

		ports = append(ports, lp)
	}

	return ports
}

// parseSSAddr splits an ss local address field like "0.0.0.0:5173" or "[::]:8080".
func parseSSAddr(s string) (addr, port string) {
	// Handle IPv6 format [::]:port
	if idx := strings.LastIndex(s, "]:"); idx >= 0 {
		return s[1:idx], s[idx+2:]
	}
	// Handle IPv4 format addr:port
	if idx := strings.LastIndex(s, ":"); idx >= 0 {
		return s[:idx], s[idx+1:]
	}
	return s, ""
}

// parseSSUsers extracts process name and PID from ss users field.
// Format: users:(("node",pid=42,fd=19))
func parseSSUsers(s string) (process string, pid int) {
	// Extract content between ((" and the first quote
	if idx := strings.Index(s, "((\""); idx >= 0 {
		rest := s[idx+3:]
		if end := strings.Index(rest, "\""); end >= 0 {
			process = rest[:end]
		}
	}
	// Extract pid=N
	if idx := strings.Index(s, "pid="); idx >= 0 {
		rest := s[idx+4:]
		end := strings.IndexAny(rest, ",)")
		if end < 0 {
			end = len(rest)
		}
		pid, _ = strconv.Atoi(rest[:end])
	}
	return
}

// isResolverStub reports whether addr is systemd-resolved's DNS stub
// (127.0.0.53, or 127.0.0.54 in proxy mode), shown by ss as e.g.
// "127.0.0.53%lo". It is part of the guest OS, not something the user
// started, and only listens on loopback, so it can never be previewed.
func isResolverStub(addr string) bool {
	host, _, _ := strings.Cut(addr, "%")
	return host == "127.0.0.53" || host == "127.0.0.54"
}
