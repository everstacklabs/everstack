package v1

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/lib/apikey"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
)

func TestPGChangeSandboxAccess(t *testing.T) {
	s, b, _, ctx := desktopFixture(t)
	call := func(c context.Context, op, key string, want connect.Code) *pb.UpdateSandboxAccessResponse {
		t.Helper()
		res, err := s.UpdateSandboxAccess(c, connect.NewRequest(&pb.UpdateSandboxAccessRequest{SandboxId: "owl", Op: op, TailscaleAuthKey: key}))
		if want != 0 {
			if connect.CodeOf(err) != want || strings.Contains(err.Error(), "confidential") {
				t.Fatalf("%s: %v", op, err)
			}
			return nil
		}
		if err != nil || res.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("%s: %v", op, err)
		}
		return res.Msg
	}
	caps, err := apikey.PermissionCapabilities("restricted", []string{"sandboxes.read"})
	if err != nil {
		t.Fatal(err)
	}
	call(contextkeys.WithAPIKeySurfaces(ctx, caps), "desktop/enable", "", connect.CodePermissionDenied)
	call(contextkeys.WithTenantID(ctx, "two"), "desktop/disable", "", connect.CodeNotFound)
	call(ctx, "desktop/enable", "wrong", connect.CodeInvalidArgument)
	call(ctx, "desktop/start", "", connect.CodeInvalidArgument)
	control := func(op, token string) (*connect.Response[pb.ComputerUseResponse], error) {
		return s.ComputerUse(ctx, connect.NewRequest(&pb.ComputerUseRequest{SandboxId: "owl", Op: op, ControlToken: token, Key: "Enter"}))
	}
	lease, err := control("control/acquire", "")
	if err != nil {
		t.Fatal(err)
	}
	call(ctx, "desktop/disable", "", 0)
	if _, err = control("desktop/start", ""); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatal("disabled desktop accepted", err)
	}
	b.fail = true
	call(ctx, "desktop/enable", "", connect.CodeFailedPrecondition)
	b.fail = false
	call(ctx, "desktop/enable", "", 0)
	if _, err = control("keyboard/key", lease.Msg.ControlToken); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatal("stale lease survived", err)
	}
	if _, err = control("desktop/start", ""); err != nil {
		t.Fatal(err)
	}
	before := len(b.calls)
	pgscratch.MustExec(t, s.db, `UPDATE sandbox_instances SET lifecycle_state='sleeping',status='stopped',desired_state='sleeping'`)
	call(ctx, "desktop/disable", "", 0)
	call(ctx, "desktop/enable", "", 0)
	call(ctx, "tailscale/status", "", connect.CodeFailedPrecondition)
	if len(b.calls) != before {
		t.Fatal("woke guest")
	}
	var ok bool
	if err = s.db.Get(&ok, `SELECT config->'env_vars'->>'PRIVATE'='must-not-appear' AND config->'env_vars'->>'SANDBOX_COMPUTER_USE'='1' AND config->>'retained'='22' AND workspace_run_id='run' AND lifecycle_state='sleeping' FROM sandbox_instances`); err != nil || !ok {
		t.Fatal("lost config or workspace", err)
	}
	pgscratch.MustExec(t, s.db, `UPDATE sandbox_instances SET desired_state='running'`)
	call(ctx, "desktop/disable", "", connect.CodeFailedPrecondition)
	pgscratch.MustExec(t, s.db, `UPDATE sandbox_instances SET status='running',lifecycle_state='running'`)
	key := "tskey-auth-" + "fixtureOnly"
	paid := false
	s.sandboxMgr.ConfigureCloudNetwork(func(context.Context, string) (bool, error) { return paid, nil }, nil)
	call(ctx, "tailscale/join", key, connect.CodePermissionDenied)
	call(ctx, "tailscale/ssh/enable", "", connect.CodePermissionDenied)
	paid = true
	pgscratch.MustExec(t, s.db, `UPDATE sandbox_instances SET config=config || '{"network_mode":"deny"}'`)
	call(ctx, "tailscale/join", key, connect.CodeFailedPrecondition)
	if len(b.calls) != before {
		t.Fatal("unauthorized guest access")
	}
	pgscratch.MustExec(t, s.db, `UPDATE sandbox_instances SET config=jsonb_set(config || '{"network_mode":"allow"}','{env_vars,EVS_SEALED_TAILNET_KEY}','"sealed"')`)
	b.tailnet = "connected 100.64.0.1 private"
	if c := call(ctx, "tailscale/join", key, 0); c.TailscaleIp != "100.64.0.1" || c.TailscaleSsh {
		t.Fatal("bad join result")
	}
	cmd := b.calls[len(b.calls)-1]
	if !cmd.SilentLog || strings.Contains(strings.Join(cmd.Command, " "), key) || cmd.Env[sandbox.TailscaleKeyEnv] != key {
		t.Fatal("unsafe key handling")
	}
	b.tailnet = "connected 127.0.0.1 ssh"
	call(ctx, "tailscale/status", "", connect.CodeFailedPrecondition)
	b.tailnet = "connected 100.64.0.1 ssh"
	if !call(ctx, "tailscale/ssh/enable", "", 0).TailscaleSsh {
		t.Fatal("SSH off")
	}
	b.tailnet = "disconnected"
	paid = false
	call(ctx, "tailscale/leave", "", 0)
	if err = s.db.Get(&ok, `SELECT NOT (config->'env_vars' ? 'EVS_SEALED_TAILNET_KEY') AND config->'env_vars'->>'PRIVATE'='must-not-appear' FROM sandbox_instances`); err != nil || !ok {
		t.Fatal("did not clear saved key", err)
	}
}
