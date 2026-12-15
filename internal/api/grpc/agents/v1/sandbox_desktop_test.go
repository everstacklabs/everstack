package v1

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/lib/apikey"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
)

func TestDesktopCommandUsesBoundedArguments(t *testing.T) {
	for _, m := range []*pb.ComputerUseRequest{
		{Op: "unknown"}, {Op: "mouse/click", X: -1}, {Op: "mouse/click", Button: "12"}, {Op: "mouse/drag", ToY: 8192},
		{Op: "mouse/scroll", Amount: 21}, {Op: "mouse/scroll", Direction: "3"}, {Op: "keyboard/type", Text: strings.Repeat("A", 2049)},
		{Op: "keyboard/type", Text: "ab\x00cd"}, {Op: "keyboard/key", Key: "--window"}, {Op: "keyboard/key", Key: "alt x"},
		{Op: "screenshot", Format: "gif"}, {Op: "screenshot", Quality: 101}, {Op: "recording/start", Fps: 120}, {Op: "recording/stop", RecordingId: "../other"},
	} {
		if _, _, err := desktopCommand(m); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("accepted invalid %s", m.Op)
		}
	}
	for _, m := range []*pb.ComputerUseRequest{
		{Op: "desktop/start"}, {Op: "desktop/status"}, {Op: "displays"}, {Op: "screenshot"}, {Op: "screenshot", Format: "png"},
		{Op: "mouse/click", Button: "right", DoubleClick: true}, {Op: "mouse/move", X: 24}, {Op: "mouse/drag", ToY: 99},
		{Op: "mouse/scroll", Direction: "down"}, {Op: "keyboard/key", Key: "ctrl+shift+T"}, {Op: "keyboard/type", Text: "private field\n' $x"},
		{Op: "recording/start"}, {Op: "recording/stop", RecordingId: "rec_0342"},
	} {
		req, _, err := desktopCommand(m)
		if err != nil || !req.SilentLog || req.MaxOutputBytes != 1<<20 || req.Timeout > 18*time.Second || len(req.Command) < 5 {
			t.Fatalf("invalid %s command", m.Op)
		}
		if m.Text != "" && (strings.Contains(strings.Join(req.Command, " "), m.Text) || req.Env["EVS_DESKTOP_INPUT"] != m.Text) {
			t.Fatal("typed text escaped its channel")
		}
		if req.Command[2] != desktopScript && req.Command[2] != desktopRecorder {
			t.Fatal("dynamic shell command")
		}
	}
}

func desktopImage(t *testing.T, format string) string {
	t.Helper()
	var b bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 80, 50))
	var err error
	if format == "png" {
		err = png.Encode(&b, img)
	} else {
		err = jpeg.Encode(&b, img, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(b.Bytes())
}

func TestDesktopFramesAndGeometry(t *testing.T) {
	for _, format := range []string{"jpeg", "png"} {
		data := desktopImage(t, format)
		out := &pb.ComputerUseResponse{Format: format}
		if err := desktopResponse("screenshot", data, out); err != nil || len(out.Image) == 0 {
			t.Fatal("valid frame failed", err)
		}
		for _, bad := range []string{"", "broken", data[:len(data)-20], strings.Repeat("x", 1<<20+1)} {
			if err := desktopResponse("screenshot", bad, out); err == nil {
				t.Fatal("accepted corrupt or oversized frame")
			}
		}
	}
	if desktopResponse("screenshot", desktopImage(t, "jpeg"), &pb.ComputerUseResponse{Format: "png"}) == nil {
		t.Fatal("wrong format")
	}
	out := &pb.ComputerUseResponse{}
	if err := desktopResponse("displays", "1920 1080", out); err != nil || out.Displays[0].Height != 1080 {
		t.Fatal("legacy geometry", err)
	}
	for _, v := range []string{"", "a b", "0 768", "800 -1", "8192 8192", "unavailable", "stopped"} {
		if desktopResponse("displays", v, out) == nil {
			t.Fatal("invalid geometry", v)
		}
	}
}

type desktopTestBackend struct {
	namedCatalogBackend
	calls   []sandbox.ExecRequest
	frame   string
	tailnet string
	fail    bool
}

func (b *desktopTestBackend) Exec(_ context.Context, id string, req sandbox.ExecRequest) (*sandbox.ExecResult, error) {
	b.calls = append(b.calls, req)
	if id != "box" || b.fail {
		return &sandbox.ExecResult{ExitCode: 1, Stderr: "confidential"}, nil
	}
	stdout := ""
	switch req.Command[4] {
	case "tailscale/join", "tailscale/status", "tailscale/leave", "tailscale/ssh/enable":
		stdout = b.tailnet
	case "status", "start":
		stdout = "ready"
	case "capture":
		stdout = b.frame
	}
	return &sandbox.ExecResult{Stdout: stdout}, nil
}

func desktopFixture(t *testing.T) (*Server, *desktopTestBackend, *sandbox.Instance, context.Context) {
	t.Helper()
	s, ctx := resizeFixture(t)
	ddl, err := os.ReadFile("../../../../database/migrations/sql/postgres/sandbox_desktop_control_20261213185000/up.sql")
	if err != nil {
		t.Fatal(err)
	}
	pgscratch.MustExec(t, s.db, string(ddl), `UPDATE sandbox_instances SET lifecycle_state='running',status='running',desired_state='running',stopped_at=null`)
	backend := &desktopTestBackend{namedCatalogBackend: namedCatalogBackend{name: "firecracker-agent"}, frame: desktopImage(t, "jpeg")}
	mgr := sandbox.NewManager(backend, sandbox.GlobalSandboxConfig{})
	inst := &sandbox.Instance{ID: "box", Name: "owl", Status: sandbox.StatusRunning, LifecycleState: sandbox.LifecycleRunning, Config: sandbox.InstanceConfig{TenantID: "one", SessionID: "session"}}
	mgr.SeedLiveInstancesForTest(map[string]*sandbox.Instance{"box": inst})
	t.Cleanup(func() { mgr.SeedSessionsForTest(nil); _ = mgr.DestroyAll(context.Background()) })
	s.sandboxMgr = mgr
	return s, backend, inst, contextkeys.WithUserID(ctx, "human")
}

func TestDesktopControlAndPrivacy(t *testing.T) {
	s, backend, inst, ctx := desktopFixture(t)
	other := contextkeys.WithUserID(ctx, "other")
	call := func(c context.Context, op, token string, want connect.Code) *pb.ComputerUseResponse {
		t.Helper()
		m := &pb.ComputerUseRequest{SandboxId: "owl", Op: op, ControlToken: token, Text: "private text", Key: "Enter"}
		res, err := s.ComputerUse(c, connect.NewRequest(m))
		if want != 0 {
			if connect.CodeOf(err) != want || strings.Contains(err.Error(), "confidential") {
				t.Fatalf("%s response: %v", op, err)
			}
			return nil
		}
		if err != nil || res.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("%s: %v", op, err)
		}
		if op != "control/acquire" && res.Msg.ControlToken != "" {
			t.Fatal("token replay")
		}
		return res.Msg
	}
	caps, err := apikey.PermissionCapabilities("restricted", []string{"sandboxes.read"})
	if err != nil {
		t.Fatal(err)
	}
	call(contextkeys.WithAPIKeySurfaces(ctx, caps), "screenshot", "", connect.CodePermissionDenied)
	call(contextkeys.WithTenantID(ctx, "two"), "screenshot", "", connect.CodeNotFound)
	call(contextkeys.WithUserID(ctx, ""), "control/acquire", "", connect.CodeUnauthenticated)
	pgscratch.MustExec(t, s.db, `UPDATE sandbox_instances SET config=config-'env_vars'`)
	call(ctx, "desktop/start", "", connect.CodeFailedPrecondition)
	pgscratch.MustExec(t, s.db, `UPDATE sandbox_instances SET config=config || '{"env_vars":{"SANDBOX_COMPUTER_USE":"1"}}'`)
	if len(backend.calls) != 0 {
		t.Fatal("unauthorized execution")
	}
	info, err := s.ComputerUseInfo(ctx, connect.NewRequest(&pb.ComputerUseInfoRequest{SandboxId: "owl"}))
	if err != nil || info.Msg.SandboxId != "box" || !slices.Contains(info.Msg.Operations, "control/release") {
		t.Fatal("missing desktop capabilities", err)
	}
	if call(ctx, "desktop/status", "", 0).Status != "ready" || len(call(ctx, "screenshot", "", 0).Image) == 0 {
		t.Fatal("view failed")
	}
	held := call(ctx, "control/acquire", "", 0)
	token := held.ControlToken
	if len(token) != 64 || time.Until(held.GetControlExpiresAt().AsTime()) < 45*time.Second {
		t.Fatal("invalid lease")
	}
	var stored []byte
	if err := s.db.Get(&stored, `SELECT holder FROM sandbox_desktop_controls`); err != nil || len(stored) != 32 || bytes.Contains(stored, []byte(token)) {
		t.Fatal("raw credential persisted", err)
	}
	call(ctx, "control/acquire", "", connect.CodeAlreadyExists)
	call(other, "control/acquire", "", connect.CodeAlreadyExists)
	call(other, "control/release", token, connect.CodePermissionDenied)
	call(other, "keyboard/type", token, connect.CodePermissionDenied)
	call(ctx, "keyboard/type", "", connect.CodePermissionDenied)
	call(ctx, "control/renew", "bad", connect.CodePermissionDenied)
	call(ctx, "control/renew", token, 0)
	call(other, "screenshot", "", 0)
	if len(backend.calls) != 3 || !inst.LastUsedAt.IsZero() {
		t.Fatal("viewing extended billing or unauthorized guest input")
	}
	call(ctx, "keyboard/type", token, 0)
	if inst.LastUsedAt.IsZero() || len(backend.calls) != 4 || backend.calls[3].Env["EVS_DESKTOP_INPUT"] != "private text" || !backend.calls[3].SilentLog {
		t.Fatal("missed private input or activity")
	}
	call(ctx, "control/release", token, 0)
	call(ctx, "keyboard/key", token, connect.CodePermissionDenied)
	call(ctx, "keyboard/key", "", 0)
	held = call(other, "control/acquire", "", 0)
	pgscratch.MustExec(t, s.db, `UPDATE sandbox_desktop_controls SET expires_at=now()-interval '1 second'`)
	call(other, "control/renew", held.ControlToken, connect.CodePermissionDenied)
	call(other, "keyboard/key", held.ControlToken, connect.CodePermissionDenied)
	held = call(ctx, "control/acquire", "", 0)
	pgscratch.MustExec(t, s.db, `UPDATE sandbox_instances SET workspace_run_id='another'`)
	call(ctx, "keyboard/key", held.ControlToken, connect.CodePermissionDenied)
	call(other, "control/acquire", "", 0)
	backend.fail = true
	call(ctx, "screenshot", "", connect.CodeFailedPrecondition)
	pgscratch.MustExec(t, s.db, `UPDATE sandbox_instances SET desired_state='sleeping'`)
	call(ctx, "screenshot", "", connect.CodeFailedPrecondition)
}

func TestDesktopSingleWinner(t *testing.T) {
	s, _, _, ctx := desktopFixture(t)
	results := make(chan error, 2)
	for _, user := range []string{"a", "b"} {
		go func() {
			_, err := s.ComputerUse(contextkeys.WithUserID(ctx, user), connect.NewRequest(&pb.ComputerUseRequest{SandboxId: "box", Op: "control/acquire"}))
			results <- err
		}()
	}
	wins := 0
	for range 2 {
		err := <-results
		if err == nil {
			wins++
		} else if code := connect.CodeOf(err); code != connect.CodeAlreadyExists && code != connect.CodeAborted {
			t.Fatal(err)
		}
	}
	if wins != 1 {
		t.Fatalf("acquisitions %d", wins)
	}
}
