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
	managed := s.sandboxMgr != nil && s.lifecycleRepo != nil && s.db != nil && s.sandboxMgr.SupportsMachineClass(sandbox.LinuxCPUClass)
	guard := managed && s.productionProjects() != nil && machineRPC(m) != noMachineWrite
	if !guard && s.productionProjects() != nil {
		if err := s.checkSandboxOwnership(ctx, m); err != nil {
			return nil, err
		}
	}
	if !managed {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("access settings require a managed Linux sandbox"))
	}
	scope, err := s.resolveSandboxTenantInstanceScope(ctx, "")
	if err != nil {
		return nil, err
	}
	owner := scope.SandboxTenantID()
	inst := s.resolveSandboxByScope(ctx, m.SandboxId, scope)
	if owner == "" || m.SandboxId == "" || !scope.MatchesInstance(inst) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("sandbox not found"))
	}
	// The shared procedure requires write. The fixed status observation
	// does not require Production or a lock across guest I/O.
	if machineRPC(m) == noMachineWrite {
		err = s.sandboxPermissions(ctx, "sandbox_access", "sandboxes.read")
	} else {
		err = s.sandboxControlPermission(ctx, "sandbox_access")
	}
	if err != nil {
		return nil, err
	}
	key := strings.TrimSpace(m.TailscaleAuthKey)
	if !guard {
		if err := s.validateSandboxAccess(ctx, owner, m.Op, key); err != nil {
			return nil, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 55*time.Second)
	defer cancel()
	unavailable := connect.NewError(connect.CodeUnavailable, errors.New("could not update sandbox access"))
	var tx *sql.Tx
	if machineRPC(m) != noMachineWrite {
		tx, err = s.db.BeginTx(ctx, nil)
		if err != nil {
			return nil, unavailable
		}
		defer tx.Rollback()
	}
	state, internet, err := s.accessTarget(ctx, tx, owner, inst, guard)
	if err != nil {
		return nil, err
	}
	if guard {
		if err := s.validateSandboxAccess(ctx, owner, m.Op, key); err != nil {
			return nil, err
		}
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
			_, err = tx.ExecContext(ctx, `UPDATE sandbox_instances SET config=(config - 'tailscale_auth_key'::text - 'tailscale_enrolled'::text)
 #- '{env_vars,EVS_SEALED_TAILNET_KEY}' #- '{env_vars,SANDBOX_TAILSCALE_AUTH_KEY}',updated_at=now()
 WHERE id=$1 AND tenant_id=$2`, inst.ID, owner)
			if err != nil {
				return nil, unavailable
			}
		} else if err == nil && guard && out.Status == "connected" {
			// A manual join need not have a saved boot key. Persist only
			// membership so a later placement can require a disconnect.
			_, err = tx.ExecContext(ctx, `UPDATE sandbox_instances
 SET config=config || '{"tailscale_enrolled":true}'::jsonb,updated_at=now()
 WHERE id=$1 AND tenant_id=$2`, inst.ID, owner)
			if err != nil {
				return nil, unavailable
			}
		}
	}
	if err != nil {
		return nil, err
	}
	if tx != nil {
		if err = tx.Commit(); err != nil {
			return nil, unavailable
		}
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

func (s *Server) validateSandboxAccess(ctx context.Context, owner, op, key string) error {
	invalid := connect.NewError(connect.CodeInvalidArgument, errors.New("invalid access operation or Tailscale auth key"))
	switch op {
	case "desktop/enable", "desktop/disable", "tailscale/status", "tailscale/leave", "tailscale/ssh/enable", "tailscale/ssh/disable":
		if key != "" {
			return invalid
		}
	case "tailscale/join":
		if !sandbox.ValidTailnetKey(key) {
			return invalid
		}
	default:
		return invalid
	}
	if op == "tailscale/join" || op == "tailscale/ssh/enable" {
		return s.checkTailnetPlan(ctx, owner)
	}
	return nil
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
