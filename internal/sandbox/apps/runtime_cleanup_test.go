package apps

import (
	"context"
	"errors"
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/stretchr/testify/require"
)

type cleanupGuest struct {
	*guest
	cancel   context.CancelFunc
	failStop bool
	stops    []sandbox.ReleaseTarget
}

func (g *cleanupGuest) ExecBySandboxID(ctx context.Context, id string, req sandbox.ExecRequest) (*sandbox.ExecResult, error) {
	result, err := g.guest.ExecBySandboxID(ctx, id, req)
	if req.Command[0] == "systemd-run" && g.cancel != nil {
		g.cancel()
		return nil, ctx.Err()
	}
	return result, err
}

func (g *cleanupGuest) InstallReleaseEnvironment(ctx context.Context, t sandbox.ReleaseTarget, env []byte) error {
	if len(env) == 0 {
		g.stops = append(g.stops, t)
		if ctx.Err() != nil || g.failStop {
			return errors.New("runner unavailable")
		}
	}
	return g.guest.InstallReleaseEnvironment(ctx, t, env)
}

func TestPGCleanupAfterCancellationAndRunnerFailure(t *testing.T) {
	for _, replaced := range []bool{false, true} {
		s, g := variableService(t)
		ctx := t.Context()
		worker, cancel := context.WithCancel(ctx)
		t.Cleanup(cancel)
		vm := &cleanupGuest{guest: g, cancel: cancel, failStop: true}
		s.Runtime, s.Transport = vm, vm
		req := deployment()
		req.Variables = &VariablePatch{Set: []VariableInput{variable("TOKEN", "private", true)}}
		d, err := s.Deploy(ctx, "t", "main", req)
		require.NoError(t, err)
		j, err := s.claim(ctx)
		require.NoError(t, err)
		require.NotEmpty(t, s.launch(worker, &j, j.ID))
		require.ErrorIs(t, worker.Err(), context.Canceled)
		require.Len(t, g.files, 1)
		require.Len(t, g.units, 1)
		require.Equal(t, []sandbox.ReleaseTarget{{SandboxID: "main", TenantID: "t", OwnerRunID: "backend-main", ReleaseID: d.Pending}}, vm.stops)
		require.NoError(t, s.finish(ctx, j, "canceled"))
		// Even if history has been pruned, a replacement worker can retry.
		pgscratch.MustExec(t, s.DB, `DELETE FROM sandbox_app_releases`, `UPDATE sandbox_app_runtime_units SET next_check=now() WHERE cleanup`)
		vm.failStop = false
		if replaced {
			pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET config='{"owner_run_id":"replacement"}' WHERE id='main'`)
		}
		progress, err := s.reapOneUnit(ctx, "", "")
		require.NoError(t, err)
		require.True(t, progress)
		progress, err = s.reapOneUnit(ctx, "", "")
		require.NoError(t, err)
		require.False(t, progress)
		if replaced {
			require.Len(t, vm.stops, 1, "never address a replacement machine")
		} else {
			require.Len(t, vm.stops, 2)
			require.Empty(t, g.files)
			require.Empty(t, g.units)
		}
	}
}

func TestPGCleanupNeverStopsAnAmbiguousPromotion(t *testing.T) {
	s, g := variableService(t)
	ctx := t.Context()
	vm := &cleanupGuest{guest: g}
	s.Runtime, s.Transport = vm, vm
	req := deployment()
	req.Variables = &VariablePatch{Set: []VariableInput{variable("TOKEN", "private", true)}}
	_, err := s.Deploy(ctx, "t", "main", req)
	require.NoError(t, err)
	j, err := s.claim(ctx)
	require.NoError(t, err)
	s.process(ctx, j)
	require.Len(t, g.units, 1)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	s.cancelUnit(canceled, j, j.ID)
	require.Empty(t, vm.stops)
	require.Len(t, g.files, 1)
	require.NoError(t, s.Unpublish(ctx, "t", "main"))
	require.Len(t, vm.stops, 1)
	require.Empty(t, g.files)
	require.Empty(t, g.units)
}
