package apps

import (
	"context"
	"errors"
	"testing"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/everstacklabs/everstack/internal/retention/settings"
	"github.com/stretchr/testify/require"
)

func TestPGPreviewRetentionPolicyChangeAndOutage(t *testing.T) {
	s := previewService(t)
	ctx := t.Context()
	pgscratch.MustExec(t, s.DB,
		`CREATE SCHEMA IF NOT EXISTS everstack`,
		`CREATE TABLE everstack.managed_instances(id text,organization_id text,deleted_at timestamptz)`,
		`CREATE TABLE everstack.data_retention_policies(organization_id text,instance_id text,enabled boolean,version bigint)`,
		`INSERT INTO everstack.managed_instances VALUES('instance','org',NULL),('x','org',NULL)`,
		`UPDATE sandbox_instances SET instance_id='instance' WHERE tenant_id='t'`)
	policy := settings.NewStore(s.DB, s.DB, true)
	retention.SetResolver(policy.Resolve)
	t.Cleanup(func() { retention.SetResolver(nil) })
	save := func(tenant, machine string) Deployment {
		t.Helper()
		d := publishPort(t, s, tenant, machine)
		job, err := s.claimPreview(ctx)
		require.NoError(t, err)
		require.Equal(t, d.Active, job.release)
		require.NoError(t, s.finishPreview(ctx, job, []byte("picture"), []byte("icon")))
		return d
	}
	d := save("instance", "main")
	other := save("x", "other")
	require.Equal(t, []byte("icon"), s.PreviewImage(ctx, "instance", "main", d.Active, true))
	pgscratch.MustExec(t, s.DB, `ALTER TABLE everstack.data_retention_policies RENAME TO policy_offline`)
	require.Nil(t, s.PreviewStatus(ctx, "instance", "main", d))
	require.Empty(t, s.PreviewImage(ctx, "instance", "main", d.Active, false))
	sweepPreviewRetention(ctx, s.DB, policy.Resolve, previewCursor{})
	previewCount(t, s, "WHERE icon IS NOT NULL", 2)
	pgscratch.MustExec(t, s.DB,
		`ALTER TABLE everstack.policy_offline RENAME TO data_retention_policies`,
		`INSERT INTO everstack.data_retention_policies VALUES('org','instance',true,1)`)
	require.Empty(t, s.PreviewImage(ctx, "instance", "main", d.Active, true))
	sweepPreviewRetention(ctx, s.DB, policy.Resolve, previewCursor{})
	previewCount(t, s, "WHERE tenant_id='instance'", 0)
	require.Equal(t, []byte("picture"), s.PreviewImage(ctx, "x", "other", other.Active, false))
	// Turning the pool off must not strand previously stored content.
	s.Previews = nil
	pgscratch.MustExec(t, s.DB, `INSERT INTO everstack.data_retention_policies VALUES('org','',true,1)`)
	sweepPreviewRetention(ctx, s.DB, policy.Resolve, previewCursor{})
	previewCount(t, s, "", 0)
}

func TestPGPreviewRetentionBoundAndProgress(t *testing.T) {
	s := previewService(t)
	ctx := t.Context()
	publishPort(t, s, "t", "main")
	publishPort(t, s, "x", "other")
	_, err := s.DB.Exec(`WITH releases AS (
        INSERT INTO sandbox_app_releases (id,app_label,spec,state)
        SELECT a.label||n,a.label,'{}','retired' FROM sandbox_apps a,generate_series(1,$1) n
        RETURNING id,app_label)
        INSERT INTO sandbox_app_previews (tenant_id,sandbox_id,incarnation,release_id,attempts,retry_at,screenshot,icon)
        SELECT a.tenant_id,a.sandbox_id,a.incarnation,r.id,1,now(),'pixels','icon'
        FROM releases r JOIN sandbox_apps a ON a.label=r.app_label`, previewRetentionBatch+1)
	require.NoError(t, err)
	calls := 0
	resolve := func(ctx context.Context) (bool, error) {
		calls++
		if contextkeys.ExtractTenantID(ctx) == "t" {
			return true, errors.New("unresolved")
		}
		return true, nil
	}
	after := sweepPreviewRetention(ctx, s.DB, resolve, previewCursor{})
	require.Equal(t, 1, calls)
	previewCount(t, s, "", 2*(previewRetentionBatch+1))
	after = sweepPreviewRetention(ctx, s.DB, resolve, after)
	previewCount(t, s, "WHERE tenant_id='x'", 2)
	after = sweepPreviewRetention(ctx, s.DB, resolve, after)
	previewCount(t, s, "WHERE tenant_id='x'", 0)
	require.Empty(t, sweepPreviewRetention(ctx, s.DB, resolve, after))
	previewCount(t, s, "WHERE tenant_id='t'", previewRetentionBatch+1)
	sweepPreviewRetention(ctx, s.DB, func(context.Context) (bool, error) { return true, nil }, previewCursor{})
	previewCount(t, s, "", 1)
}
