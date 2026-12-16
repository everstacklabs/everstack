package v1

import (
	"context"
	"database/sql"
	"errors"
	"net/netip"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/sandbox"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
)

// Keep an access change bound to the current managed guest. Never wake a
// machine, replace a workspace, or trust an opt-in from the process cache.
func (s *Server) UpdateSandboxAccess(ctx context.Context, req *connect.Request[pb.UpdateSandboxAccessRequest]) (*connect.Response[pb.UpdateSandboxAccessResponse], error) {
	m := req.Msg
	if s.productionProjects() != nil {
		if err := s.checkSandboxOwnership(ctx, m); err != nil {
			return nil, err
		}
	}
	if s.sandboxMgr == nil || s.lifecycleRepo == nil || s.db == nil || !s.sandboxMgr.SupportsMachineClass(sandbox.LinuxCPUClass) {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("access settings require a managed Linux sandbox"))
	}
	scope, err := s.resolveSandboxTenantInstanceScope(ctx, "")
	if err != nil {
		return nil, err
	}
	// The common procedure admits reads. Require both grants on every
	// operation except the fixed status query, even when Hosting is off.
	if machineRPC(m) == noMachineWrite {
		err = s.sandboxPermissions(ctx, "sandbox_access", "sandboxes.read")
	} else {
		err = s.sandboxControlPermission(ctx, "sandbox_access")
	}
	if err != nil {
		return nil, err
	}
	key := strings.TrimSpace(m.TailscaleAuthKey)
	invalid := connect.NewError(connect.CodeInvalidArgument, errors.New("invalid access operation or Tailscale auth key"))
	switch m.Op {
	case "desktop/enable", "desktop/disable", "tailscale/status", "tailscale/leave", "tailscale/ssh/enable", "tailscale/ssh/disable":
		if key != "" {
			return nil, invalid
		}
	case "tailscale/join":
		if !sandbox.ValidTailnetKey(key) {
			return nil, invalid
		}
	default:
		return nil, invalid
	}
	owner := scope.SandboxTenantID()
	inst := s.resolveSandboxByScope(ctx, m.SandboxId, scope)
	if owner == "" || m.SandboxId == "" || !scope.MatchesInstance(inst) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("sandbox not found"))
	}
	if m.Op == "tailscale/join" || m.Op == "tailscale/ssh/enable" {
		if err = s.checkTailnetPlan(ctx, owner); err != nil {
			return nil, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 55*time.Second)
	defer cancel()
	tx, err := s.db.BeginTx(ctx, nil)
	unavailable := connect.NewError(connect.CodeUnavailable, errors.New("could not update sandbox access"))
	if err != nil {
		return nil, unavailable
	}
	defer tx.Rollback()
	var state string
	var internet bool
	// A row lock fences stop/revive and serializes lease revocation against
	// desktop input. Do not queue a stale second click behind another action.
	err = tx.QueryRowContext(ctx, `SELECT lifecycle_state,
 COALESCE(config->>'network_mode','') IN ('','allow','cloud-internet')
 AND COALESCE(config->>'network_block_all','false') <> 'true'
 AND COALESCE(config->'env_vars'->>'SANDBOX_NETWORK_BLOCK_ALL','') <> '1'
 FROM sandbox_instances WHERE id=$1 AND tenant_id=$2 AND COALESCE(NULLIF(instance_id,''),tenant_id)=$2
 AND destroyed_at IS NULL AND desired_state=lifecycle_state
 AND ((lifecycle_state='running' AND status='running' AND NULLIF(workspace_run_id,'') IS NOT NULL)
 OR lifecycle_state IN ('sleeping','archived')) FOR UPDATE NOWAIT`, inst.ID, owner).Scan(&state, &internet)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("wait for the sandbox to finish changing state"))
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeAborted, errors.New("sandbox busy. Try again"))
	}
	var out *pb.UpdateSandboxAccessResponse
	if strings.HasPrefix(m.Op, "desktop/") {
		out, err = s.changeDesktop(ctx, tx, owner, inst.ID, state == "running", m.Op == "desktop/enable")
	} else {
		if m.Op == "tailscale/join" && !internet {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("Tailscale requires internet access"))
		}
		if state != "running" && m.Op != "tailscale/leave" {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("start the sandbox before connecting to Tailscale"))
		}
		out = &pb.UpdateSandboxAccessResponse{Status: "disconnected"}
		if state == "running" {
			out, err = s.tailnetAction(ctx, owner, inst.ID, m.Op, key)
		}
		if err == nil && m.Op == "tailscale/leave" {
			// Disconnect also cancels automatic re-enrollment on the next wake.
			_, err = tx.ExecContext(ctx, `UPDATE sandbox_instances SET config=(config - 'tailscale_auth_key'::text)
 #- '{env_vars,EVS_SEALED_TAILNET_KEY}' #- '{env_vars,SANDBOX_TAILSCALE_AUTH_KEY}',updated_at=now()
 WHERE id=$1 AND tenant_id=$2`, inst.ID, owner)
			if err != nil {
				return nil, unavailable
			}
		}
	}
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, unavailable
	}
	res := connect.NewResponse(out)
	res.Header().Set("Cache-Control", "private, no-store")
	return res, nil
}

func (s *Server) changeDesktop(ctx context.Context, tx *sql.Tx, owner, id string, running, enabled bool) (*pb.UpdateSandboxAccessResponse, error) {
	if enabled && running {
		cmd, resp, _ := desktopCommand(&pb.ComputerUseRequest{Op: "desktop/status"})
		result, err := s.sandboxMgr.ObserveExec(ctx, owner, id, cmd)
		if err != nil || result == nil || result.ExitCode != 0 || result.TimedOut || desktopResponse("desktop/status", result.Stdout, resp) != nil || resp.Status == "unavailable" {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("this image lacks desktop support. Save your workspace and restart with a supported image"))
		}
	}
	// Set both forms for older guests and for restores that deserialize only
	// InstanceConfig. Keep an explicit false to supersede cached opt-ins.
	_, err := tx.ExecContext(ctx, `UPDATE sandbox_instances SET config=config || jsonb_build_object(
 'computer_use',$3::boolean,'env_vars',(COALESCE(NULLIF(config->'env_vars','null'::jsonb),'{}'::jsonb) - 'SANDBOX_COMPUTER_USE')
 || CASE WHEN $3 THEN '{"SANDBOX_COMPUTER_USE":"1"}'::jsonb ELSE '{}'::jsonb END),updated_at=now()
 WHERE id=$1 AND tenant_id=$2`, id, owner, enabled)
	if err != nil {
		return nil, desktopUnavailable()
	}
	if enabled {
		return &pb.UpdateSandboxAccessResponse{Status: "enabled"}, nil
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM sandbox_desktop_controls WHERE sandbox_id=$1 AND tenant_id=$2`, id, owner); err != nil {
		return nil, desktopUnavailable()
	}
	return &pb.UpdateSandboxAccessResponse{Status: "disabled"}, nil
}

func (s *Server) checkTailnetPlan(ctx context.Context, owner string) error {
	if err := s.sandboxMgr.ValidateTailscaleAccess(ctx, owner); err != nil {
		if errors.Is(err, sandbox.ErrTailscalePlan) {
			return connect.NewError(connect.CodePermissionDenied, err)
		}
		return connect.NewError(connect.CodeUnavailable, errors.New("sandbox network entitlement unavailable"))
	}
	return nil
}

var tailscaleRange = netip.MustParsePrefix("100.64.0.0/10")

func (s *Server) tailnetAction(ctx context.Context, owner, id, op, key string) (*pb.UpdateSandboxAccessResponse, error) {
	result, err := s.sandboxMgr.ObserveExec(ctx, owner, id, sandbox.TailnetCommand(id, op, key))
	failed := connect.NewError(connect.CodeFailedPrecondition, errors.New("Tailscale operation failed. Check internet access, device approval and the auth key"))
	if err != nil || result == nil || result.ExitCode != 0 || result.TimedOut || result.StdoutTruncated {
		return nil, failed
	}
	fields := strings.Fields(result.Stdout)
	if len(fields) == 1 && fields[0] == "disconnected" && (op == "tailscale/leave" || op == "tailscale/status") {
		return &pb.UpdateSandboxAccessResponse{Status: "disconnected"}, nil
	}
	if len(fields) != 3 || fields[0] != "connected" || (fields[2] != "ssh" && fields[2] != "private") || op == "tailscale/leave" {
		return nil, failed
	}
	ip, err := netip.ParseAddr(fields[1])
	if err != nil || !tailscaleRange.Contains(ip) {
		return nil, failed
	}
	ssh := fields[2] == "ssh"
	if (op == "tailscale/ssh/enable" && !ssh) || (op == "tailscale/ssh/disable" && ssh) {
		return nil, failed
	}
	return &pb.UpdateSandboxAccessResponse{Status: "connected", TailscaleIp: ip.String(), TailscaleSsh: ssh}, nil
}
