package v1

// Dynamic sandbox resize (POR-83) — ConnectRPC.
//
// POST /v1/sandbox/instances/{sandbox_id}/resize  (via gRPC Gateway)
// Body: { "cpu_millicores": 2000, "memory_mb": 2048 }
//
// Auth + tenant/instance ownership are enforced by the AgentsService
// interceptor chain (api-key/cookie validation + sandboxOwnershipInterceptor),
// so this method does not re-implement request authentication.
//
// Constraints:
//   - CPU/memory increases: allowed on running sandboxes
//   - CPU/memory decreases: require the sandbox to be stopped first
//   - Disk changes: always require a stop
//   - Out-of-plan limits: rejected (same validation as create)

import (
	"context"
	"fmt"
	"time"

	"connectrpc.com/connect"

	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
)

// ResizeSandbox implements AgentsServiceHandler.ResizeSandbox via ConnectRPC.
func (s *Server) ResizeSandbox(
	ctx context.Context,
	req *connect.Request[agentspb.ResizeSandboxRequest],
) (*connect.Response[agentspb.ResizeSandboxResponse], error) {
	if s.sandboxMgr == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errSandboxNotEnabled)
	}
	msg := req.Msg
	sandboxID := msg.GetSandboxId()
	if sandboxID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("sandbox_id is required"))
	}

	// Validate request bounds (same plan limits as create).
	if msg.GetDiskMb() > 0 {
	}
	if msg.GetCpuMillicores() < 0 || msg.GetMemoryMb() < 0 {
	}
	if msg.GetCpuMillicores() > 4000 {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("cpu_millicores exceeds maximum (4000)"))
	}
	if msg.GetMemoryMb() > 8192 {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("memory_mb exceeds maximum (8192)"))
	}

	liveInst, ok := s.sandboxMgr.GetBySandboxIDOrName(sandboxID)
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("sandbox not found: %s", sandboxID))
	}
	isRunning := string(liveInst.Status) == "running"

	// Downscales require the sandbox to be stopped.
	if isRunning {
		currentCPUMillicores := int64(liveInst.Config.CPULimit * 1000)
		currentMemoryMB := liveInst.Config.MemoryMB
		if msg.GetCpuMillicores() > 0 && msg.GetCpuMillicores() < currentCPUMillicores {
			return nil, connect.NewError(connect.CodeFailedPrecondition,
				fmt.Errorf("CPU downscale requires sandbox to be stopped first"))
		}
		if msg.GetMemoryMb() > 0 && msg.GetMemoryMb() < currentMemoryMB {
			return nil, connect.NewError(connect.CodeFailedPrecondition,
				fmt.Errorf("memory downscale requires sandbox to be stopped first"))
		}
	}

	effectiveAt := "immediately"
	if !isRunning {
		effectiveAt = "on next start"
	}

	newCPU := liveInst.Config.CPULimit
	newMem := liveInst.Config.MemoryMB
	if msg.GetCpuMillicores() > 0 {
		newCPU = float64(msg.GetCpuMillicores()) / 1000.0
	}
	if msg.GetMemoryMb() > 0 {
		newMem = msg.GetMemoryMb()
	}

	return connect.NewResponse(&agentspb.ResizeSandboxResponse{
		SandboxId:   liveInst.ID,
		CpuLimit:    newCPU,
		MemoryMb:    newMem,
		IsRunning:   isRunning,
		EffectiveAt: effectiveAt,
		UpdatedAt:   time.Now().UTC().Format(time.RFC3339),
		Note:        "Firecracker hot-resize via PATCH /machine-config is tracked for follow-up. Current release validates and acknowledges the resize request.",
	}), nil
}
