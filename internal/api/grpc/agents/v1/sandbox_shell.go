package v1

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/gorilla/mux"
	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// shellMessage is the JSON envelope for WebSocket messages from the client.
type shellMessage struct {
	Type string `json:"type"` // "input" or "resize"
	Data string `json:"data"` // raw terminal input
	Rows uint16 `json:"rows"` // for resize
	Cols uint16 `json:"cols"` // for resize
}

// HandleSandboxShell upgrades the HTTP connection to a WebSocket and opens an
// interactive shell in the sandbox for the given session.
func (s *Server) HandleSandboxShell(w http.ResponseWriter, r *http.Request) {
	// Extract session_id: prefer gorilla mux vars (direct route), fall back to URL parsing (grpc-gateway).
	sessionID := mux.Vars(r)["session_id"]
	if sessionID == "" {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		for i, p := range parts {
			if p == "sandbox" && i+1 < len(parts) {
				sessionID = parts[i+1]
				break
			}
		}
	}
	if sessionID == "" {
		http.Error(w, `{"error":"session_id is required"}`, http.StatusBadRequest)
		return
	}

	if s.sandboxMgr == nil {
		http.Error(w, `{"error":"sandbox feature is not enabled"}`, http.StatusServiceUnavailable)
		return
	}

	// Verify sandbox exists for the session. After a gateway pod restart
	// the in-memory cache is empty for sandboxes this pod didn't directly
	// create — fall back to the DB so the shell stays reachable across
	// rollouts. The actual VM lives on fcagent regardless.
	inst, ok := s.sandboxMgr.GetInstance(sessionID)
	if !ok {
		dbCtx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		dbInst, dbErr := s.sandboxMgr.LookupInstanceBySession(dbCtx, sessionID)
		cancel()
		if dbErr != nil {
			http.Error(w, `{"error":"no sandbox for this session"}`, http.StatusNotFound)
			return
		}
		inst = dbInst
	}

	// Authenticate: same-origin (admin UI) or SSH key signature (CLI)
	if err := s.authenticateShellRequest(r, inst.ID, inst.Config.TenantID); err != nil {
		http.Error(w, `{"error":"unauthorized: `+err.Error()+`"}`, http.StatusUnauthorized)
		return
	}

	s.openShellWebSocket(w, r, sessionID)
}

// HandleSandboxShellByIDOrName upgrades the HTTP connection to a WebSocket and
// opens an interactive shell in the sandbox identified by sandbox ID or name.
func (s *Server) HandleSandboxShellByIDOrName(w http.ResponseWriter, r *http.Request) {
	identifier := mux.Vars(r)["sandbox_id"]
	if identifier == "" {
		http.Error(w, `{"error":"sandbox_id is required"}`, http.StatusBadRequest)
		return
	}

	if s.sandboxMgr == nil {
		http.Error(w, `{"error":"sandbox feature is not enabled"}`, http.StatusServiceUnavailable)
		return
	}

	inst, ok := s.sandboxMgr.GetBySandboxIDOrName(identifier)
	if !ok {
		// Pod-restart fallback: in-memory cache is empty but the row
		// exists in the DB. Pull the row's session_id and route through
		// the same DB-backed path as the by-session handler.
		dbCtx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		dbInst, dbErr := s.sandboxMgr.LookupInstanceByIDFromDB(dbCtx, identifier)
		cancel()
		if dbErr != nil {
			http.Error(w, `{"error":"sandbox not found"}`, http.StatusNotFound)
			return
		}
		inst = dbInst
	}

	// Authenticate: same-origin (admin UI) or SSH key signature (CLI)
	if err := s.authenticateShellRequest(r, inst.ID, inst.Config.TenantID); err != nil {
		http.Error(w, `{"error":"unauthorized: `+err.Error()+`"}`, http.StatusUnauthorized)
		return
	}

	sessionID := inst.Config.SessionID
	if sessionID == "" {
		http.Error(w, `{"error":"sandbox has no associated session"}`, http.StatusInternalServerError)
		return
	}

	s.openShellWebSocket(w, r, sessionID)
}

// openShellWebSocket upgrades the connection to a WebSocket and bridges it to
// an interactive shell in the sandbox identified by sessionID.
func (s *Server) openShellWebSocket(w http.ResponseWriter, r *http.Request, sessionID string) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true, // Allow any origin for development
	})
	if err != nil {
		logger.WithFields("error", err.Error()).Warn("sandbox_shell: websocket upgrade failed")
		return
	}
	defer conn.CloseNow()

	// After websocket.Accept hijacks the HTTP connection, r.Context() is
	// cancelled by the HTTP server (the request is "done" from its perspective).
	// Use a fresh context for Docker operations so they don't fail immediately.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Open a shell session in the sandbox
	shell, err := s.sandboxMgr.Shell(ctx, sessionID, []string{"/bin/sh"})
	if err != nil {
		conn.Close(websocket.StatusInternalError, "failed to open shell: "+err.Error())
		return
	}
	defer shell.Conn.Close()

	shellDone := make(chan struct{})

	// Goroutine: read from shell → write to WebSocket.
	// When the shell exits, cancel ctx so that conn.Read in the main loop unblocks.
	go func() {
		defer close(shellDone)
		defer cancel()
		buf := make([]byte, 4096)
		for {
			n, err := shell.Conn.Read(buf)
			if n > 0 {
				if writeErr := conn.Write(ctx, websocket.MessageBinary, buf[:n]); writeErr != nil {
					return
				}
			}
			if err != nil {
				if err != io.EOF {
					logger.WithFields("error", err.Error()).Debug("sandbox_shell: shell read error")
				}
				return
			}
		}
	}()

	// Main loop: read from WebSocket → write to shell
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			// If the shell exited (context cancelled by goroutine above),
			// send a clean close frame so the client knows the session ended.
			select {
			case <-shellDone:
				conn.Close(websocket.StatusNormalClosure, "shell exited")
			default:
			}
			return
		}

		var msg shellMessage
		if err := json.Unmarshal(data, &msg); err != nil {
			// Treat as raw input if not valid JSON
			if _, wErr := shell.Conn.Write(data); wErr != nil {
				return
			}
			continue
		}

		switch msg.Type {
		case "input":
			if _, wErr := shell.Conn.Write([]byte(msg.Data)); wErr != nil {
				return
			}
		case "resize":
			if shell.Resize != nil && msg.Rows > 0 && msg.Cols > 0 {
				_ = shell.Resize(msg.Rows, msg.Cols)
			}
		}
	}
}
