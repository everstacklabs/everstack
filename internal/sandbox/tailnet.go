package sandbox

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"regexp"
	"strings"
	"time"
)

// Only fixed source and a hashed hostname go into argv. The bootstrap runs
// inside the guest, never on the host, both at provision time and on demand.
//
//go:embed tailnet.py
var tailnetScript string

var tailnetKeyPattern = regexp.MustCompile(`^tskey-auth-[A-Za-z0-9_-]{8,240}$`)

func ValidTailnetKey(key string) bool { return tailnetKeyPattern.MatchString(key) }

func TailnetCommand(id, op, key string) ExecRequest {
	timeout := 8 * time.Second
	var env map[string]string
	if op == "tailscale/join" {
		timeout = 50 * time.Second
		env = map[string]string{TailscaleKeyEnv: key}
	}
	digest := sha256.Sum256([]byte(id))
	host := "everstack-" + hex.EncodeToString(digest[:])[:11]
	return ExecRequest{
		Command: []string{"/usr/bin/python3", "-I", "-c", tailnetScript, op, host},
		Env:     env, Timeout: timeout, MaxOutputBytes: 128, SilentLog: true,
	}
}

// Managed guests bootstrap after the route is assigned. Older runners try
// to join before the image has the CLI. Do not pass a plaintext key to
// Create or persist it in a runner's allocation record.
func (m *SandboxManager) takeTailnetKey(cfg *InstanceConfig) string {
	if m.cloudNetworkAccess == nil {
		return ""
	}
	// prepareCloudLaunch cloned the environment when it opened the sealed key.
	key := cfg.EnvVars[TailscaleKeyEnv]
	if key != "" {
		delete(cfg.EnvVars, TailscaleKeyEnv)
	}
	return key
}

// A failed optional connection must not strand an assigned VM or prevent
// the user from recovering a saved workspace. Allow retry from Settings.
func (m *SandboxManager) joinTailnetAtBoot(ctx context.Context, id string, cfg InstanceConfig, key string) {
	if key == "" {
		return
	}
	req := TailnetCommand(id, "tailscale/join", key)
	result, err := m.backend.Exec(ctx, id, req)
	if err != nil || result == nil || result.TimedOut || result.ExitCode != 0 || !strings.HasPrefix(result.Stdout, "connected ") {
		m.recordEvent(id, cfg.SessionID, cfg.TenantID, EventError, "Tailscale did not connect. Check the key and device approval in Settings.", nil, nil, "")
	}
}
