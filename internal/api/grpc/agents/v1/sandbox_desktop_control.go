package v1

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"connectrpc.com/connect"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/sandbox"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// The handoff serializes ComputerUse input across gateway replicas. It does
// not lock unrelated shell sessions or grant anyone access to a sandbox.
type desktopTarget struct {
	owner, id, session, run string
}

func (s *Server) desktopTarget(ctx context.Context, requested string) (desktopTarget, error) {
	if s.sandboxMgr == nil {
		return desktopTarget{}, connect.NewError(connect.CodeUnavailable, errSandboxNotEnabled)
	}
	scope, err := s.resolveSandboxTenantInstanceScope(ctx, "")
	if err != nil {
		return desktopTarget{}, err
	}
	if err := s.sandboxControlPermission(ctx, "sandbox_desktop"); err != nil {
		return desktopTarget{}, err
	}
	inst := s.resolveSandboxByScope(ctx, requested, scope)
	if requested == "" || !scope.MatchesInstance(inst) {
		return desktopTarget{}, connect.NewError(connect.CodeNotFound, errors.New("sandbox not found"))
	}
	target := desktopTarget{owner: scope.SandboxTenantID(), id: inst.ID, session: inst.Config.SessionID}
	if s.lifecycleRepo == nil || !s.sandboxMgr.SupportsMachineClass(sandbox.LinuxCPUClass) {
		// Older self-hosted backends may already run their own X server.
		return target, nil
	}
	if s.db == nil {
		return desktopTarget{}, desktopUnavailable()
	}
	err = s.db.QueryRowContext(ctx, `SELECT workspace_run_id FROM sandbox_instances WHERE `+desktopRunning,
		target.id, target.owner).Scan(&target.run)
	if errors.Is(err, sql.ErrNoRows) {
		return desktopTarget{}, connect.NewError(connect.CodeFailedPrecondition, errors.New("start a sandbox with desktop access enabled first"))
	}
	if err != nil {
		return desktopTarget{}, desktopUnavailable()
	}
	return target, nil
}

// Management commands never wake a guest. Require the persisted opt-in on
// every RPC, including requests resolved from a stale process cache.
const desktopRunning = `id=$1 AND tenant_id=$2 AND COALESCE(NULLIF(instance_id,''),tenant_id)=$2
 AND destroyed_at IS NULL AND status='running' AND lifecycle_state='running' AND desired_state='running'
 AND NULLIF(workspace_run_id,'') IS NOT NULL
 AND (config->'env_vars'->>'SANDBOX_COMPUTER_USE'='1' OR config->>'computer_use'='true')`

func desktopUnavailable() error {
	return connect.NewError(connect.CodeUnavailable, errors.New("desktop temporarily unavailable"))
}

func desktopActor(ctx context.Context) string {
	if id := contextkeys.GetAPIKeyID(ctx); id != "" {
		return "key:" + id
	}
	if hash := contextkeys.GetAPIKeyHash(ctx); hash != "" {
		return "hash:" + hash
	}
	if id := contextkeys.GetAuthenticatedUserID(ctx); id != "" {
		return "user:" + id
	}
	return ""
}

func desktopHolder(actor, token string) []byte {
	digest := sha256.Sum256([]byte(actor + "\x00" + token))
	return digest[:]
}

func (s *Server) desktopControl(ctx context.Context, t desktopTarget, m *pb.ComputerUseRequest, action func() (*pb.ComputerUseResponse, error)) (*pb.ComputerUseResponse, error) {
	control := strings.HasPrefix(m.Op, "control/")
	if t.run == "" {
		if control || m.ControlToken != "" {
			return nil, connect.NewError(connect.CodeUnimplemented, errors.New("interactive control requires a managed sandbox"))
		}
		return action()
	}
	actor := desktopActor(ctx)
	if (control || m.ControlToken != "") && actor == "" {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("sign in to control this desktop"))
	}
	denied := connect.NewError(connect.CodePermissionDenied, errors.New("desktop control is held by another session or has expired"))
	if m.ControlToken != "" && len(m.ControlToken) != 64 {
		return nil, denied
	}

	// Serialize only input and handoff calls. Never hold a DB connection for a
	// viewer. Keep the run stable during a single bounded input operation.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, desktopUnavailable()
	}
	defer tx.Rollback()
	var locked bool
	if err = tx.QueryRowContext(ctx, `SELECT pg_try_advisory_xact_lock(hashtextextended('desktop:'||$1::text,0))`, t.id).Scan(&locked); err != nil {
		return nil, desktopUnavailable()
	}
	if !locked {
		return nil, connect.NewError(connect.CodeAborted, errors.New("another desktop input is in progress"))
	}
	var ok bool
	if err = tx.QueryRowContext(ctx, `SELECT true FROM sandbox_instances WHERE `+desktopRunning+` AND workspace_run_id=$3 FOR SHARE NOWAIT`, t.id, t.owner, t.run).Scan(&ok); err != nil {
		return nil, connect.NewError(connect.CodeAborted, errors.New("the sandbox changed. Reopen the desktop"))
	}
	var holder []byte
	err = tx.QueryRowContext(ctx, `SELECT holder FROM sandbox_desktop_controls
 WHERE sandbox_id=$1 AND tenant_id=$2 AND run_id=$3 AND expires_at>clock_timestamp()`, t.id, t.owner, t.run).Scan(&holder)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, desktopUnavailable()
	}
	active := len(holder) > 0
	matches := active && m.ControlToken != "" && subtle.ConstantTimeCompare(desktopHolder(actor, m.ControlToken), holder) == 1
	response := &pb.ComputerUseResponse{Status: "ok"}
	switch m.Op {
	case "control/acquire", "control/renew":
		if m.Op == "control/acquire" {
			if active {
				return nil, connect.NewError(connect.CodeAlreadyExists, errors.New("another session has control. Try again in a minute"))
			}
			var seed [32]byte
			if _, err = rand.Read(seed[:]); err != nil {
				return nil, desktopUnavailable()
			}
			response.ControlToken = hex.EncodeToString(seed[:])
			holder = desktopHolder(actor, response.ControlToken)
		} else if !matches {
			return nil, denied
		}
		var expires time.Time
		err = tx.QueryRowContext(ctx, `INSERT INTO sandbox_desktop_controls(sandbox_id,tenant_id,run_id,holder,expires_at)
 VALUES($1,$2,$3,$4,clock_timestamp()+interval '60 seconds') ON CONFLICT(sandbox_id) DO UPDATE
 SET tenant_id=excluded.tenant_id,run_id=excluded.run_id,holder=excluded.holder,expires_at=excluded.expires_at
 RETURNING expires_at`, t.id, t.owner, t.run, holder).Scan(&expires)
		if err != nil {
			return nil, desktopUnavailable()
		}
		response.ControlExpiresAt = timestamppb.New(expires)
	case "control/release":
		if !matches {
			return nil, denied
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM sandbox_desktop_controls WHERE sandbox_id=$1 AND tenant_id=$2 AND run_id=$3`, t.id, t.owner, t.run); err != nil {
			return nil, desktopUnavailable()
		}
	default:
		// Existing automation can drive an unclaimed desktop. Never downgrade a
		// stale human input into an unauthenticated automation command.
		if (active || m.ControlToken != "") && !matches {
			return nil, denied
		}
		response, err = action()
		if err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, desktopUnavailable()
	}
	if m.Op == "control/acquire" {
		s.sandboxMgr.RecordEvent(t.id, t.session, t.owner, sandbox.EventDesktopControl, "Desktop control acquired", nil, nil, "")
	}
	return response, nil
}
