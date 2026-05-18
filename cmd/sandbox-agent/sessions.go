package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	tmuxSocketDir  = "/run/everstack"
	tmuxSocketPath = tmuxSocketDir + "/tmux.sock"
	sessionUser    = "sandbox"
)

// sessionCreateParams is what the host sends to spin up a fresh tmux
// session. Mirrors shellOpenParams for the create-on-attach path; the
// host can also call session_create explicitly to pre-allocate.
type sessionCreateParams struct {
	WorkDir string            `json:"work_dir"`
	Rows    uint16            `json:"rows"`
	Cols    uint16            `json:"cols"`
	Env     map[string]string `json:"env"`
	Shell   string            `json:"shell"`
}

type sessionCreateResponse struct {
	SessionID string `json:"session_id"`
}

type sessionListResponse struct {
	Sessions []sessionInfo `json:"sessions"`
	// NowUnix is the guest's wall-clock time at the moment the
	// response was assembled. The host uses this together with each
	// session's LastActivityUnix to compute idle duration entirely in
	// guest-clock terms, sidestepping host/guest clock skew that long-
	// running Firecracker VMs can accumulate.
	NowUnix int64 `json:"now_unix"`
}

type sessionInfo struct {
	ID       string `json:"id"`
	Attached bool   `json:"attached"`
	// CreatedUnix is the tmux session creation time as a Unix
	// timestamp.
	CreatedUnix int64 `json:"created_unix"`
	// LastActivityUnix is tmux's record of the last time any pane in
	// the session received input or wrote output. Used by the host's
	// idle-cleanup reaper. Zero means "guest tmux didn't report a
	// value" — reaper treats that as fail-safe (do not kill).
	LastActivityUnix int64 `json:"last_activity_unix"`
}

type sessionKillParams struct {
	SessionID string `json:"session_id"`
}

// ensureSocketDir makes sure /run/everstack exists with the right
// ownership before tmux tries to bind its socket there. /run is tmpfs
// in modern systemd, so this directory disappears across boots — we
// recreate it on every sandbox-agent startup. Idempotent.
func ensureSocketDir() error {
	if err := os.MkdirAll(tmuxSocketDir, 0700); err != nil {
		return fmt.Errorf("mkdir %s: %w", tmuxSocketDir, err)
	}
	// chown to the sandbox user so non-root tmux servers can bind here.
	// Best-effort — if the sandbox user doesn't exist (legacy rootfs)
	// we'll fall back to root-owned tmux later.
	_ = exec.Command("chown", sessionUser+":"+sessionUser, tmuxSocketDir).Run()
	_ = os.Chmod(tmuxSocketDir, 0700)
	return nil
}

// sandboxUserCredOnce resolves the sandbox user's UID/GID once and
// caches the result. user.Lookup hits /etc/passwd which is cheap, but
// shell_open is on the critical path so we cache anyway.
var (
	sandboxUserCredOnce sync.Once
	sandboxUserCred     *syscall.Credential
	sandboxUserHome     string
	sandboxUserShell    string
)

func resolveSandboxUserCred() (*syscall.Credential, string, string) {
	sandboxUserCredOnce.Do(func() {
		u, err := user.Lookup(sessionUser)
		if err != nil {
			return
		}
		uid, err := strconv.ParseUint(u.Uid, 10, 32)
		if err != nil {
			return
		}
		gid, err := strconv.ParseUint(u.Gid, 10, 32)
		if err != nil {
			return
		}
		sandboxUserCred = &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}
		sandboxUserHome = u.HomeDir
		// /etc/passwd shell — used only as informational $SHELL in env.
		// tmux still spawns its own pane shells per-config; we don't
		// exec this directly.
		sandboxUserShell = "/bin/bash"
	})
	return sandboxUserCred, sandboxUserHome, sandboxUserShell
}

// tmuxAs runs a tmux command as the sandbox user against the per-VM
// shared socket. Drops directly to the sandbox UID/GID via setuid —
// no sudo, no PAM session setup. The PAM path adds ~1–3s of cold
// latency per invocation on a fresh Firecracker boot (pam_systemd,
// pam_env, pam_unix), and session_create runs three tmux commands
// back-to-back. Going through PAM blew past the host's 10s vsock
// handshake deadline, producing the reconnect spiral where each
// failed handshake created a new orphaned tmux session.
func tmuxAs(args ...string) ([]byte, error) {
	full := append([]string{"-S", tmuxSocketPath}, args...)
	cmd := exec.Command("tmux", full...)

	if cred, home, _ := resolveSandboxUserCred(); cred != nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: cred}
		// Set HOME + USER explicitly so tmux + downstream bash find the
		// right profile/state directories. Inherit PATH from the agent
		// (root's PATH includes everything sandbox would need).
		cmd.Env = append(os.Environ(),
			"HOME="+home,
			"USER="+sessionUser,
			"LOGNAME="+sessionUser,
		)
	}
	return cmd.CombinedOutput()
}

// newSessionID returns a 32-char hex string. Avoids tmux-reserved
// characters (':' and '.') and is short enough to appear in logs
// without wrapping.
func newSessionID() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// sessionCreate starts a detached tmux session running an interactive
// login shell. The session keeps running after the caller disconnects;
// only an explicit session_kill or VM destroy tears it down.
//
// We do NOT attach here — that's what shell_open does. Splitting
// creation from attachment lets the host pre-allocate sessions (e.g.
// for an external SSH workflow) without needing a client buffer.
func sessionCreate(params sessionCreateParams) (sessionCreateResponse, error) {
	if err := ensureSocketDir(); err != nil {
		return sessionCreateResponse{}, err
	}

	id, err := newSessionID()
	if err != nil {
		return sessionCreateResponse{}, fmt.Errorf("generate session id: %w", err)
	}

	shellBin := params.Shell
	if shellBin == "" {
		shellBin = "/bin/bash"
	}
	if _, err := os.Stat(shellBin); err != nil {
		shellBin = "/bin/sh"
	}

	args := []string{"new-session", "-d", "-s", id}
	if params.WorkDir != "" {
		if info, err := os.Stat(params.WorkDir); err == nil && info.IsDir() {
			args = append(args, "-c", params.WorkDir)
		}
	}
	if params.Rows > 0 && params.Cols > 0 {
		args = append(args, "-x", fmt.Sprintf("%d", params.Cols), "-y", fmt.Sprintf("%d", params.Rows))
	}
	// Append the command to run inside the session. `bash -l` gives
	// the user a real login shell with profile/bashrc applied.
	args = append(args, "--", shellBin, "-l")

	if out, err := tmuxAs(args...); err != nil {
		return sessionCreateResponse{}, fmt.Errorf("tmux new-session: %w: %s", err, strings.TrimSpace(string(out)))
	}

	// Apply per-session options post-create. aggressive-resize follows
	// the active client (not the smallest geometry of all attached
	// clients) — without it a second small viewport would shrink the
	// first user's terminal. EVERSTACK_SESSION_ID is informational for
	// anything spawned inside the session.
	_, _ = tmuxAs("set-environment", "-t", id, "EVERSTACK_SESSION_ID", id)
	_, _ = tmuxAs("set-window-option", "-t", id, "aggressive-resize", "on")

	return sessionCreateResponse{SessionID: id}, nil
}

// sessionList enumerates active tmux sessions. Used by the host on
// fcagent startup to rebuild its session registry, and by the admin
// UI to render the "sessions for this sandbox" list.
//
// Returns an empty list (no error) when the tmux server isn't running
// yet — that's the steady state for a freshly booted VM nobody has
// shelled into.
func sessionList() (sessionListResponse, error) {
	// Capture the guest's wall clock once per call. Sending it back
	// alongside the per-session last_activity lets the host compute
	// "idle duration" in pure guest-clock arithmetic without needing
	// to trust either side's drift.
	nowUnix := time.Now().Unix()

	if _, err := os.Stat(tmuxSocketPath); os.IsNotExist(err) {
		return sessionListResponse{Sessions: []sessionInfo{}, NowUnix: nowUnix}, nil
	}
	out, err := tmuxAs("list-sessions", "-F", "#{session_name}|#{session_attached}|#{session_created}|#{session_activity}")
	if err != nil {
		// tmux returns "no server running" with a non-zero exit when
		// the socket exists but the server has been kill-server'd. We
		// treat that the same as "no sessions" rather than bubbling
		// the error up — the host doesn't care about the distinction.
		if strings.Contains(string(out), "no server running") {
			return sessionListResponse{Sessions: []sessionInfo{}, NowUnix: nowUnix}, nil
		}
		return sessionListResponse{}, fmt.Errorf("tmux list-sessions: %w: %s", err, strings.TrimSpace(string(out)))
	}

	sessions := []sessionInfo{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "|", 4)
		// Tolerate old guests that only emit three fields — extending
		// the format spec is forward-compatible only because we read
		// the missing field as zero, which the reaper treats as
		// "unknown, do not kill."
		if len(parts) < 3 {
			continue
		}
		var created, activity int64
		_, _ = fmt.Sscanf(parts[2], "%d", &created)
		if len(parts) == 4 {
			_, _ = fmt.Sscanf(parts[3], "%d", &activity)
		}
		sessions = append(sessions, sessionInfo{
			ID:               parts[0],
			Attached:         parts[1] != "0",
			CreatedUnix:      created,
			LastActivityUnix: activity,
		})
	}
	return sessionListResponse{Sessions: sessions, NowUnix: nowUnix}, nil
}

// sessionKill terminates a tmux session. Idempotent — killing a
// non-existent session is not an error; it matches the desired
// post-condition.
func sessionKill(params sessionKillParams) error {
	if params.SessionID == "" {
		return fmt.Errorf("session_id is required")
	}
	out, err := tmuxAs("kill-session", "-t", params.SessionID)
	if err != nil {
		msg := strings.TrimSpace(string(out))
		// "can't find session" → already gone; success from the host's
		// perspective.
		if strings.Contains(msg, "can't find session") || strings.Contains(msg, "no server running") {
			return nil
		}
		return fmt.Errorf("tmux kill-session: %w: %s", err, msg)
	}
	return nil
}

// sessionExists returns true if a tmux session with the given ID is
// currently alive. Used by shell_open's reattach path so we can
// surface a typed "session is gone" error instead of letting the
// tmux attach process fail with a cryptic stderr line.
func sessionExists(id string) bool {
	if id == "" {
		return false
	}
	if _, err := os.Stat(tmuxSocketPath); os.IsNotExist(err) {
		return false
	}
	_, err := tmuxAs("has-session", "-t", id)
	return err == nil
}

// handleSessionCreate is the JSON-RPC dispatcher entry. Thin wrapper
// over sessionCreate that handles param parsing and error mapping.
func handleSessionCreate(raw json.RawMessage) rpcResponse {
	var params sessionCreateParams
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &params); err != nil {
			return rpcResponse{Error: "invalid session_create params: " + err.Error()}
		}
	}
	resp, err := sessionCreate(params)
	if err != nil {
		return rpcResponse{Error: err.Error()}
	}
	return rpcResponse{Result: resp}
}

func handleSessionList(_ json.RawMessage) rpcResponse {
	resp, err := sessionList()
	if err != nil {
		return rpcResponse{Error: err.Error()}
	}
	return rpcResponse{Result: resp}
}

func handleSessionKill(raw json.RawMessage) rpcResponse {
	var params sessionKillParams
	if err := json.Unmarshal(raw, &params); err != nil {
		return rpcResponse{Error: "invalid session_kill params: " + err.Error()}
	}
	if err := sessionKill(params); err != nil {
		return rpcResponse{Error: err.Error()}
	}
	return rpcResponse{Result: "ok"}
}
