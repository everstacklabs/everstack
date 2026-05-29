package v1

// Computer Use gateway handlers (POR-91, POR-92, POR-93, POR-94).
//
// Proxies /computer/* requests through the sandbox exec path.
// For screenshot: runs scrot/import via Exec and returns base64 image.
// For mouse/keyboard: runs xdotool via Exec.
// For screen recording: runs ffmpeg via Exec in background.
//
// VNC access (POR-94): served on port 6080 inside the sandbox
// (NoVNC + x11vnc), accessible via the existing preview URL infrastructure.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/mux"

	"github.com/everstacklabs/everstack/internal/sandbox"
)

// HandleComputerUse routes /computer/* requests to exec-based implementations.
// GET/POST /v1/sandbox/{sandbox_id}/computer/{op}
func (s *Server) HandleComputerUse(w http.ResponseWriter, r *http.Request) {
	if s.sandboxMgr == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "sandbox feature is not enabled")
		return
	}
	vars := mux.Vars(r)
	sandboxID := vars["sandbox_id"]
	op := vars["op"]

	inst, ok := s.sandboxMgr.GetBySandboxIDOrName(sandboxID)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "sandbox not found")
		return
	}
	sessionID := inst.Config.SessionID
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	display := ":99"

	switch op {
	case "screenshot":
		format := r.URL.Query().Get("format")
		if format == "" {
			format = "jpeg"
		}
		quality := r.URL.Query().Get("quality")
		if quality == "" {
			quality = "85"
		}
		outFile := "/tmp/everstack-gw-screenshot." + format
		cmd := fmt.Sprintf(
			`DISPLAY=%s scrot %q 2>/dev/null || DISPLAY=%s import -window root -quality %s %q 2>/dev/null; cat %q | base64`,
			display, outFile, display, quality, outFile, outFile,
		)
		result, err := s.sandboxMgr.Exec(ctx, sessionID, sandbox.ExecRequest{
			Command: []string{"/bin/sh", "-c", cmd}, Timeout: 15 * time.Second,
		})
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		imgData, decErr := base64.StdEncoding.DecodeString(strings.TrimSpace(result.Stdout))
		if decErr != nil {
			writeJSONError(w, http.StatusInternalServerError, "screenshot decode failed")
			return
		}
		w.Header().Set("Content-Type", "image/"+format)
		_, _ = w.Write(imgData)

	case "displays":
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]map[string]interface{}{
			{"id": 0, "display": display, "width": 1920, "height": 1080, "is_primary": true},
		})

	case "mouse/click":
		var body struct {
			X      int    `json:"x"`
			Y      int    `json:"y"`
			Button string `json:"button"`
			Double bool   `json:"double"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Button == "" {
			body.Button = "left"
		}
		btn := "1"
		switch body.Button {
		case "right":
			btn = "3"
		case "middle":
			btn = "2"
		}
		repeat := ""
		if body.Double {
			repeat = "--repeat 2"
		}
		cmd := fmt.Sprintf(`DISPLAY=%s xdotool mousemove %d %d click %s %s`,
			display, body.X, body.Y, repeat, btn)
		s.sandboxMgr.Exec(ctx, sessionID, sandbox.ExecRequest{Command: []string{"/bin/sh", "-c", cmd}, Timeout: 5 * time.Second})
		writeComputerOK(w)

	case "keyboard/type":
		var body struct{ Text string `json:"text"` }
		_ = json.NewDecoder(r.Body).Decode(&body)
		cmd := fmt.Sprintf(`DISPLAY=%s xdotool type --clearmodifiers %q`, display, body.Text)
		s.sandboxMgr.Exec(ctx, sessionID, sandbox.ExecRequest{Command: []string{"/bin/sh", "-c", cmd}, Timeout: 10 * time.Second})
		writeComputerOK(w)

	case "keyboard/key":
		var body struct{ Key string `json:"key"` }
		_ = json.NewDecoder(r.Body).Decode(&body)
		cmd := fmt.Sprintf(`DISPLAY=%s xdotool key --clearmodifiers %q`, display, body.Key)
		s.sandboxMgr.Exec(ctx, sessionID, sandbox.ExecRequest{Command: []string{"/bin/sh", "-c", cmd}, Timeout: 5 * time.Second})
		writeComputerOK(w)

	case "mouse/scroll":
		var body struct {
			X         int    `json:"x"`
			Y         int    `json:"y"`
			Direction string `json:"direction"`
			Amount    int    `json:"amount"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		btn := "4"
		if body.Direction == "down" {
			btn = "5"
		}
		if body.Amount <= 0 {
			body.Amount = 3
		}
		cmd := fmt.Sprintf(`DISPLAY=%s xdotool mousemove %d %d click --repeat %d %s`,
			display, body.X, body.Y, body.Amount, btn)
		s.sandboxMgr.Exec(ctx, sessionID, sandbox.ExecRequest{Command: []string{"/bin/sh", "-c", cmd}, Timeout: 5 * time.Second})
		writeComputerOK(w)

	case "mouse/move":
		var body struct{ X, Y int }
		_ = json.NewDecoder(r.Body).Decode(&body)
		cmd := fmt.Sprintf(`DISPLAY=%s xdotool mousemove %d %d`, display, body.X, body.Y)
		s.sandboxMgr.Exec(ctx, sessionID, sandbox.ExecRequest{Command: []string{"/bin/sh", "-c", cmd}, Timeout: 5 * time.Second})
		writeComputerOK(w)

	case "mouse/drag":
		var body struct {
			From struct{ X, Y int } `json:"from"`
			To   struct{ X, Y int } `json:"to"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		cmd := fmt.Sprintf(`DISPLAY=%s xdotool mousemove %d %d mousedown 1 mousemove %d %d mouseup 1`,
			display, body.From.X, body.From.Y, body.To.X, body.To.Y)
		s.sandboxMgr.Exec(ctx, sessionID, sandbox.ExecRequest{Command: []string{"/bin/sh", "-c", cmd}, Timeout: 10 * time.Second})
		writeComputerOK(w)

	case "recording/start":
		var body struct {
			Label string `json:"label"`
			FPS   int    `json:"fps"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.FPS <= 0 {
			body.FPS = 15
		}
		recID := "rec_" + strconv.FormatInt(time.Now().UnixNano(), 36)
		outFile := fmt.Sprintf("/tmp/everstack-recordings/%s.mp4", recID)
		cmd := fmt.Sprintf(
			`mkdir -p /tmp/everstack-recordings && DISPLAY=%s ffmpeg -f x11grab -r %d -s 1920x1080 -i %s -codec:v libx264 -preset ultrafast %q </dev/null >/dev/null 2>&1 &`,
			display, body.FPS, display, outFile,
		)
		s.sandboxMgr.Exec(ctx, sessionID, sandbox.ExecRequest{Command: []string{"/bin/sh", "-c", cmd}, Timeout: 5 * time.Second})
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]string{"recording_id": recID, "file": outFile})

	case "recording/stop":
		var body struct{ RecordingID string `json:"recording_id"` }
		_ = json.NewDecoder(r.Body).Decode(&body)
		cmd := `pkill -INT ffmpeg 2>/dev/null || true`
		s.sandboxMgr.Exec(ctx, sessionID, sandbox.ExecRequest{Command: []string{"/bin/sh", "-c", cmd}, Timeout: 5 * time.Second})
		writeComputerOK(w)

	default:
		writeJSONError(w, http.StatusBadRequest, "unknown computer use operation: "+op)
	}
}

func writeComputerOK(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}

// HandleComputerUseInfo returns Computer Use capability info.
// GET /v1/sandbox/{sandbox_id}/computer
func (s *Server) HandleComputerUseInfo(w http.ResponseWriter, r *http.Request) {
	sandboxID := mux.Vars(r)["sandbox_id"]
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"sandbox_id": sandboxID,
		"operations": []string{
			"screenshot", "displays", "mouse/click", "mouse/move", "mouse/scroll", "mouse/drag",
			"keyboard/type", "keyboard/key", "recording/start", "recording/stop",
		},
		"note": "Requires SANDBOX_COMPUTER_USE=1 on CreateSandboxRequest. Install Xvfb, xdotool, scrot/ImageMagick, and ffmpeg in the sandbox image.",
	})
}
