package usage

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/github"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/apps"
	"github.com/everstacklabs/everstack/internal/sandbox/previewurl"
	"github.com/stretchr/testify/require"
)

// Exercise the real serialized release spec, claim and guest callbacks.
// No commands, checkout, health check or remote runtime are involved.
type buildGuest struct {
	calls atomic.Uint64
}

func (*buildGuest) RequireSandboxBilling(string) error { return nil }
func (*buildGuest) ConcurrentSandboxLimit(string) int  { return 8 }
func (*buildGuest) ConcurrencyScope(context.Context, string) sandbox.TenantScope {
	return sandbox.SingleTenantScope("one")
}
func (*buildGuest) CheckoutAuthenticatedGitHubRelease(context.Context, string, string, string, string, string, *github.RepositoryAccess, func(string)) (string, error) {
	return "", errors.New("unexpected checkout")
}
func (*buildGuest) ReleaseOutputRedactor(context.Context, string, string) func(string) string {
	return func(s string) string { return s }
}
func (*buildGuest) ObserveExec(context.Context, string, string, sandbox.ExecRequest) (*sandbox.ExecResult, error) {
	return &sandbox.ExecResult{ExitCode: 1}, nil
}
func (g *buildGuest) ExecBySandboxID(ctx context.Context, id string, req sandbox.ExecRequest) (*sandbox.ExecResult, error) {
	if id == "web" && slices.Contains(req.Command, "usage-test-build") {
		g.calls.Add(1)
		// Ensure the measured duration includes at least one millisecond.
		select {
		case <-time.After(5 * time.Millisecond):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return &sandbox.ExecResult{ExitCode: 1}, nil
}

func TestPGReleaseControllerMeasuresActualInvocation(t *testing.T) {
	f := newFixture(t)
	f.machine(t, "one", "web", time.Now().Add(-time.Minute))
	f.exec(t, `UPDATE sandbox_instances SET desired_state='running' WHERE id='web'`)
	p, _ := f.place(t, "one", "web", "controller")
	g := &buildGuest{}
	s := &apps.Service{DB: f.db, Projects: f.store, Observers: []apps.ReleaseObserver{f.ledger}, Runtime: g,
		CanaryTenant: "one", Domain: previewurl.Config{BaseDomain: "preview.test", TLSEnabled: true}}
	owner := reader(t, "one", "owner")
	req := apps.Request{Public: true, Port: 3000, KeepRunning: true, Source: &apps.Source{Build: "usage-test-build", Start: "usage-test-start"}}
	_, err := s.Deploy(reader(t, "one", "member"), "one", "web", req)
	require.ErrorIs(t, err, projects.ErrForbidden)
	d, err := s.Deploy(owner, "one", "web", req)
	require.NoError(t, err)
	require.NotEmpty(t, d.Pending)
	require.Zero(t, f.count(t, `SELECT count(*) FROM hosting_usage_builds`))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Run(ctx)
	}()
	defer func() { cancel(); <-done }()
	require.Eventually(t, func() bool {
		var state string
		err := f.db.Get(&state, `SELECT state FROM sandbox_app_releases WHERE id=$1`, d.Pending)
		return err == nil && state == "failed"
	}, 10*time.Second, 50*time.Millisecond)
	require.EqualValues(t, 1, g.calls.Load())
	require.EqualValues(t, 1, f.count(t, `SELECT count(*) FROM hosting_usage_builds
		WHERE tenant_id='one' AND release_id=$1 AND project_id=$2 AND outcome='failed' AND verified_end`, d.Pending, p.ID))
	elapsed := f.count(t, `SELECT elapsed_ms FROM hosting_usage_builds WHERE tenant_id='one' AND release_id=$1`, d.Pending)
	require.GreaterOrEqual(t, elapsed, int64(1))
	for range 2 {
		won, err := f.ledger.Sweep(t.Context(), "one")
		require.NoError(t, err)
		require.True(t, won)
	}
	require.Equal(t, elapsed, f.total(t, "one", "build"))
	require.EqualValues(t, 1, g.calls.Load())
	require.Zero(t, f.count(t, `SELECT count(*) FROM billing_usage_records`))
}
