package apps

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"os"
	"sync"
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/stretchr/testify/require"
)

const previewMigration = "../../database/migrations/sql/postgres/sandbox_app_previews_20261216011202/"

type captureFunc func(context.Context, string, string, func(context.Context) (net.Conn, error)) ([]byte, []byte, error)

func (f captureFunc) CapturePreview(ctx context.Context, origin, health string, dial func(context.Context) (net.Conn, error)) ([]byte, []byte, error) {
	return f(ctx, origin, health, dial)
}

func previewService(t *testing.T) *Service {
	t.Helper()
	s, _ := setup(t)
	enableProjects(t, s)
	for _, tenant := range []string{"x", "z", "instance"} {
		s.Projects.Instances[tenant] = struct{}{}
	}
	b, err := os.ReadFile(previewMigration + "up.sql")
	require.NoError(t, err)
	pgscratch.MustExec(t, s.DB, string(b))
	s.Previews = captureFunc(func(context.Context, string, string, func(context.Context) (net.Conn, error)) ([]byte, []byte, error) {
		t.Fatal("capture ran synchronously")
		return nil, nil, nil
	})
	return s
}

func publishPort(t *testing.T, s *Service, tenant, id string) Deployment {
	t.Helper()
	d, err := s.Deploy(t.Context(), tenant, id, Request{Public: true, Port: 3000, HealthPath: "/ready"})
	require.NoError(t, err)
	require.Equal(t, ReleaseLive, d.State)
	require.NotEmpty(t, d.Active)
	return d
}

func previewCount(t *testing.T, s *Service, query string, want int) {
	t.Helper()
	var n int
	require.NoError(t, s.DB.Get(&n, "SELECT count(*) FROM sandbox_app_previews "+query))
	require.Equal(t, want, n)
}

func TestPGPreviewReleaseAndMigration(t *testing.T) {
	s := previewService(t)
	ctx := t.Context()
	_, err := s.Deploy(ctx, "t", "main", deployment())
	require.NoError(t, err)
	_, err = s.claimPreview(ctx)
	require.ErrorIs(t, err, sql.ErrNoRows)
	d := cycle(t, s)
	require.Equal(t, ReleaseLive, d.State)
	previewCount(t, s, "", 0)
	// A fresh controller with no in-memory history still picks up the release.
	restart := *s
	restart.Previews = nil
	_, err = restart.claimPreview(ctx)
	require.ErrorIs(t, err, sql.ErrNoRows)
	previewCount(t, s, "", 0)
	restart.Previews = captureFunc(func(ctx context.Context, origin, health string, dial func(context.Context) (net.Conn, error)) ([]byte, []byte, error) {
		require.Equal(t, d.URL, origin)
		require.Equal(t, "/ready", health)
		c, err := dial(ctx)
		require.NoError(t, err)
		c.Close()
		return []byte("shot"), []byte("icon"), nil
	})
	restart.CanaryTenant = "x"
	_, err = restart.claimPreview(ctx)
	require.ErrorIs(t, err, sql.ErrNoRows)
	restart.CanaryTenant = "t"
	pgscratch.MustExec(t, s.DB, "UPDATE sandbox_app_targets SET ready_until=NULL")
	_, err = restart.claimPreview(ctx)
	require.ErrorIs(t, err, sql.ErrNoRows)
	pgscratch.MustExec(t, s.DB, "UPDATE sandbox_app_targets SET ready_until=now()+interval '60 seconds'")
	j, err := restart.claimPreview(ctx)
	require.NoError(t, err)
	require.Equal(t, d.Active, j.release)
	a, b, err := restart.capturePreview(ctx, j)
	require.NoError(t, err)
	require.NoError(t, restart.finishPreview(ctx, j, a, b))
	previewCount(t, s, "WHERE screenshot='shot' AND icon='icon'", 1)
	_, err = s.claimPreview(ctx)
	require.ErrorIs(t, err, sql.ErrNoRows)
	down, err := os.ReadFile(previewMigration + "down.sql")
	require.NoError(t, err)
	pgscratch.MustExec(t, s.DB, string(down))
	var removed bool
	require.NoError(t, s.DB.Get(&removed, `SELECT to_regclass('sandbox_app_previews') IS NULL AND
        to_regclass('sandbox_app_preview_leases') IS NULL AND to_regprocedure('discard_sandbox_app_previews()') IS NULL`))
	require.True(t, removed)
	// Neither release path depends on the preview migration or renderer.
	again, err := s.Status(ctx, "t", "main")
	require.NoError(t, err)
	require.Equal(t, d.Active, again.Active)
	require.NoError(t, s.Unpublish(ctx, "t", "main"))
	publishPort(t, s, "t", "main")
}

func TestPGPreviewReplicaAdmissionAndFencing(t *testing.T) {
	s := previewService(t)
	ctx := t.Context()
	pgscratch.MustExec(t, s.DB, "UPDATE sandbox_instances SET instance_id='instance' WHERE tenant_id='t'")
	d := publishPort(t, s, "instance", "main")
	publishPort(t, s, "instance", "replica")
	var wg sync.WaitGroup
	jobs := make(chan previewJob, 12)
	for range cap(jobs) {
		wg.Go(func() {
			replica := *s
			j, err := replica.claimPreview(ctx)
			if err == nil {
				jobs <- j
			} else if !errors.Is(err, sql.ErrNoRows) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	require.Len(t, jobs, 1)
	first := <-jobs
	require.Equal(t, "instance", first.tenant)
	require.Equal(t, d.Active, first.release)
	publishPort(t, s, "x", "other")
	second, err := s.claimPreview(ctx)
	require.NoError(t, err)
	require.Equal(t, "x", second.tenant)
	pgscratch.MustExec(t, s.DB, `INSERT INTO sandbox_instances(id,session_id,tenant_id,backend,image)
        VALUES('third','third','z','firecracker-agent','image')`)
	publishPort(t, s, "z", "third")
	_, err = s.claimPreview(ctx)
	require.ErrorIs(t, err, sql.ErrNoRows)
	require.NoError(t, s.finishPreview(ctx, second, []byte("ok"), nil))
	third, err := s.claimPreview(ctx)
	require.NoError(t, err)
	require.Equal(t, "z", third.tenant)
	// Simulate a crash. The old lease cannot write or free the new slot.
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_app_preview_leases SET expires_at=now() WHERE tenant_id='instance'`,
		`UPDATE sandbox_app_previews SET retry_at=now()-interval '1 hour' WHERE tenant_id='instance'`)
	retry, err := s.claimPreview(ctx)
	require.NoError(t, err)
	require.Equal(t, first.release, retry.release)
	require.NotEqual(t, first.lease, retry.lease)
	require.NoError(t, s.finishPreview(ctx, first, []byte("late"), nil))
	previewCount(t, s, "WHERE screenshot='late'", 0)
	_, err = s.claimPreview(ctx)
	require.ErrorIs(t, err, sql.ErrNoRows)
	require.NoError(t, s.finishPreview(ctx, retry, []byte("fresh"), nil))
	previewCount(t, s, "WHERE screenshot='fresh' AND attempts=2 AND icon IS NULL", 1)
}

func TestPGPreviewLeastRecentlyAdmittedTenant(t *testing.T) {
	s := previewService(t)
	ctx := t.Context()
	pgscratch.MustExec(t, s.DB, `INSERT INTO sandbox_instances(id,session_id,tenant_id,backend,image)
 VALUES('x2','x2','x','firecracker-agent','image'),('z1','z1','z','firecracker-agent','image'),
 ('z2','z2','z','firecracker-agent','image')`)
	for _, app := range [][2]string{{"t", "main"}, {"t", "replica"}, {"x", "other"}, {"x", "x2"}, {"z", "z1"}, {"z", "z2"}} {
		publishPort(t, s, app[0], app[1])
	}
	claim := func(want string) previewJob {
		t.Helper()
		replica := *s
		j, err := replica.claimPreview(ctx)
		require.NoError(t, err)
		require.Equal(t, want, j.tenant)
		return j
	}
	// The oldest releases all belong to t and x. Even a failed attempt
	// counts as occupying a slot when z is still waiting for its first.
	a, b := claim("t"), claim("x")
	require.NoError(t, s.finishPreview(ctx, a, nil, nil))
	c := claim("z")
	require.NoError(t, s.finishPreview(ctx, b, []byte("x"), nil))
	d := claim("t")
	require.Equal(t, "replica", d.machine)
	require.NoError(t, s.finishPreview(ctx, c, []byte("z"), nil))
	require.NoError(t, s.finishPreview(ctx, d, []byte("t"), nil))
	claim("x")
	claim("z")
}

func TestPGPreviewRepublishingKeepsTheTurn(t *testing.T) {
	s := previewService(t)
	ctx := t.Context()
	pgscratch.MustExec(t, s.DB, `INSERT INTO sandbox_instances(id,session_id,tenant_id,backend,image)
 VALUES('z1','z1','z','firecracker-agent','image')`)
	apps := map[string]string{"t": "main", "x": "other", "z": "z1"}
	for tenant, id := range apps {
		publishPort(t, s, tenant, id)
	}
	// Everyone has had a turn, z first. Nobody has a picture yet.
	claim := func() previewJob {
		t.Helper()
		j, err := s.claimPreview(ctx)
		require.NoError(t, err)
		require.NoError(t, s.finishPreview(ctx, j, nil, nil))
		return j
	}
	for range apps {
		claim()
	}
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_app_preview_turns SET claimed_at=now()-interval '1 hour' WHERE tenant_id='z'`,
		`UPDATE sandbox_app_previews SET retry_at=now()`)
	// Unpublishing deletes the attempts, not the memory of the last turn.
	for _, tenant := range []string{"t", "x"} {
		require.NoError(t, s.Unpublish(ctx, tenant, apps[tenant]))
		publishPort(t, s, tenant, apps[tenant])
	}
	require.Equal(t, "z", claim().tenant)
}

func TestPGPreviewPrunesPictureWhoseReplacementHasNone(t *testing.T) {
	s := previewService(t)
	ctx := t.Context()
	for _, app := range [][2]string{{"t", "main"}, {"x", "other"}} {
		publishPort(t, s, app[0], app[1])
		j, err := s.claimPreview(ctx)
		require.NoError(t, err)
		require.NoError(t, s.finishPreview(ctx, j, []byte(app[1]), nil))
	}
	pruneReplacedPreviews(ctx, s.DB)
	previewCount(t, s, "WHERE screenshot IS NOT NULL", 2)
	publishPort(t, s, "t", "main")
	j, err := s.claimPreview(ctx)
	require.NoError(t, err)
	require.NoError(t, s.finishPreview(ctx, j, nil, nil))
	previewCount(t, s, "WHERE screenshot='main'", 1)
	pruneReplacedPreviews(ctx, s.DB)
	previewCount(t, s, "WHERE screenshot='main'", 0)
	// The other app's picture and this release's attempt count both stay.
	previewCount(t, s, "WHERE screenshot='other'", 1)
	previewCount(t, s, "WHERE tenant_id='t' AND attempts=1", 1)
}

func TestPGPreviewRevocation(t *testing.T) {
	for name, change := range map[string]string{
		"unpublish":        "",
		"incarnation":      `UPDATE sandbox_instances SET workspace_incarnation='next' WHERE id='main'`,
		"destroyed":        `UPDATE sandbox_instances SET destroyed_at=now() WHERE id='main'`,
		"terminated":       `UPDATE sandbox_instances SET desired_state='terminated' WHERE id='main'`,
		"new owner":        `UPDATE sandbox_instances SET instance_id='changed' WHERE id='main'`,
		"machine deleted":  `DELETE FROM sandbox_instances WHERE id='main'`,
		"releases deleted": `DELETE FROM sandbox_app_releases`,
	} {
		t.Run(name, func(t *testing.T) {
			s := previewService(t)
			ctx := t.Context()
			publishPort(t, s, "t", "main")
			j, err := s.claimPreview(ctx)
			require.NoError(t, err)
			require.NoError(t, s.finishPreview(ctx, j, []byte("first"), []byte("icon")))
			publishPort(t, s, "t", "main")
			j, err = s.claimPreview(ctx)
			require.NoError(t, err)
			previewCount(t, s, "WHERE icon IS NOT NULL", 1)
			if change == "" {
				require.NoError(t, s.Unpublish(ctx, "t", "main"))
			} else {
				pgscratch.MustExec(t, s.DB, change)
			}
			previewCount(t, s, "", 0)
			_, err = s.dialPreview(ctx, j)
			require.ErrorIs(t, err, ErrChanged)
			require.NoError(t, s.finishPreview(ctx, j, []byte("late"), []byte("icon")))
			previewCount(t, s, "", 0)
			_, err = s.claimPreview(ctx)
			require.ErrorIs(t, err, sql.ErrNoRows)
		})
	}
}

func TestPGPreviewReplacementPrunesOnlyAfterStorageAndRecapturesRollback(t *testing.T) {
	s := previewService(t)
	ctx := t.Context()
	store := func(release, description string) {
		t.Helper()
		j, err := s.claimPreview(ctx)
		require.NoError(t, err)
		require.Equal(t, release, j.release)
		require.NoError(t, s.finishPreview(ctx, j, []byte(description), []byte("icon")))
	}
	// Another app in the same instance and another instance both survive.
	store(publishPort(t, s, "t", "replica").Active, "peer")
	store(publishPort(t, s, "x", "other").Active, "foreign")
	first := publishPort(t, s, "t", "main")
	store(first.Active, "first")
	next := publishPort(t, s, "t", "main")
	previewCount(t, s, "WHERE screenshot='first'", 1)
	require.Empty(t, s.PreviewImage(ctx, "t", "main", first.Active, false))
	store(next.Active, "second")
	previewCount(t, s, "WHERE screenshot='first'", 0)
	previewCount(t, s, "WHERE icon IS NOT NULL", 3)
	// Re-activate the exact previous pointer, including the same release ID.
	_, err := s.DB.Exec(`UPDATE sandbox_app_releases SET state=CASE WHEN id=$1 THEN 'live' ELSE 'retired' END
 WHERE id IN ($1,$2)`, first.Active, next.Active)
	require.NoError(t, err)
	_, err = s.DB.Exec(`UPDATE sandbox_apps SET port_release=$1 WHERE sandbox_id='main'`, first.Active)
	require.NoError(t, err)
	require.Empty(t, s.PreviewImage(ctx, "t", "main", first.Active, false))
	store(first.Active, "recaptured")
	previewCount(t, s, "WHERE screenshot='second'", 0)
	previewCount(t, s, "WHERE screenshot IN ('peer','foreign','recaptured')", 3)
}

func TestPGPreviewManagedRollback(t *testing.T) {
	s := previewService(t)
	ctx := t.Context()
	deploy := func(req Request, shot string) string {
		t.Helper()
		_, err := s.Deploy(ctx, "t", "main", req)
		require.NoError(t, err)
		live := cycle(t, s)
		require.Equal(t, ReleaseLive, live.State)
		j, err := s.claimPreview(ctx)
		require.NoError(t, err)
		require.Equal(t, live.Active, j.release)
		require.NoError(t, s.finishPreview(ctx, j, []byte(shot), nil))
		previewCount(t, s, "WHERE screenshot IS NOT NULL", 1)
		require.Equal(t, []byte(shot), s.PreviewImage(ctx, "t", "main", live.Active, false))
		return live.Active
	}
	first := deploy(deployment(), "old")
	second := deployment()
	second.Port++
	deploy(second, "new")
	rolled := deploy(Request{Public: true, Rollback: first, Port: 3002}, "fresh")
	require.NotEqual(t, first, rolled)
}

func TestPGPreviewReplacedAndFailed(t *testing.T) {
	s := previewService(t)
	ctx := t.Context()
	saved := publishPort(t, s, "t", "main")
	j, err := s.claimPreview(ctx)
	require.NoError(t, err)
	require.NoError(t, s.finishPreview(ctx, j, []byte("historical"), nil))
	publishPort(t, s, "t", "main")
	j, err = s.claimPreview(ctx)
	require.NoError(t, err)
	active := publishPort(t, s, "t", "main")
	_, err = s.claimPreview(ctx)
	require.ErrorIs(t, err, sql.ErrNoRows)
	require.NoError(t, s.finishPreview(ctx, j, []byte("late"), nil))
	previewCount(t, s, "WHERE screenshot='late'", 0)
	_, err = s.DB.Exec("DELETE FROM sandbox_app_releases WHERE id=$1", saved.Active)
	require.NoError(t, err)
	previewCount(t, s, "WHERE screenshot IS NOT NULL", 0)
	for attempt := 1; attempt <= 3; attempt++ {
		j, err = s.claimPreview(ctx)
		require.NoError(t, err)
		require.Equal(t, active.Active, j.release)
		require.NoError(t, s.finishPreview(ctx, j, nil, nil))
		_, err = s.claimPreview(ctx)
		require.ErrorIs(t, err, sql.ErrNoRows)
		pgscratch.MustExec(t, s.DB, "UPDATE sandbox_app_previews SET retry_at=now()")
	}
	_, err = s.claimPreview(ctx)
	require.ErrorIs(t, err, sql.ErrNoRows)
	current, err := s.Status(ctx, "t", "main")
	require.NoError(t, err)
	require.Equal(t, active.Active, current.Active)
	require.Equal(t, ReleaseLive, current.State)
}

func TestPGPreviewWorkersAndPrivacy(t *testing.T) {
	s := previewService(t)
	ctx := t.Context()
	_, err := s.Deploy(ctx, "t", "main", workerRequest())
	require.NoError(t, err)
	d := cycle(t, s)
	require.True(t, d.Worker)
	_, err = s.claimPreview(ctx)
	require.ErrorIs(t, err, sql.ErrNoRows)
	publishPort(t, s, "t", "replica")
	j, err := s.claimPreview(ctx)
	require.NoError(t, err)
	protected := retention.WithPolicy(ctx, true)
	_, _, err = s.capturePreview(protected, j)
	require.ErrorIs(t, err, ErrUnavailable)
	require.NoError(t, s.finishPreview(protected, j, []byte("forbidden"), nil))
	previewCount(t, s, "WHERE screenshot IS NOT NULL", 0)
}
