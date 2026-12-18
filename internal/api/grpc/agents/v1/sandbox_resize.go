package v1

import (
	"context"
	"errors"
	"slices"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/lib/apikey"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	sandboxlc "github.com/everstacklabs/everstack/internal/orchestrator/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
)

func (s *Server) sandboxControlPermission(ctx context.Context, action string) error {
	return s.sandboxPermissions(ctx, action, "sandboxes.read", "sandboxes.write")
}

func (s *Server) sandboxPermissions(ctx context.Context, action string, permissions ...string) error {
	for _, permission := range permissions {
		if !apikey.Permits(contextkeys.GetAPIKeySurfaces(ctx), permission) ||
			entryaccess.CheckPermission(ctx, s.entryAuthorizationDB, action, permission) != nil {
			return connect.NewError(connect.CodePermissionDenied, errors.New("sandbox controls require "+permission))
		}
	}
	return nil
}

// ResizeSandbox changes only a saved managed machine profile. Wake discovers
// the new config from storage, under the same admission checks as any revive.
func (s *Server) ResizeSandbox(ctx context.Context, req *connect.Request[agentspb.ResizeSandboxRequest]) (*connect.Response[agentspb.ResizeSandboxResponse], error) {
	if s.sandboxMgr == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errSandboxNotEnabled)
	}
	m := req.Msg
	if m.SandboxId == "" || m.CpuMillicores < 0 || m.CpuMillicores > 8000 || m.MemoryMb < 0 || m.MemoryMb > 8192 ||
		m.DiskMb != 0 || (m.CpuMillicores == 0 && m.MemoryMb == 0) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("choose a supported CPU and memory size without changing the disk"))
	}
	scope, err := s.resolveSandboxTenantInstanceScope(ctx, "")
	if err != nil {
		return nil, err
	}
	if err := s.sandboxControlPermission(ctx, "sandbox_resize"); err != nil {
		return nil, err
	}
	owner := scope.SandboxTenantID()
	target := s.resolveSandboxByScope(ctx, m.SandboxId, scope)
	missing := connect.NewError(connect.CodeNotFound, errors.New("sandbox not found"))
	if !scope.MatchesInstance(target) {
		return nil, missing
	}
	if s.lifecycleRepo == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("resizing requires managed sandbox lifecycle support"))
	}
	row, err := s.lifecycleRepo.GetByID(ctx, target.ID)
	if errors.Is(err, sandboxlc.ErrNotFound) || err == nil && (owner == "" || row.TenantID != owner) {
		return nil, missing
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("could not load the sandbox size"))
	}
	current, revision := row.SavedMachine()
	if revision == "" || !s.sandboxMgr.WorkspacePersistenceConfigured() {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("resize requires a sleeping or archived standalone sandbox with a verified workspace and settled billing"))
	}
	sizes, custom := s.sandboxMgr.MachineSizes(owner)
	if custom || !s.sandboxMgr.SupportsMachineClass(sandbox.LinuxCPUClass) {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("this runtime does not offer managed sizes"))
	}
	cpu, memory := m.CpuMillicores, m.MemoryMb
	if cpu == 0 {
		cpu = int64(current.CPU * 1000)
	}
	if memory == 0 {
		memory = current.MemoryMB
	}
	index := slices.IndexFunc(sizes, func(size sandbox.MachineProfile) bool {
		return int64(size.CPU*1000) == cpu && size.MemoryMB == memory && size.DiskMB == current.DiskMB
	})
	if index < 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("choose an available size from this instance's machine catalog"))
	}
	size := sizes[index]
	updated := row.UpdatedAt
	if current != size {
		if m.ExpectedRevision != "" && m.ExpectedRevision != revision {
			return nil, connect.NewError(connect.CodeAborted, errors.New("the saved size changed. Refresh before resizing"))
		}
		updated, err = s.lifecycleRepo.ResizeSavedMachine(ctx, owner, row, size)
		switch {
		case errors.Is(err, sandboxlc.ErrResizeConflict):
			return nil, connect.NewError(connect.CodeAborted, err)
		case errors.Is(err, sandboxlc.ErrNotFound):
			return nil, missing
		case err != nil:
			return nil, connect.NewError(connect.CodeInternal, errors.New("could not save the sandbox size"))
		}
		s.sandboxMgr.RecordEvent(row.ID, row.SessionID, owner, sandbox.EventSandboxResized, "Saved the size for the next start", map[string]any{"from": current.ID, "to": size.ID}, nil, "")
	}
	return connect.NewResponse(&agentspb.ResizeSandboxResponse{SandboxId: row.ID, CpuLimit: size.CPU, MemoryMb: size.MemoryMB,
		EffectiveAt: "on next start", UpdatedAt: updated.UTC().Format(time.RFC3339Nano), Note: "The workspace stays saved. Compute charges resume when you start the sandbox."}), nil
}
