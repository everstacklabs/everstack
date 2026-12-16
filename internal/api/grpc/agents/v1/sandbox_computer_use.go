package v1

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"

	"github.com/everstacklabs/everstack/internal/sandbox"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
)

var (
	desktopKey        = regexp.MustCompile(`^[a-zA-Z0-9_]+(\+[a-zA-Z0-9_]+){0,3}$`)
	desktopRecording  = regexp.MustCompile(`^rec_[a-z0-9]{1,40}$`)
	desktopOperations = []string{"desktop/status", "desktop/start", "displays", "screenshot", "mouse/click", "mouse/move", "mouse/scroll", "mouse/drag", "keyboard/key", "keyboard/type"}
)

// All shell source is constant. The image helper drops privileges, uses its
// own X authority and exposes no listener. The fallback supports custom images
// with an existing :99 display. No user-supplied text is in argv.
const desktopScript = `set -eu
export DISPLAY=:99
helper=/usr/local/bin/everstack-desktop
if [ -x "$helper" ]; then exec "$helper" "$@"; fi
case "$1" in
 status|start) xdotool getdisplaygeometry 2>/dev/null || echo unavailable ;;
 input) shift; exec xdotool "$@" ;;
 type) printf '%s' "$EVS_DESKTOP_INPUT" | xdotool type --clearmodifiers --delay 1 --file - ;;
 capture)
   if command -v import >/dev/null; then
     import -window root -quality "$3" "$2:-" | base64
   else
     f=$(mktemp -d); trap 'rm -rf "$f"' EXIT
     scrot -q "$3" "$f/screen.$2"
     base64 "$f/screen.$2"
   fi ;;
 *) exit 1 ;;
esac`

// Recording remains optional for images with ffmpeg. Track one process per
// recording and verify its output path before stopping it.
const desktopRecorder = `set -eu
export DISPLAY=:99
dir=/tmp/everstack-recordings
out="$dir/$2.mp4"
pidfile="$dir/$2.pid"
if [ "$1" = start ]; then
 umask 077
 mkdir -p "$dir"
 size=$(xdotool getdisplaygeometry | tr ' ' x)
 ffmpeg -nostdin -n -f x11grab -r "$3" -s "$size" -i "$DISPLAY" -codec:v libx264 -preset ultrafast "$out" </dev/null >/dev/null 2>&1 &
 pid=$!
 sleep 0.25
 kill -0 "$pid"
 printf '%s' "$pid" >"$pidfile"
else
 pid=$(cat "$pidfile")
 case "$pid" in ''|0*|*[!0-9]*) exit 1;; esac
 [ "$(cat "/proc/$pid/comm")" = ffmpeg ]
 tr '\0' '\n' <"/proc/$pid/cmdline" | grep -Fxq "$out"
 kill -INT "$pid"
 rm -f "$pidfile"
fi`

func desktopCommand(m *pb.ComputerUseRequest) (sandbox.ExecRequest, *pb.ComputerUseResponse, error) {
	invalid := connect.NewError(connect.CodeInvalidArgument, errors.New("invalid desktop operation or parameters"))
	req := sandbox.ExecRequest{Timeout: 6 * time.Second, MaxOutputBytes: 1 << 20, SilentLog: true}
	out := &pb.ComputerUseResponse{Status: "ok"}
	script := desktopScript
	var args []string
	num := func(i int32) string { return strconv.Itoa(int(i)) }
	point := func(x, y int32) bool { return x >= 0 && y >= 0 && x < 8192 && y < 8192 }
	switch m.Op {
	case "desktop/start":
		args = []string{"start"}
		req.Timeout = 18 * time.Second
	case "desktop/status", "displays":
		args = []string{"status"}
	case "screenshot":
		format, q := m.Format, m.Quality
		if format == "" {
			format = "jpeg"
		}
		if q == 0 {
			q = 85
		}
		if format != "jpeg" && format != "png" || q < 1 || q > 100 {
			return req, nil, invalid
		}
		out.Format = format
		args = []string{"capture", format, num(q)}
	case "keyboard/key":
		if len(m.Key) > 80 || !desktopKey.MatchString(m.Key) {
			return req, nil, invalid
		}
		args = []string{"input", "key", "--clearmodifiers", m.Key}
	case "keyboard/type":
		if m.Text == "" || len(m.Text) > 2048 || strings.IndexByte(m.Text, 0) >= 0 || !utf8.ValidString(m.Text) {
			return req, nil, invalid
		}
		req.Env = map[string]string{"EVS_DESKTOP_INPUT": m.Text}
		args = []string{"type"}
	case "mouse/click", "mouse/move", "mouse/scroll", "mouse/drag":
		if !point(m.X, m.Y) {
			return req, nil, invalid
		}
		args = []string{"input", "mousemove", num(m.X), num(m.Y)}
		switch m.Op {
		case "mouse/click":
			btn := map[string]string{"": "1", "left": "1", "right": "3", "middle": "2"}[m.Button]
			if btn == "" {
				return req, nil, invalid
			}
			args = append(args, "click")
			if m.DoubleClick {
				args = append(args, "--repeat", "2")
			}
			args = append(args, btn)
		case "mouse/scroll":
			amount := m.Amount
			if amount == 0 {
				amount = 3
			}
			btn := map[string]string{"": "4", "up": "4", "down": "5"}[m.Direction]
			if btn == "" || amount < 1 || amount > 20 {
				return req, nil, invalid
			}
			args = append(args, "click", "--repeat", num(amount), btn)
		case "mouse/drag":
			if !point(m.ToX, m.ToY) {
				return req, nil, invalid
			}
			args = append(args, "mousedown", "1", "mousemove", num(m.ToX), num(m.ToY), "mouseup", "1")
		}
	case "recording/start":
		fps := m.Fps
		if fps == 0 {
			fps = 15
		}
		if fps < 1 || fps > 60 {
			return req, nil, invalid
		}
		var seed [12]byte
		if _, err := rand.Read(seed[:]); err != nil {
			return req, nil, desktopUnavailable()
		}
		out.RecordingId = "rec_" + hex.EncodeToString(seed[:])
		out.File = "/tmp/everstack-recordings/" + out.RecordingId + ".mp4"
		script = desktopRecorder
		args = []string{"start", out.RecordingId, num(fps)}
	case "recording/stop":
		if !desktopRecording.MatchString(m.RecordingId) {
			return req, nil, invalid
		}
		script = desktopRecorder
		args = []string{"stop", m.RecordingId}
	default:
		return req, nil, invalid
	}
	req.Command = append([]string{"/bin/sh", "-c", script, "everstack-desktop"}, args...)
	return req, out, nil
}

func desktopResponse(op, value string, out *pb.ComputerUseResponse) error {
	failed := connect.NewError(connect.CodeFailedPrecondition, errors.New("open a supported desktop before using this operation"))
	value = strings.TrimSpace(value)
	switch op {
	case "screenshot":
		if len(value) > 1<<20 {
			return failed
		}
		data, err := base64.StdEncoding.DecodeString(value)
		if err != nil || len(data) > 750000 {
			return failed
		}
		// DecodeConfig alone also accepts a frame truncated after its header.
		if out.Format == "jpeg" && !bytes.HasSuffix(data, []byte{0xff, 0xd9}) || out.Format == "png" && !bytes.HasSuffix(data, []byte("IEND\xaeB`\x82")) {
			return failed
		}
		cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || format != out.Format || !validDisplay(cfg.Width, cfg.Height) {
			return failed
		}
		out.Image = data
	case "desktop/status", "desktop/start", "displays":
		if value == "stopped" || value == "unavailable" {
			if op != "desktop/status" {
				return failed
			}
			out.Status = value
			return nil
		}
		w, h := 1440, 900
		if value != "ready" {
			fields := strings.Fields(value)
			if len(fields) != 2 {
				return failed
			}
			w, _ = strconv.Atoi(fields[0])
			h, _ = strconv.Atoi(fields[1])
		}
		if !validDisplay(w, h) {
			return failed
		}
		out.Status = "ready"
		out.Displays = []*pb.DisplayInfo{{Id: 0, Display: ":99", Width: int32(w), Height: int32(h), IsPrimary: true}}
	}
	return nil
}

func validDisplay(w, h int) bool {
	return w > 0 && h > 0 && w <= 8192 && h <= 8192 && w*h <= 16<<20
}

func (s *Server) ComputerUse(ctx context.Context, req *connect.Request[pb.ComputerUseRequest]) (*connect.Response[pb.ComputerUseResponse], error) {
	m := req.Msg
	if s.productionProjects() != nil {
		if err := s.checkSandboxOwnership(ctx, m); err != nil {
			return nil, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	target, err := s.desktopTarget(ctx, m.SandboxId)
	if err != nil {
		return nil, err
	}
	var out *pb.ComputerUseResponse
	var action func() (*pb.ComputerUseResponse, error)
	switch m.Op {
	case "control/acquire", "control/renew", "control/release":
	default:
		command, response, err := desktopCommand(m)
		if err != nil {
			return nil, err
		}
		action = func() (*pb.ComputerUseResponse, error) {
			// Bypass event/history recording, even for failures. Never send guest
			// output, screenshots or typed input to logs or RPC error responses.
			result, err := s.sandboxMgr.ObserveExec(ctx, target.owner, target.id, command)
			if err != nil || result == nil || result.ExitCode != 0 || result.TimedOut || result.StdoutTruncated {
				return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("desktop operation failed. Check that the desktop is open and supported by the image"))
			}
			if err := desktopResponse(m.Op, result.Stdout, response); err != nil {
				return nil, err
			}
			return response, nil
		}
	}
	switch m.Op {
	case "desktop/status", "desktop/start", "screenshot", "displays":
		out, err = action()
	default:
		out, err = s.desktopControl(ctx, target, m, action)
	}
	if err != nil {
		return nil, err
	}
	if m.Op == "desktop/start" || strings.HasPrefix(m.Op, "mouse/") || strings.HasPrefix(m.Op, "keyboard/") {
		s.sandboxMgr.TouchActivityBySandboxID(target.id, "desktop")
	}
	if m.Op == "desktop/start" {
		s.sandboxMgr.RecordEvent(target.id, target.session, target.owner, sandbox.EventDesktopStarted, "Opened desktop", nil, nil, "")
	}
	res := connect.NewResponse(out)
	res.Header().Set("Cache-Control", "private, no-store")
	return res, nil
}

func (s *Server) ComputerUseInfo(ctx context.Context, req *connect.Request[pb.ComputerUseInfoRequest]) (*connect.Response[pb.ComputerUseInfoResponse], error) {
	target, err := s.desktopTarget(ctx, req.Msg.SandboxId)
	if err != nil {
		return nil, err
	}
	ops := slices.Clone(desktopOperations)
	if target.run != "" {
		ops = append(ops, "control/acquire", "control/renew", "control/release")
	} else {
		ops = append(ops, "recording/start", "recording/stop")
	}
	return connect.NewResponse(&pb.ComputerUseInfoResponse{
		SandboxId: target.id, Operations: ops,
		Note: "Check desktop/status before opening a display. Interactive control lasts 60 seconds and pauses other ComputerUse input. Recording requires a custom image with ffmpeg.",
	}), nil
}
