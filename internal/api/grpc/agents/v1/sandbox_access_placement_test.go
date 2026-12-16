package v1

import (
	"context"
	"errors"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
)

// At the point the gateway asks about the plan, a placement must either
// wait for this access change or cause a refusal before any guest action.
func TestAccessPlacementDuringPlan(t *testing.T) {
	rpc, tenant, targets, guest := productionAccessFixture(t)
	s := rpc.server
	store := s.productionProjects()
	member := machineCallers[2].context(t.Context(), tenant)
	for _, target := range targets {
		t.Run(target.id, func(t *testing.T) {
			guest.calls = nil
			pgscratch.MustExec(t, s.db, `DELETE FROM hosting_placements; DELETE FROM sandbox_crons; DELETE FROM sandbox_webhooks`)
			p, err := store.Create(t.Context(), tenant, "user", "race-"+target.id, "Race")
			require.NoError(t, err)
			place := func(ctx context.Context) error {
				_, err := store.Place(ctx, tenant, p.ID, p.ProductionID, projects.Placement{Revision: p.Revision, Slug: "web", Name: "Web", SandboxID: "main"})
				return err
			}
			otherID := "other-" + target.id
			_, err = s.db.Exec(`INSERT INTO sandbox_instances(id,tenant_id,instance_id,session_id,backend,image,lifecycle_state,workspace_incarnation)
			 VALUES($1::text,$2::text,$2::text,'sid-'||$1::text,'firecracker','test','running','inc-'||$1)`, otherID, tenant)
			require.NoError(t, err)
			unrelated, err := store.Create(t.Context(), tenant, "user", otherID, "Other")
			require.NoError(t, err)
			var attempted bool
			var placementErr error
			s.sandboxMgr.ConfigureCloudNetwork(func(ctx context.Context, _ string) (bool, error) {
				attempted = true
				unrelatedCtx, release := context.WithTimeout(ctx, 2*time.Second)
				defer release()
				_, err := store.Place(unrelatedCtx, tenant, unrelated.ID, unrelated.ProductionID, projects.Placement{Revision: unrelated.Revision, Slug: "worker", Name: "Worker", SandboxID: otherID})
				require.NoError(t, err, "an unrelated placement must not wait for a guest")
				other, cancel := context.WithTimeout(ctx, 350*time.Millisecond)
				defer cancel()
				placementErr = place(other)
				return true, nil
			}, nil)
			_, err = s.UpdateSandboxAccess(member, connect.NewRequest(accessRequest(target.id, "tailscale/ssh/enable")))
			require.True(t, attempted)
			switch {
			case errors.Is(placementErr, context.DeadlineExceeded):
				require.NoError(t, err)
				require.Len(t, guest.calls, 1)
				require.ErrorIs(t, place(t.Context()), projects.ErrTailnet)
				_, err = s.UpdateSandboxAccess(member, connect.NewRequest(accessRequest(target.id, "tailscale/leave")))
				require.NoError(t, err)
				require.NoError(t, place(t.Context()))
			case placementErr == nil:
				require.Empty(t, guest.calls, "machine was placed before the access change")
				require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
			default:
				t.Fatal(placementErr)
			}
			attempted = false
			_, err = s.UpdateSandboxAccess(member, connect.NewRequest(accessRequest(target.id, "tailscale/ssh/enable")))
			require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
			require.False(t, attempted)
		})
	}
}

// Pause a real placement after it has locked the origin but before the
// insert is visible. A second gateway must not reach the plan or guest.
func TestPlacementBeforeAccess(t *testing.T) {
	rpc, tenant, targets, guest := productionAccessFixture(t)
	s := rpc.server
	member := machineCallers[2].context(t.Context(), tenant)
	pgscratch.MustExec(t, s.db, `DELETE FROM hosting_placements; UPDATE sandbox_crons SET enabled=false; DELETE FROM sandbox_webhooks`)
	p, err := s.productionProjects().Create(t.Context(), tenant, "user", "race", "Race")
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	blocker, err := s.db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer blocker.Rollback()
	_, err = blocker.ExecContext(ctx, `LOCK TABLE hosting_placements IN SHARE MODE`)
	require.NoError(t, err)
	placed := make(chan error, 1)
	go func() {
		_, err := s.productionProjects().Place(ctx, tenant, p.ID, p.ProductionID, projects.Placement{Revision: p.Revision, Slug: "web", Name: "Web", SandboxID: "main"})
		placed <- err
	}()
	require.Eventually(t, func() bool {
		var waiting bool
		err := s.db.GetContext(ctx, &waiting, `SELECT EXISTS (
         SELECT 1 FROM pg_locks WHERE relation='hosting_placements'::regclass
         AND database=(SELECT oid FROM pg_database WHERE datname=current_database())
         AND NOT granted AND mode='RowExclusiveLock')`)
		return err == nil && waiting
	}, 5*time.Second, 10*time.Millisecond)
	for _, target := range targets {
		rpc.access(t, member, accessRequest(target.id, "tailscale/ssh/enable"), codes.Aborted)
	}
	// The member could already have passed the RPC gate before placement.
	// Re-enabling a paused job must wait and recheck at the write itself.
	edited := make(chan error, 1)
	go func() {
		enabled := true
		_, err := s.UpdateCron(member, connect.NewRequest(&pb.UpdateCronRequest{Id: 2, Enabled: &enabled}))
		edited <- err
	}()
	require.Eventually(t, func() bool {
		var waiting bool
		return s.db.GetContext(ctx, &waiting, `SELECT EXISTS (SELECT 1 FROM pg_locks
 WHERE database=(SELECT oid FROM pg_database WHERE datname=current_database())
 AND locktype='advisory' AND NOT granted AND mode='ShareLock')`) == nil && waiting
	}, 5*time.Second, 10*time.Millisecond)
	require.NoError(t, blocker.Commit())
	require.NoError(t, <-placed)
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(<-edited))
	var enabled bool
	require.NoError(t, s.db.Get(&enabled, `SELECT enabled FROM sandbox_crons WHERE id=2`))
	require.False(t, enabled)
	for _, target := range targets {
		rpc.access(t, member, accessRequest(target.id, "tailscale/ssh/enable"), codes.PermissionDenied)
		rpc.access(t, member, accessRequest(target.id, "unrecognized"), codes.PermissionDenied)
	}
	require.Empty(t, guest.calls)
	require.Zero(t, guest.plans)
}

func TestPlacementRequiresTailnetDisconnect(t *testing.T) {
	rpc, tenant, _, _ := productionAccessFixture(t)
	s := rpc.server
	store := s.productionProjects()
	s.sandboxMgr.SetDB(s.db)
	t.Cleanup(func() { s.sandboxMgr.SetDB(nil) })
	ctx := machineCallers[0].context(t.Context(), tenant)
	pgscratch.MustExec(t, s.db, `DELETE FROM hosting_placements; DELETE FROM sandbox_crons; DELETE FROM sandbox_webhooks`)
	p, err := store.Create(ctx, tenant, "user", "tailnet", "Tailnet")
	require.NoError(t, err)
	place := func() error {
		_, err := store.Place(ctx, tenant, p.ID, p.ProductionID, projects.Placement{Revision: p.Revision, Slug: "web", Name: "Web", SandboxID: "main"})
		return err
	}
	for _, id := range []string{"main", "peer"} {
		for _, cfg := range []string{
			`{"tailscale_auth_key":"DO_NOT_RETURN"}`,
			`{"env_vars":{"EVS_SEALED_TAILNET_KEY":"DO_NOT_RETURN"}}`,
			`{"env_vars":{"SANDBOX_TAILSCALE_AUTH_KEY":"DO_NOT_RETURN"}}`,
			`{"tailscale_enrolled":true}`,
		} {
			_, err = s.db.Exec(`UPDATE sandbox_instances SET config=$2::jsonb WHERE id=$1`, id, cfg)
			require.NoError(t, err)
			require.EqualError(t, place(), "Disconnect Tailscale from this machine first.", id)
			_, err = s.UpdateSandboxAccess(ctx, connect.NewRequest(accessRequest(id, "tailscale/leave")))
			require.NoError(t, err)
		}
		_, err = s.UpdateSandboxAccess(ctx, connect.NewRequest(accessRequest(id, "tailscale/join")))
		require.NoError(t, err)
		require.NoError(t, s.sandboxMgr.PatchInstanceConfig(ctx, id, func(cfg *sandbox.InstanceConfig) { cfg.WorkDir = "/workspace" }))
		require.EqualError(t, place(), "Disconnect Tailscale from this machine first.")
		_, err = s.UpdateSandboxAccess(ctx, connect.NewRequest(accessRequest(id, "tailscale/leave")))
		require.NoError(t, err)
	}
	require.NoError(t, place())
	rpc.access(t, ctx, accessRequest("peer", "tailscale/join"), codes.OK)
	rpc.access(t, machineCallers[2].context(ctx, tenant), accessRequest("peer", "tailscale/join"), codes.PermissionDenied)
}
