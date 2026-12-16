package v1

import (
	"context"
	"errors"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/everstacklabs/everstack/internal/sandbox"
)

// ExecuteSandboxCommand is the service entry for one-shot shell commands.
// It uses the console's owned-sandbox resolver and canonical ID, and the same
// execution path as its fs/process APIs (activity, history and exec.done).
func (s *Server) ExecuteSandboxCommand(ctx context.Context, id, command string, timeout time.Duration) (*sandbox.ExecResult, error) {
	if retention.Enabled(ctx) {
		return nil, retention.ErrContentPersistence
	}
	tenant, err := s.resolveTenantID(ctx, "")
	if err != nil {
		return nil, err
	}
	if s.sandboxMgr == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("sandbox not found"))
	}
	inst, ok := s.lookupOwnedSandbox(ctx, map[string]string{"sandbox_id": id}, tenant)
	if !ok || inst == nil || inst.Config.TenantID != tenant || !s.sandboxSessionMatchesTenant(inst) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("sandbox not found"))
	}
	if store := s.productionProjects(); store != nil {
		if !(sandbox.TenantInstanceScope{TenantID: tenant}).MatchesInstance(inst) {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("sandbox not found"))
		}
		if err := store.CheckMachines(ctx, tenant, []string{inst.ID}, false); err != nil {
			return nil, productionError(err)
		}
	}
	if !s.sandboxMgr.CanAccessMachine(ctx, tenant, inst.ID) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("sandbox not found"))
	}
	if strings.TrimSpace(command) == "" || timeout <= 0 || timeout > 120*time.Second {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("command and timeout between 1 and 120 seconds required"))
	}
	return s.sandboxMgr.ExecBySandboxID(ctx, inst.ID, sandbox.ExecRequest{Command: []string{"sh", "-c", command}, Timeout: timeout, MaxOutputBytes: 16 * 1024})
}
