package v1

import (
	"strings"

	sandboxlc "github.com/everstacklabs/everstack/internal/orchestrator/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/snapshot"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Read the evidence that was committed with the lifecycle transition. A
// running machine may have a previous verification timestamp, but its
// consumed archive is never presented as a current recovery point.
func (s *Server) sandboxContinuity(row *sandboxlc.Row) *agentspb.SandboxContinuity {
	c := &agentspb.SandboxContinuity{Scope: "workspace", SaveState: "none"}
	if s.sandboxMgr != nil {
		c.LimitBytes = s.sandboxMgr.WorkspaceMaxBytes()
		c.DurableStorage = s.sandboxMgr.WorkspacePersistenceConfigured()
	}
	if row.WorkspaceVerifiedAt.Valid {
		c.LastVerifiedAt = timestamppb.New(row.WorkspaceVerifiedAt.Time)
	}
	switch row.SleepReason.String {
	case "idle_timeout", "requested", "app_policy":
		c.StopReason = row.SleepReason.String
	}
	code, _, _ := strings.Cut(row.Error.String, ":")
	switch {
	case code == sandbox.WorkspaceErrorCodeRestoreFailed:
		c.SaveState = "restore_failed"
	case code == sandbox.WorkspaceErrorCodeNeedsAttention:
		c.SaveState = "unavailable"
	case row.LifecycleState == sandboxlc.StateStopping:
		c.SaveState = "saving"
		if row.ReconcileAttempts > 0 {
			c.SaveState = "retrying"
		}
	case row.LifecycleState == sandboxlc.StateRunning && code == sandbox.WorkspaceErrorCodeTooLarge:
		c.SaveState = "too_large"
	case row.LifecycleState == sandboxlc.StateRunning, row.LifecycleState == sandboxlc.StateTerminated:
		c.StopReason = ""
	case row.WorkspaceArchiveRef.String != "":
		n, ok := snapshot.WorkspaceReceipt(row.WorkspaceArchiveRef.String, snapshot.WorkspaceOwner{
			TenantID: row.TenantID, SandboxID: row.ID, Incarnation: row.Incarnation, RunID: row.WorkspaceRunID,
		})
		if !ok {
			c.SaveState = "unverified"
			break
		}
		c.SavedBytes = n
		c.SaveState = "verified"
		// Older rows predate workspace_verified_at. A receipt belonging to
		// this run was committed with stopped_at, after upload verification.
		if c.LastVerifiedAt == nil && row.StoppedAt.Valid {
			c.LastVerifiedAt = timestamppb.New(row.StoppedAt.Time)
		}
		if !c.DurableStorage {
			c.SaveState = "unavailable"
		}
	case row.WorkspaceSnapshotRef.String != "":
		c.SaveState = "local"
	}
	return c
}
