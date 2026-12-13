package serve

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess/entryaccesstest"
	"github.com/everstacklabs/everstack/internal/lib/access"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox/appservices"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

func TestReleaseAccessOnFirstShadowRequest(t *testing.T) {
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "shadow")
	const user = "22222222-2222-2222-2222-222222222222"
	target := entryaccess.Target{OrganizationID: "11111111-1111-1111-1111-111111111111", InstanceID: "instance"}
	for _, role := range []string{"owner", "viewer"} {
		t.Run(role, func(t *testing.T) {
			raw, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer raw.Close()
			db := sqlx.NewDb(raw, "sqlmock")
			entryaccesstest.StartGateway(db, mock)
			mock.ExpectQuery("access_enforcement").WithArgs(target.OrganizationID).
				WillReturnRows(sqlmock.NewRows([]string{"mode"}).AddRow("shadow"))
			mock.ExpectBegin()
			mock.ExpectQuery("FROM everstack.organization_members").WithArgs(target.OrganizationID, user).
				WillReturnRows(sqlmock.NewRows([]string{"role"}).AddRow(role))
			if role == "viewer" {
				mock.ExpectQuery("SELECT to_regclass").WillReturnRows(sqlmock.NewRows([]string{"present"}).AddRow(false))
			}
			mock.ExpectCommit()

			ctx := contextkeys.WithTenantID(entryaccess.WithTarget(t.Context(), target), target.InstanceID)
			ctx = contextkeys.WithTenantAuthenticated(contextkeys.WithUserID(ctx, user))
			d := entryaccess.Decide(ctx, db, user, target, "gateway_cookie")
			require.False(t, d.Known)
			req := entryaccess.WithDecision(ctx, d)
			require.Equal(t, role == "owner", canManageAppVariables(req, target.InstanceID))
			require.True(t, appServicePermission(req, target.InstanceID, appservices.View))
			require.False(t, canManageAppVariables(req, "another"))
			require.False(t, canManageAppVariables(contextkeys.WithUserID(req, "another"), target.InstanceID))
			require.False(t, canManageAppVariables(contextkeys.WithAuthenticatedAPIKey(req, target.InstanceID, "key"), target.InstanceID))
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestAppServicePermission(t *testing.T) {
	raw := contextkeys.WithTenantID(t.Context(), "instance")
	ctx := contextkeys.WithTenantAuthenticated(contextkeys.WithUserID(raw, "user"))
	ctx = entryaccess.WithTarget(ctx, entryaccess.Target{OrganizationID: "org", InstanceID: "instance"})
	full := access.Set{"sandboxes.read": {}, "sandboxes.write": {}, "sandboxes.delete": {}}
	admin := entryaccess.Decision{UserID: "user", InstanceID: "instance", OrgID: "org", Role: "admin",
		Mode: entryaccess.Enforce, Known: true, Allowed: true, Perms: full}
	for _, tc := range []struct {
		name, role                   string
		perms                        access.Set
		view, use, provision, remove bool
	}{
		{"owner", "owner", full, true, true, true, true},
		{"admin", "admin", full, true, true, true, true},
		{"restricted admin", "admin", access.Set{"sandboxes.write": {}}, false, true, true, false},
		{"member", "member", full, true, true, false, false},
		{"restricted member", "member", access.Set{"sandboxes.delete": {}}, false, false, false, false},
		{"viewer", "viewer", access.Set{"sandboxes.read": {}}, true, false, false, false},
		{"no permissions", "owner", nil, false, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, mode := range []entryaccess.Mode{entryaccess.Shadow, entryaccess.Enforce} {
				d := admin
				d.Mode, d.Role, d.Perms = mode, tc.role, tc.perms
				c := entryaccess.WithDecision(ctx, d)
				require.Equal(t, tc.view, appServicePermission(c, "instance", appservices.View))
				require.Equal(t, tc.use, canManageAppVariables(c, "instance"))
				require.Equal(t, tc.provision, appServicePermission(c, "instance", appservices.Provision))
				require.Equal(t, tc.remove, appServicePermission(c, "instance", appservices.Remove))
				require.False(t, appServicePermission(c, "instance", "other"))
			}
		})
	}
	cloud := contextkeys.WithCloudUserID(contextkeys.WithTenantAuthenticated(raw), "user")
	require.True(t, canManageAppVariables(entryaccess.WithDecision(cloud, admin), "instance"))
	bound := entryaccess.WithDecision(ctx, admin)
	require.False(t, canManageAppVariables(bound, "other"))
	for name, c := range map[string]context.Context{
		"missing":            ctx,
		"unverified":         entryaccess.WithDecision(contextkeys.WithUserID(raw, "user"), admin),
		"API key":            contextkeys.WithAuthenticatedAPIKey(bound, "instance", "key"),
		"wrong user":         contextkeys.WithUserID(bound, "other"),
		"mixed users":        contextkeys.WithCloudUserID(bound, "other"),
		"wrong tenant":       contextkeys.WithTenantID(bound, "other"),
		"wrong target":       entryaccess.WithTarget(bound, entryaccess.Target{InstanceID: "other"}),
		"wrong organization": entryaccess.WithTarget(bound, entryaccess.Target{InstanceID: "instance", OrganizationID: "other"}),
	} {
		require.False(t, canManageAppVariables(c, "instance"), name)
	}
	for name, mutate := range map[string]func(*entryaccess.Decision){
		"off":          func(d *entryaccess.Decision) { d.Mode = entryaccess.Off },
		"unknown mode": func(d *entryaccess.Decision) { d.Mode = "unexpected" },
		"unknown":      func(d *entryaccess.Decision) { d.Mode = entryaccess.Shadow; d.Known = false },
		"unavailable":  func(d *entryaccess.Decision) { d.Unavailable = true },
		"refused":      func(d *entryaccess.Decision) { d.Allowed = false },
	} {
		d := admin
		mutate(&d)
		require.False(t, canManageAppVariables(entryaccess.WithDecision(ctx, d), "instance"), name)
	}
}

func TestAppServiceAdmission(t *testing.T) {
	var calls atomic.Int32
	reportErr := errors.New("billing unavailable")
	a := admissionFixture(t, func(ctx context.Context, tenant string) (bool, error) {
		switch calls.Add(1) {
		case 1:
			return true, nil
		case 2:
			return false, nil
		case 3:
			return true, reportErr
		default:
			return true, nil
		}
	})
	check := func(tenant string, want bool, wantErr error) {
		t.Helper()
		ok, err := a.check(t.Context(), tenant)
		require.ErrorIs(t, err, wantErr)
		require.Equal(t, want, ok)
	}
	check("", false, nil)
	check("other", false, nil)
	require.Zero(t, calls.Load())
	check(a.tenant, true, nil)
	check(a.tenant, true, nil)
	for _, change := range []struct{ deny, restore string }{
		{`UPDATE everstack.tenant_config SET status='paused'`, `UPDATE everstack.tenant_config SET status='active'`},
		{`UPDATE everstack.managed_instances SET status='stopped'`, `UPDATE everstack.managed_instances SET status='degraded'`},
		{`UPDATE everstack.managed_instances SET deleted_at=now()`, `UPDATE everstack.managed_instances SET deleted_at=NULL`},
		{`UPDATE everstack.managed_instances SET workspace_id=gen_random_uuid()`, `UPDATE everstack.managed_instances SET workspace_id=(SELECT workspace_id FROM everstack.tenant_config)`},
		{`UPDATE everstack.managed_instances SET organization_id=gen_random_uuid()`, `UPDATE everstack.managed_instances SET organization_id=(SELECT organization_id FROM everstack.tenant_config)`},
		{`INSERT INTO everstack.organization_suspensions SELECT organization_id,NULL FROM everstack.tenant_config`, `UPDATE everstack.organization_suspensions SET lifted_at=now()`},
		{`DELETE FROM everstack.managed_instances`, `INSERT INTO everstack.managed_instances SELECT instance_id,organization_id,workspace_id,'running',NULL FROM everstack.tenant_config`},
	} {
		pgscratch.MustExec(t, a.db, change.deny)
		check(a.tenant, false, nil)
		pgscratch.MustExec(t, a.db, change.restore)
		check(a.tenant, true, nil)
	}
	require.Equal(t, int32(1), calls.Load())
	a.until = time.Time{}
	check(a.tenant, false, nil)
	check(a.tenant, false, nil)
	require.Equal(t, int32(2), calls.Load())
	a.until = time.Time{}
	check(a.tenant, false, reportErr)
	check(a.tenant, true, nil)
	require.Equal(t, int32(4), calls.Load())
	pgscratch.MustExec(t, a.db, `DROP TABLE everstack.tenant_config`)
	ok, err := a.check(t.Context(), a.tenant)
	require.Error(t, err, "an unavailable platform is not an authoritative suspension")
	require.False(t, ok)
}

func TestAppServiceAdmissionCoalescesAndDoesNotBlockCancellation(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	a := admissionFixture(t, func(ctx context.Context, tenant string) (bool, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		select {
		case <-release:
			return true, nil
		case <-ctx.Done():
			return false, ctx.Err()
		}
	})
	type result struct {
		ok  bool
		err error
	}
	run := func(ctx context.Context) <-chan result {
		out := make(chan result, 1)
		go func() { ok, err := a.check(ctx, a.tenant); out <- result{ok, err} }()
		return out
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	first := run(ctx)
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("no billing refresh")
	}
	cancel()
	select {
	case res := <-first:
		require.False(t, res.ok)
		require.ErrorIs(t, res.err, context.Canceled)
	case <-time.After(time.Second):
		t.Fatal("canceled caller still waiting for billing")
	}
	short, stop := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer stop()
	res := <-run(short)
	require.False(t, res.ok)
	require.ErrorIs(t, res.err, context.DeadlineExceeded)
	next := run(t.Context())
	pgscratch.MustExec(t, a.db, `UPDATE everstack.tenant_config SET status='paused'`)
	close(release)
	res = <-next
	require.NoError(t, res.err)
	require.False(t, res.ok, "pause during refresh must win")
	pgscratch.MustExec(t, a.db, `UPDATE everstack.tenant_config SET status='active'`)
	ok, err := a.check(t.Context(), a.tenant)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, int32(1), calls.Load())
}
