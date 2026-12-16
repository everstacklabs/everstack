package apps

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/everstacklabs/everstack/internal/github"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestPGPushMarkedOrphanCannotPromote(t *testing.T) {
	for _, tc := range []struct{ name, mutate string }{
		{"run", `DELETE FROM hosting_push_runs WHERE tenant_id=$1`},
		{"link", `UPDATE hosting_push_runs SET release_id=NULL WHERE tenant_id=$1`},
		{"placement", `DELETE FROM hosting_placements WHERE tenant_id=$1`},
		{"project", `DELETE FROM hosting_projects WHERE tenant_id=$1`},
		{"marker", `UPDATE sandbox_app_releases r SET spec=jsonb_set(spec,'{push}','null'::jsonb)
 FROM sandbox_apps a WHERE a.tenant_id=$1 AND a.pending_release=r.id AND a.label=r.app_label`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPushFixture(t)
			f.runtime()
			saved := f.enable(t)
			tip := strings.Repeat("f", 40)
			key := f.admit(t, tip)
			j := f.claimPush(t)
			ctx := t.Context()
			require.NoError(t, f.beginPushAttempt(ctx, &j))
			require.NoError(t, f.recordPhase(ctx, j, "start"))
			require.NoError(t, f.preparePushCheckout(ctx, &j))
			require.Empty(t, f.launch(ctx, &j, j.ID))
			// Lose the run after the last successful GitHub response. The
			// transaction itself must refuse the swap even with that response.
			head, err := f.candidateHead(ctx, j)
			require.NoError(t, err)
			_, err = f.DB.Exec(tc.mutate, f.tenant)
			require.NoError(t, err)
			require.ErrorIs(t, f.promoteRelease(ctx, j, j.push.boot, head), pushRunMissing)
			manual := j
			manual.Config.Push = nil
			require.ErrorIs(t, f.promote(ctx, manual, j.push.boot), pushRunMissing)
			require.NoError(t, f.finishPush(ctx, j, pushRunMissing))
			require.Equal(t, pushRunMissing, f.lastEvent(t, key).Reason)
			require.Equal(t, "failed", f.releaseState(t, key))
			require.Equal(t, saved.Active, f.status(t).Active)
			require.Empty(t, f.status(t).Pending)
			require.Zero(t, f.count(t, countInFlight))
		})
	}
}

func TestPGPushOrphanAtClaim(t *testing.T) {
	f := newPushFixture(t)
	g := f.runtime()
	saved := f.enable(t)
	key := f.admit(t, strings.Repeat("d", 40))
	_, err := f.DB.Exec(`UPDATE sandbox_app_releases r SET spec=jsonb_set(spec,'{push}','null'::jsonb)
 FROM sandbox_apps a WHERE a.tenant_id=$1 AND a.pending_release=r.id AND a.label=r.app_label`, f.tenant)
	require.NoError(t, err)
	before := len(g.calls)
	f.process(t.Context(), f.claimPush(t))
	require.Len(t, g.calls, before)
	require.Equal(t, pushRunMissing, f.lastEvent(t, key).Reason)
	require.Empty(t, f.status(t).Pending)
	require.Equal(t, saved.Active, f.status(t).Active)
}

func TestPGPushReplicaFencingAndReclaim(t *testing.T) {
	f := newPushFixture(t)
	g := f.runtime()
	f.enable(t)
	tip := strings.Repeat("e", 40)
	f.observe(t, tip)
	ctx := t.Context()
	done := make(chan error, 2)
	for range 2 {
		go func() { done <- f.admitNextPush(ctx, f.DB, f.tenant) }()
	}
	for range 2 {
		err := <-done
		if !errors.Is(err, sql.ErrNoRows) {
			require.NoError(t, err)
		}
	}
	require.Equal(t, 2, f.count(t, countHistory))
	require.Equal(t, 1, f.count(t, countInFlight))
	original := f.claimPush(t)
	require.NoError(t, f.beginPushAttempt(ctx, &original))
	require.NoError(t, f.recordPhase(ctx, original, "start"))
	require.NoError(t, f.preparePushCheckout(ctx, &original))
	require.Empty(t, f.launch(ctx, &original, original.ID))
	_, err := f.DB.Exec(`UPDATE sandbox_apps SET lease_until=now()-interval '1 second' WHERE tenant_id=$1 AND lease=$2`, f.tenant, original.Lease)
	require.NoError(t, err)
	second := f.claimPush(t)
	require.Equal(t, second.Key, original.Key)
	require.NotEqual(t, second.Lease, original.Lease)
	require.ErrorIs(t, f.promote(ctx, original, original.push.boot), ErrChanged)
	require.ErrorIs(t, f.finishPush(ctx, original, pushSuperseded), ErrChanged)
	require.Equal(t, second.Key, f.status(t).Pending)
	require.True(t, g.units[f.id+"/evs-release-"+second.Key+".service"])
	f.process(ctx, second)
	require.Equal(t, second.Key, f.status(t).Active)
	require.Equal(t, 2, f.lastEvent(t, second.Key).Attempt)
	require.Equal(t, []string{tip}, g.fetched)
}

func TestPGPushPruneNullsLink(t *testing.T) {
	f := newPushFixture(t)
	f.runtime()
	f.enable(t)
	key := f.admit(t, strings.Repeat("d", 40))
	f.process(t.Context(), f.claimPush(t))
	require.Equal(t, key, f.status(t).Active)
	f.admit(t, strings.Repeat("e", 40))
	j := f.claimPush(t)
	f.process(t.Context(), j)
	require.Equal(t, j.Key, f.status(t).Active)
	require.Equal(t, "retired", f.releaseState(t, key))
	ctx := t.Context()
	tx, err := f.DB.BeginTxx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	_, err = tx.Exec(`INSERT INTO sandbox_app_releases(id,app_label,spec,state,created_by)
 SELECT gen_random_uuid()::text,a.label,'{}','failed','test' FROM sandbox_apps a CROSS JOIN generate_series(1,21)
 WHERE a.tenant_id=$1 AND a.label=$2`, f.tenant, j.Label)
	require.NoError(t, err)
	require.NoError(t, pruneReleaseHistory(ctx, tx, j.Tenant, j.ID, j.Label))
	require.NoError(t, tx.Commit())
	require.Equal(t, 1, f.count(t, countRuns+" AND state='served' AND release_id IS NULL"))
	require.Equal(t, "served", f.lastEvent(t, key).Transition)
	require.Equal(t, j.Key, f.status(t).Active)
}

func TestPGPushRevocationAtEachPhase(t *testing.T) {
	for _, phase := range []string{"admission", "checkout", "promotion"} {
		for _, change := range []string{"departure", "rejoin", "demotion"} {
			t.Run(phase+"/"+change, func(t *testing.T) {
				f := newPushFixture(t)
				g := f.runtime()
				saved := f.enable(t)
				loseApproval := func() {
					if change == "demotion" {
						t.Setenv("EVS_ACCESS_ENTRY_MODE", "shadow")
						f.platform.Exec(t, `UPDATE everstack.organization_members SET role='member' WHERE organization_id=$1 AND user_id=$2`, f.org, f.user)
						return
					}
					f.platform.Exec(t, `DELETE FROM everstack.organization_members WHERE organization_id=$1 AND user_id=$2`, f.org, f.user)
					if change == "rejoin" {
						f.platform.AddOrgMembership(t, uuid.MustParse(f.org), "owner")
					}
				}
				tip := strings.Repeat("d", 40)
				if phase == "admission" {
					f.observe(t, tip)
					loseApproval()
					require.NoError(t, f.admitNextPush(t.Context(), f.DB, f.tenant))
					require.Equal(t, 1, f.count(t, countHistory))
					require.Zero(t, f.count(t, countWaiting))
				} else {
					key := f.admit(t, tip)
					j := f.claimPush(t)
					if phase == "checkout" {
						loseApproval()
					} else {
						g.onBuild = loseApproval
					}
					f.process(t.Context(), j)
					require.Equal(t, pushApprovalRevoked, f.lastEvent(t, key).Reason)
				}
				require.Equal(t, saved.Active, f.status(t).Active)
				require.Empty(t, f.status(t).Pending)
				require.Equal(t, 1, f.count(t, `SELECT count(*) FROM hosting_push_rules WHERE tenant_id=$1 AND NOT enabled AND revision=2`))
				require.Equal(t, 1, f.count(t, countEvents+" AND transition='revoked'"))
				if phase == "promotion" {
					require.Len(t, g.fetched, 1)
				} else {
					require.Empty(t, g.fetched)
				}
			})
		}
	}
}

func TestPGPushPolicyOffBlocksAndRecovers(t *testing.T) {
	f := newPushFixture(t)
	g := f.runtime()
	saved := f.enable(t)
	key := f.admit(t, strings.Repeat("e", 40))
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "off")
	f.process(t.Context(), f.claimPush(t))
	require.Equal(t, pushPolicyUnavailable, f.lastEvent(t, key).Reason)
	require.Empty(t, g.fetched)
	require.Equal(t, key, f.status(t).Pending)
	require.Equal(t, saved.Active, f.status(t).Active)
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
	g.onBuild = func() { t.Setenv("EVS_ACCESS_ENTRY_MODE", "off") }
	f.process(t.Context(), f.claimPush(t))
	require.Equal(t, pushPolicyUnavailable, f.lastEvent(t, key).Reason)
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM hosting_push_rules WHERE tenant_id=$1 AND enabled AND revision=1`))
	require.Equal(t, saved.Active, f.status(t).Active)
	require.Equal(t, key, f.status(t).Pending)
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
	g.onBuild = nil
	f.process(t.Context(), f.claimPush(t))
	require.Equal(t, key, f.status(t).Active)
	// A live release keeps its pinned SHA after the rollout and rule turn off.
	f.LivePush, f.Push = f.Push, nil
	f.remote.setTip("")
	_, err := f.DB.Exec("UPDATE sandbox_apps SET next_check=now() WHERE tenant_id=$1", f.tenant)
	require.NoError(t, err)
	j, err := f.claim(t.Context())
	require.NoError(t, err)
	require.False(t, j.Pending)
	head, err := f.servingPushHead(t.Context(), j)
	require.NoError(t, err)
	require.True(t, head.Missing)
	require.Equal(t, j.Commit, f.remote.requests[len(f.remote.requests)-1].ServingCommit)
	require.ErrorIs(t, f.promoteRelease(t.Context(), j, "", github.PushHead{}), pushDisabled)
}

func TestPGPushReclaimAfterCrash(t *testing.T) {
	for _, scenario := range []string{"orphan", "replacement boot", "orphan on replacement boot"} {
		t.Run(scenario, func(t *testing.T) {
			f := newPushFixture(t)
			g := f.runtime()
			saved := f.enable(t)
			key := f.admit(t, strings.Repeat("d", 40))
			ctx := t.Context()
			j := f.claimPush(t)
			require.NoError(t, f.beginPushAttempt(ctx, &j))
			require.NoError(t, f.recordPhase(ctx, j, "start"))
			require.NoError(t, f.preparePushCheckout(ctx, &j))
			require.Empty(t, f.launch(ctx, &j, j.ID))
			unit := f.id + "/evs-release-" + key + ".service"
			require.True(t, g.units[unit])
			// Simulate a controller dying without finalizing its ready candidate.
			_, err := f.DB.Exec(`UPDATE sandbox_apps SET lease_until=now()-interval '1 second'
 WHERE tenant_id=$1 AND sandbox_id=$2 AND lease=$3`, f.tenant, f.id, j.Lease)
			require.NoError(t, err)
			if strings.Contains(scenario, "orphan") {
				_, err = f.DB.Exec("DELETE FROM hosting_push_runs WHERE tenant_id=$1 AND release_id=$2", f.tenant, key)
				require.NoError(t, err)
			}
			if strings.Contains(scenario, "replacement") {
				// Simulate an unrelated unit with the same name on a fresh boot.
				_, err = f.DB.Exec("UPDATE sandbox_instances SET workspace_run_id='replacement' WHERE instance_id=$1 AND id=$2", f.tenant, f.id)
				require.NoError(t, err)
			}
			f.process(ctx, f.claimPush(t))
			require.Equal(t, saved.Active, f.status(t).Active)
			require.Empty(t, f.status(t).Pending)
			require.Equal(t, "failed", f.releaseState(t, key))
			require.Equal(t, strings.Contains(scenario, "replacement"), g.units[unit])
			require.True(t, g.units[f.id+"/evs-release-"+saved.Active+".service"])
			require.Len(t, g.fetched, 1)
		})
	}
}

func TestPGPushRetentionDuringBuild(t *testing.T) {
	f := newPushFixture(t)
	g := f.runtime()
	saved := f.enable(t)
	key := f.admit(t, strings.Repeat("b", 40))
	var hold atomic.Bool
	f.Push.Retention = func(context.Context) (bool, error) { return hold.Load(), nil }
	g.onBuild = func() { hold.Store(true) }
	f.process(t.Context(), f.claimPush(t))
	require.Equal(t, saved.Active, f.status(t).Active)
	require.Equal(t, key, f.status(t).Pending)
	require.Equal(t, "attempt", f.lastEvent(t, key).Transition)
	require.False(t, g.units[f.id+"/evs-release-"+key+".service"])
	for _, command := range g.commands {
		require.NotContains(t, command, "systemd-run --unit=evs-release-"+key+".service")
	}
	require.Equal(t, 1, f.count(t, countInFlight+" AND attempts=1"))
	events, requests, calls := f.count(t, countEvents), len(f.remote.requests), len(g.calls)
	f.process(t.Context(), f.claimPush(t))
	require.Equal(t, events, f.count(t, countEvents))
	require.Len(t, f.remote.requests, requests)
	require.Len(t, g.calls, calls)
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM sandbox_apps WHERE tenant_id=$1 AND lease IS NULL AND next_check>now()"))
	g.onBuild = nil
	hold.Store(false)
	f.process(t.Context(), f.claimPush(t))
	require.Equal(t, key, f.status(t).Active)
	require.Equal(t, 2, f.lastEvent(t, key).Attempt)
}

func TestPGPushPrivatePlanDowngrade(t *testing.T) {
	for _, phase := range []string{"observation", "admission", "checkout", "promotion"} {
		t.Run(phase, func(t *testing.T) {
			f := newPushFixture(t)
			g := f.runtime()
			f.platform.Exec(t, "UPDATE everstack.organizations SET plan_tier='pro' WHERE id=$1", f.org)
			f.remote.private = true
			saved := f.enable(t)
			ctx := t.Context()
			tip := strings.Repeat("d", 40)
			downgrade := func() {
				f.platform.Exec(t, "UPDATE everstack.organizations SET plan_tier='free' WHERE id=$1", f.org)
			}
			switch phase {
			case "observation":
				downgrade()
				f.observe(t, tip)
				require.Zero(t, f.count(t, countRuns))
			case "admission":
				f.observe(t, tip)
				downgrade()
				require.NoError(t, f.admitNextPush(ctx, f.DB, f.tenant))
				require.Equal(t, 1, f.count(t, countHistory))
			case "checkout":
				f.admit(t, tip)
				downgrade()
				f.process(ctx, f.claimPush(t))
			case "promotion":
				f.admit(t, tip)
				j := f.claimPush(t)
				require.NoError(t, f.beginPushAttempt(ctx, &j))
				require.NoError(t, f.recordPhase(ctx, j, "start"))
				require.NoError(t, f.preparePushCheckout(ctx, &j))
				require.Empty(t, f.launch(ctx, &j, j.ID))
				// A freshly verified authenticated head cannot overrule a
				// downgrade that lands before the promotion transaction.
				head, err := f.candidateHead(ctx, j)
				require.NoError(t, err)
				head.Access = &github.RepositoryAccess{}
				downgrade()
				require.ErrorIs(t, f.promoteRelease(ctx, j, j.push.boot, head), pushPrivateDenied)
				require.NoError(t, f.finishPush(ctx, j, pushPrivateDenied))
			}
			if phase != "promotion" {
				require.Empty(t, g.fetched)
				require.False(t, f.remote.requests[len(f.remote.requests)-1].PrivateAllowed)
			}
			require.Equal(t, 1, f.count(t, countEvents+" AND reason='private_repo_denied'"))
			require.Equal(t, saved.Active, f.status(t).Active)
			require.Empty(t, f.status(t).Pending)
		})
	}
}

func TestPGPushRolloutWithdrawal(t *testing.T) {
	f := newPushFixture(t)
	g := f.runtime()
	saved := f.enable(t)
	ctx := t.Context()
	key := f.admit(t, strings.Repeat("b", 40))
	j := f.claimPush(t)
	require.NoError(t, f.beginPushAttempt(ctx, &j))
	require.NoError(t, f.recordPhase(ctx, j, "start"))
	require.NoError(t, f.preparePushCheckout(ctx, &j))
	require.Empty(t, f.launch(ctx, &j, j.ID))
	before := len(f.remote.requests)
	delete(f.Projects.Instances, f.tenant)
	err := f.promote(ctx, j, j.push.boot)
	require.ErrorIs(t, err, pushDisabled)
	require.Len(t, f.remote.requests, before)
	require.NoError(t, f.finishPush(ctx, j, reasonFor(err)))
	require.Equal(t, saved.Active, f.status(t).Active)
	require.Empty(t, f.status(t).Pending)
	require.False(t, g.units[f.id+"/evs-release-"+key+".service"])
	require.True(t, g.units[f.id+"/evs-release-"+saved.Active+".service"])
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM hosting_push_rules WHERE tenant_id=$1 AND enabled AND revision=1"))
}
