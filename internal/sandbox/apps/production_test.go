package apps

import (
	"context"
	"net"
	"os"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/lib/access"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/stretchr/testify/require"
)

func enableProjects(t *testing.T, s *Service) projects.Project {
	t.Helper()
	for _, migration := range []string{
		"sandbox_crons_webhooks_20260213000000",
		"sandbox_volumes_20260529030354",
		"tenant_volume_buckets_20260530173710",
		"hosting_projects_20261216010000",
		"hosting_overview_20261216081337",
	} {
		schema, err := os.ReadFile("../../database/migrations/sql/postgres/" + migration + "/up.sql")
		require.NoError(t, err)
		pgscratch.MustExec(t, s.DB, string(schema))
	}
	s.Projects = &projects.Store{Instances: projects.Instances{"t": {}}, DB: s.DB, Domain: s.Domain}
	p, err := s.Projects.Create(t.Context(), "t", "owner", "shop", "Shop")
	require.NoError(t, err)
	return p
}

func projectUser(ctx context.Context, role string) context.Context {
	ctx = contextkeys.WithTenantAuthenticated(contextkeys.WithUserID(contextkeys.WithTenantID(ctx, "t"), "user"))
	return entryaccess.WithDecision(ctx, entryaccess.Decision{InstanceID: "t", UserID: "user", Role: role, Allowed: true, Known: true,
		Mode: entryaccess.Enforce, Perms: access.Set{"sandboxes.read": {}, "sandboxes.write": {}, "sandboxes.delete": {}}})
}

func placeMachine(ctx context.Context, s *Service, p projects.Project, id string) error {
	_, err := s.Projects.Place(ctx, "t", p.ID, p.ProductionID, projects.Placement{Revision: p.Revision, Name: id, Slug: id, SandboxID: id})
	return err
}

func TestPGProductionReplicaPool(t *testing.T) {
	s, _ := setup(t)
	p := enableProjects(t, s)
	admin := projectUser(t.Context(), "admin")
	member := projectUser(t.Context(), "member")
	key := contextkeys.WithAuthenticatedAPIKey(admin, "t", "key")
	require.NoError(t, placeMachine(admin, s, p, "main"))
	req := deployment()
	req.Source.Pool = []string{"replica"}
	candidate, err := s.Deploy(admin, "t", "main", req)
	require.NoError(t, err)
	require.NotEmpty(t, candidate.Pending)
	for _, phase := range []string{"pending", "live"} {
		if phase == "live" {
			require.Equal(t, candidate.Pending, cycle(t, s).Active)
		}
		for _, ctx := range []context.Context{member, key, t.Context()} {
			for _, machine := range []string{"main", "replica"} {
				require.ErrorIs(t, s.Projects.CheckMachines(ctx, "t", []string{machine}, false), projects.ErrForbidden, phase, machine)
				_, err := s.Deploy(ctx, "t", machine, deployment())
				require.ErrorIs(t, err, projects.ErrForbidden, phase, machine)
				require.ErrorIs(t, s.Unpublish(ctx, "t", machine), projects.ErrForbidden, phase, machine)
			}
		}
	}
	require.NoError(t, s.Unpublish(admin, "t", "main"))
	req = deployment()
	req.Source.Pool = []string{"main"}
	_, err = s.Deploy(member, "t", "replica", req)
	require.ErrorIs(t, err, projects.ErrForbidden)
	_, err = s.Deploy(admin, "t", "replica", req)
	require.ErrorIs(t, err, projects.ErrBusy)
	var count int
	require.NoError(t, s.DB.Get(&count, `SELECT count(*) FROM sandbox_apps WHERE sandbox_id='replica'`))
	require.Zero(t, count)
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET workspace_incarnation='replacement' WHERE id='main'`)
	_, err = s.Deploy(member, "t", "main", deployment())
	require.NoError(t, err)
	require.NoError(t, s.Unpublish(member, "t", "main"))
}

type heldPort struct {
	*guest
	entered, resume chan struct{}
}

func (h heldPort) DialPort(ctx context.Context, id string, port int) (net.Conn, error) {
	close(h.entered)
	select {
	case <-h.resume:
		return h.guest.DialPort(ctx, id, port)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestPGPlacementDuringPortProbe(t *testing.T) {
	s, g := setup(t)
	p := enableProjects(t, s)
	ctx, cancel := context.WithTimeout(projectUser(t.Context(), "member"), 10*time.Second)
	defer cancel()
	h := heldPort{g, make(chan struct{}), make(chan struct{})}
	s.Dialer = h
	result := make(chan error, 1)
	go func() {
		_, err := s.Deploy(ctx, "t", "main", Request{Public: true, Port: 3000})
		result <- err
	}()
	select {
	case <-h.entered:
	case err := <-result:
		t.Fatalf("probe did not start: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	require.NoError(t, placeMachine(ctx, s, p, "main"))
	close(h.resume)
	require.ErrorIs(t, <-result, projects.ErrForbidden)
	d, err := s.Status(ctx, "t", "main")
	require.NoError(t, err)
	require.False(t, d.Published)
	require.Empty(t, d.History)
}

type placingDNS struct {
	records
	place func() error
}

func (d placingDNS) LookupCNAME(ctx context.Context, host string) (string, error) {
	if err := d.place(); err != nil {
		return "", err
	}
	return d.records.LookupCNAME(ctx, host)
}

func TestPGPlacementDuringDomainVerification(t *testing.T) {
	s, _ := setup(t)
	p := enableProjects(t, s)
	ctx := projectUser(t.Context(), "member")
	d, err := s.Deploy(ctx, "t", "main", Request{Public: true, Port: 3000})
	require.NoError(t, err)
	s.DNS = placingDNS{records{d.Label}, func() error { return placeMachine(ctx, s, p, "main") }}
	host := "example.com"
	_, err = s.Deploy(ctx, "t", "main", Request{Domain: &host})
	require.ErrorIs(t, err, projects.ErrForbidden)
	d, err = s.Status(ctx, "t", "main")
	require.NoError(t, err)
	require.Empty(t, d.Domain)
}

func TestPGPlacementAndSourceQueue(t *testing.T) {
	for _, id := range []string{"main", "replica"} {
		t.Run(id, func(t *testing.T) {
			s, _ := setup(t)
			p := enableProjects(t, s)
			ctx, cancel := context.WithTimeout(projectUser(t.Context(), "member"), 10*time.Second)
			defer cancel()
			block, err := s.DB.BeginTxx(ctx, nil)
			require.NoError(t, err)
			defer block.Rollback()
			// Pause after the grouping lock. Placement now refuses a busy machine immediately.
			_, err = block.ExecContext(ctx, `SELECT id FROM hosting_projects WHERE tenant_id='t' AND id=$1 FOR UPDATE`, p.ID)
			require.NoError(t, err)
			placed := make(chan error, 1)
			go func() { placed <- placeMachine(ctx, s, p, id) }()
			waitForLock(t, s, "ExclusiveLock", true)
			queued := make(chan error, 1)
			go func() {
				req := deployment()
				req.Source.Pool = []string{"replica"}
				_, err := s.Deploy(ctx, "t", "main", req)
				queued <- err
			}()
			waitForLock(t, s, "ShareLock", false)
			require.NoError(t, block.Rollback())
			require.NoError(t, <-placed)
			require.ErrorIs(t, <-queued, projects.ErrForbidden)
			var count int
			require.NoError(t, s.DB.Get(&count, `SELECT count(*) FROM sandbox_apps`))
			require.Zero(t, count)
		})
	}
}

func waitForLock(t *testing.T, s *Service, mode string, granted bool) {
	t.Helper()
	require.Eventually(t, func() bool {
		var found bool
		return s.DB.Get(&found, `SELECT EXISTS(
 SELECT 1 FROM pg_locks WHERE locktype='advisory' AND database=(SELECT oid FROM pg_database WHERE datname=current_database())
 AND mode=$1 AND granted=$2)`, mode, granted) == nil && found
	}, 4*time.Second, 10*time.Millisecond)
}

func TestPGPlacementWaitsForPendingRelease(t *testing.T) {
	s, _ := variableService(t)
	p := enableProjects(t, s)
	ctx, cancel := context.WithTimeout(projectUser(t.Context(), "member"), 10*time.Second)
	defer cancel()
	entered, resume := make(chan struct{}), make(chan struct{})
	s.AllowVariables = func(ctx context.Context, tenant string) bool {
		close(entered)
		select {
		case <-ctx.Done():
			return false
		case <-resume:
			return true
		}
	}
	queued := make(chan error, 1)
	go func() {
		req := deployment()
		req.Variables = &VariablePatch{Set: []VariableInput{variable("ENV", "value", false)}}
		_, err := s.Deploy(ctx, "t", "main", req)
		queued <- err
	}()
	select {
	case <-entered:
	case err := <-queued:
		t.Fatalf("queue did not start: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	placed := make(chan error, 1)
	go func() { placed <- placeMachine(ctx, s, p, "main") }()
	waitForLock(t, s, "ExclusiveLock", false)
	close(resume)
	require.NoError(t, <-queued)
	require.ErrorIs(t, <-placed, projects.ErrBusy)
	env, err := s.Projects.Environment(ctx, "t", "shop", "production")
	require.NoError(t, err)
	require.Empty(t, env.Components)
}

func TestPGProductionReplicaAfterFlagChange(t *testing.T) {
	s, _ := setup(t)
	p := enableProjects(t, s)
	admin := projectUser(t.Context(), "admin")
	member := projectUser(t.Context(), "member")
	require.NoError(t, placeMachine(admin, s, p, "replica"))
	// An operator can disable projects, allowing the old app routes to
	// recruit an already placed machine for an unplaced app.
	store := s.Projects
	s.Projects = nil
	req := deployment()
	req.Source.Pool = []string{"replica"}
	d, err := s.Deploy(member, "t", "main", req)
	require.NoError(t, err)
	s.Projects = store
	require.ErrorIs(t, store.CheckMachines(member, "t", []string{"main"}, false), projects.ErrForbidden)
	require.ErrorIs(t, s.Unpublish(member, "t", "main"), projects.ErrForbidden)
	require.Equal(t, d.Pending, cycle(t, s).Active)
	require.ErrorIs(t, store.CheckMachines(member, "t", []string{"main"}, false), projects.ErrForbidden)
	require.ErrorIs(t, s.Unpublish(member, "t", "main"), projects.ErrForbidden)
	require.NoError(t, s.Unpublish(admin, "t", "main"))
}
