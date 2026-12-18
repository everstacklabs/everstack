package lifecycle

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/snapshot"
)

var ErrResizeConflict = errors.New("sandbox changed or is managed by an app. Refresh before resizing")

// SavedMachine is also used by the instance projection. Only a completed,
// independently restorable workspace can be moved to another compute size.
// Keep a historical metering cap or a managed agent's resources untouched.
func (r *Row) SavedMachine() (sandbox.MachineProfile, string) {
	if (r.LifecycleState != StateSleeping && r.LifecycleState != StateArchived) ||
		r.DesiredState != r.LifecycleState || r.BillingStartedAt.Valid || r.BillingEndedAt.Valid ||
		(r.LifecycleState == StateSleeping && r.Status != "stopped") || (r.LifecycleState == StateArchived && r.Status != "archived") ||
		r.ReconcileLockedAt.Valid ||
		r.ContainerID.String != "" || r.ReconcileLockedBy.Valid || r.Error.String != "" ||
		r.ErrorReason.String != "" || r.AgentID.String != "" || r.Persistent || r.KeepWarm ||
		r.Backend != "firecracker-agent" && r.Backend != "firecracker" ||
		r.Incarnation == "" || r.WorkspaceRunID == "" || !r.StoppedAt.Valid {
		return sandbox.MachineProfile{}, ""
	}
	if _, ok := snapshot.WorkspaceReceipt(r.WorkspaceArchiveRef.String, snapshot.WorkspaceOwner{
		TenantID: r.TenantID, SandboxID: r.ID, Incarnation: r.Incarnation, RunID: r.WorkspaceRunID,
	}); !ok {
		return sandbox.MachineProfile{}, ""
	}
	var cfg sandbox.InstanceConfig
	if json.Unmarshal(r.Config, &cfg) != nil || cfg.AgentID != "" || cfg.AgentSession || cfg.Metered != nil ||
		cfg.TenantID != r.TenantID || cfg.SessionID != r.SessionID || cfg.MachineClass != "" && cfg.MachineClass != sandbox.LinuxCPUClass {
		return sandbox.MachineProfile{}, ""
	}
	size, ok := sandbox.MatchManagedMachineProfile(sandbox.SandboxConfig{CPULimit: cfg.CPULimit, MemoryMB: cfg.MemoryMB, DiskMB: cfg.DiskMB})
	if !ok {
		return sandbox.MachineProfile{}, ""
	}
	// Include the previous write, so A -> B -> A still invalidates an old tab.
	rev := sha256.Sum256([]byte(r.Incarnation + "\x00" + r.WorkspaceRunID + "\x00" + size.ID + "\x00" + r.UpdatedAt.UTC().Format(time.RFC3339Nano)))
	return size, fmt.Sprintf("%x", rev[:16])
}

// ResizeSavedMachine commits just the size. A concurrent wake either consumes
// the already committed size or changes desired_state first and wins. The
// receipt, workspace identity and the bill for the last run never change.
func (repo *Repository) ResizeSavedMachine(ctx context.Context, owner string, before Row, size sandbox.MachineProfile) (time.Time, error) {
	if owner == "" || owner != before.TenantID {
		return time.Time{}, ErrNotFound
	}
	current, revision := before.SavedMachine()
	if revision == "" || current.DiskMB != size.DiskMB {
		return time.Time{}, ErrResizeConflict
	}
	if match, ok := sandbox.MatchManagedMachineProfile(sandbox.SandboxConfig{CPULimit: size.CPU, MemoryMB: size.MemoryMB, DiskMB: size.DiskMB}); !ok || match != size {
		return time.Time{}, sandbox.ErrUnsupportedSandboxSize
	}

	var updated time.Time
	err := repo.db.GetContext(ctx, &updated, `UPDATE sandbox_instances s SET
  config=s.config || jsonb_build_object('cpu_limit',$9::double precision,'memory_mb',$10::bigint),
  updated_at=clock_timestamp()
 WHERE s.id=$1 AND s.tenant_id=$2 AND COALESCE(NULLIF(s.instance_id,''),s.tenant_id)=$2
 AND s.workspace_incarnation=$3 AND s.workspace_run_id=$4 AND s.workspace_archive_ref=$5
 AND s.updated_at=$6 AND s.config=$7::jsonb AND s.lifecycle_state=$8 AND s.desired_state=$8
 AND ((s.lifecycle_state='sleeping' AND s.status='stopped') OR (s.lifecycle_state='archived' AND s.status='archived'))
 AND s.destroyed_at IS NULL AND s.stopped_at IS NOT NULL AND s.billing_started_at IS NULL AND s.billing_ended_at IS NULL
 AND NULLIF(s.container_id,'') IS NULL AND s.reconcile_locked_by IS NULL AND s.reconcile_locked_at IS NULL
 AND NULLIF(s.error,'') IS NULL AND NULLIF(s.error_reason,'') IS NULL
 AND NULLIF(s.agent_id,'') IS NULL AND NOT s.persistent AND NOT COALESCE(s.keep_warm,false)
 AND NOT EXISTS (SELECT 1 FROM sandbox_apps a WHERE a.sandbox_id=s.id AND a.incarnation=s.workspace_incarnation
     AND (a.published OR a.pending_release IS NOT NULL))
 AND NOT EXISTS (SELECT 1 FROM sandbox_app_targets t WHERE t.sandbox_id=s.id AND t.incarnation=s.workspace_incarnation)
 RETURNING s.updated_at`,
		before.ID, owner, before.Incarnation, before.WorkspaceRunID, before.WorkspaceArchiveRef.String,
		before.UpdatedAt, string(before.Config), before.LifecycleState, size.CPU, size.MemoryMB)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, ErrResizeConflict
	}
	return updated, err
}
