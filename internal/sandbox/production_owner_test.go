package sandbox

import (
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/database/migrations/migratedpg"
	"github.com/stretchr/testify/require"
)

type restoredOwnerPolicy struct{ ProductionPolicy }

func (restoredOwnerPolicy) EnabledFor(id string) bool { return id == "listed" }

func TestProductionOwnerAfterDiscoveryAndRevive(t *testing.T) {
	db := migratedpg.New(t, "split_owner")
	t.Setenv("EVS_SANDBOX_RECONCILER_ENABLED", "false")
	for _, path := range []string{"discovery", "reconciler", "direct"} {
		t.Run(path, func(t *testing.T) {
			mgr := &SandboxManager{db: db, backend: &onboardingCreateBackend{}, instances: map[string]*Instance{}, instancesBySandbox: map[string]*Instance{}, troopers: map[string]*Instance{}}
			mgr.SetProductionPolicy(restoredOwnerPolicy{})
			mgr.SetTenantTierResolver(func(string) string { return "enterprise" })
			cfg := InstanceConfig{TenantID: "backend", SessionID: path, Image: "image"}
			inst := &Instance{ID: path, Backend: "docker", Config: cfg, InstanceID: "listed", CreatedAt: time.Now(), Status: StatusStopped, LifecycleState: LifecycleStopped}
			_, err := mgr.writeInstance(inst, db)
			require.NoError(t, err)
			switch path {
			case "discovery":
				// Discovery returns backend labels without the platform instance ID.
				inst.InstanceID = ""
				mgr.SeedLiveInstancesForTest(map[string]*Instance{path: inst})
				mgr.hydrateRestoredInstanceMetadataFromDB()
				_, err = mgr.writeInstance(inst, db)
				require.NoError(t, err)
				require.True(t, mgr.warmInstanceCache())
			case "reconciler":
				_, err = mgr.ExecuteRevive(t.Context(), path, "", "")
				require.NoError(t, err)
			case "direct":
				_, err = mgr.ReviveSandbox(t.Context(), path)
				require.NoError(t, err)
			}
			live, ok := mgr.GetBySandboxID(path)
			require.True(t, ok)
			var owner string
			require.NoError(t, db.Get(&owner, `SELECT instance_id FROM sandbox_instances WHERE id=$1`, path))
			require.Equal(t, [2]string{"listed", "listed"}, [2]string{owner, live.EffectiveTenantID()})
			require.Equal(t, "backend", live.Config.TenantID)
		})
	}
}
