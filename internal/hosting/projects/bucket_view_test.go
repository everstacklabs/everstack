package projects

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestProductionBucketViewAndGuards(t *testing.T) {
	s, p, in := groupingFixture(t)
	RegisterBucketGuard(&s.Guards)
	reader := overviewReader(t.Context(), "sandboxes.read", "storage.read")
	legacy, err := s.Place(reader, "one", p.ID, p.ProductionID, in)
	require.NoError(t, err)
	pgscratch.MustExec(t, s.DB, `
INSERT INTO hosting_bucket_fences (tenant_id) VALUES ('one');
INSERT INTO hosting_environments(id,tenant_id,project_id,slug,name,kind)
 SELECT 'stage','one',id,'staging','Staging','standing' FROM hosting_projects;
INSERT INTO hosting_product_placements(tenant_id,project_id,environment_id,component_id,slug,name,kind,
 resource_id,resource_created_at,placement_id)
 SELECT 'one',e.project_id,e.id,k,k,k,CASE WHEN k='hidden' THEN 'site' ELSE 'bucket' END,
 gen_random_uuid(),statement_timestamp(),gen_random_uuid()
 FROM hosting_environments e CROSS JOIN unnest(ARRAY['files','wrong','stale','hidden','stage']) k
 WHERE (k='stage')=(e.kind='standing');
INSERT INTO hosting_buckets (tenant_id,project_id,environment_id,id,created_at,cell_id,created_by,
 bytes,objects,reserved_bytes,reserved_objects)
 SELECT tenant_id,project_id,environment_id,resource_id,
 resource_created_at + CASE WHEN slug='stale' THEN interval '1 second' ELSE interval '0' END,
 CASE WHEN slug='wrong' THEN 'different' ELSE 'private' END,'actor',100,3,7,1
 FROM hosting_product_placements WHERE kind='bucket';
INSERT INTO hosting_bucket_objects (tenant_id,project_id,environment_id,bucket_id,id,logical_key,size_bytes,sha256,
 state,request_id,writer_id,membership_id,retry_at)
 SELECT tenant_id,project_id,environment_id,resource_id,gen_random_uuid(),'private-key',12,
 decode(repeat('00',32),'hex'),'deleting',gen_random_uuid(),'user','membership',now()
 FROM hosting_product_placements WHERE slug='files';
INSERT INTO hosting_activity(tenant_id,project_id,environment_id,placement_id,actor_id,action,component_id,component_name,resource_kind)
 SELECT tenant_id,project_id,environment_id,placement_id,'user','resource_added',component_id,'files','bucket'
 FROM hosting_product_placements CROSS JOIN generate_series(1,5) WHERE slug='files';
INSERT INTO hosting_activity(tenant_id,project_id,environment_id,placement_id,actor_id,action,component_id,component_name,resource_kind)
 SELECT tenant_id,project_id,environment_id,placement_id,'user','resource_added',component_id,name,'bucket'
 FROM hosting_product_placements CROSS JOIN generate_series(1,5) WHERE slug IN ('wrong','stale');`)

	old, err := s.Environment(reader, "one", p.Slug, "production")
	require.NoError(t, err)
	require.Len(t, old.Components, 1)
	require.Len(t, old.Activity, 1, "hidden activity must be filtered before limiting")
	require.Equal(t, legacy.ComponentID, old.Activity[0].ComponentID)
	raw, err := json.Marshal(old)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "bucket")
	require.NotContains(t, string(raw), "files")

	expanded, err := s.EnvironmentWithBuckets(reader, "one", p.Slug, "production", "private")
	require.NoError(t, err)
	require.Len(t, expanded.Components, 2)
	require.Len(t, expanded.Activity, 5)
	for _, event := range expanded.Activity {
		require.Equal(t, "files", event.ComponentID)
	}
	require.Equal(t, old.Components[0], expanded.Components[1])
	c := expanded.Components[0]
	require.Equal(t, "files", c.ID)
	require.Equal(t, "bucket", c.Kind)
	require.Equal(t, "placed", c.Placement)
	require.Equal(t, "ready", c.State)
	require.NotEmpty(t, c.PlacementID)
	require.NotEmpty(t, c.BucketID)
	require.NotNil(t, c.Usage)
	require.NotZero(t, c.Usage.ObservedAt)
	require.Equal(t, BucketUsage{Bytes: 88, Objects: 2, ReservedBytes: 7, ReservedObjects: 1,
		PendingBytes: 12, PendingObjects: 1, ObservedAt: c.Usage.ObservedAt}, *c.Usage)
	raw, err = json.Marshal(expanded)
	require.NoError(t, err)
	for _, hidden := range []string{"private-key", "wrong", "hidden", "stage", "stale"} {
		require.NotContains(t, string(raw), hidden)
	}
	page, err := s.DirectoryWithBuckets(reader, "one", "", "private")
	require.NoError(t, err)
	require.Len(t, page.Services, 2)
	require.Equal(t, c.ID, page.Services[0].ComponentID)
	require.Equal(t, c.BucketID, page.Services[0].TargetID)
	original, err := s.Directory(reader, "one", "")
	require.NoError(t, err)
	require.Equal(t, original.Services, page.Services[1:])

	_, err = s.DirectoryWithBuckets(overviewReader(t.Context(), "sandboxes.read"), "one", "", "private")
	require.ErrorIs(t, err, ErrForbidden)
	_, err = s.EnvironmentWithBuckets(retention.WithPolicy(reader, true), "one", p.Slug, "production", "private")
	require.ErrorIs(t, err, ErrForbidden)
	_, err = s.EnvironmentWithBuckets(reader, "one", p.Slug, "staging", "private")
	require.ErrorIs(t, err, ErrNotFound)
	_, err = s.EnvironmentWithBuckets(reader, "two", p.Slug, "production", "private")
	require.ErrorIs(t, err, ErrForbidden)
	// Generic removal cannot bypass the dedicated delete, even when bucket
	// admission is disabled and the request has no bucket-aware projection.
	removal := Removal{Revision: legacy.Revision}
	for _, id := range []string{"stage", "stale", "unknown", "hidden"} {
		_, err = s.Remove(t.Context(), "one", p.ID, p.ProductionID, id, removal)
		require.ErrorIs(t, err, ErrNotFound, id)
	}
	_, err = s.Remove(t.Context(), "one", p.ID, p.ProductionID, c.ID, removal)
	var conflict *Conflict
	require.ErrorAs(t, err, &conflict)
	require.Equal(t, "bucket_present", conflict.Code)
	require.Equal(t, err, s.Delete(t.Context(), "one", p.ID, removal))
	_, err = s.Remove(t.Context(), "one", p.ID, p.ProductionID, legacy.ComponentID, removal)
	require.NoError(t, err)
}

func TestComponentUnionClaims(t *testing.T) {
	s, p, in := groupingFixture(t)
	ctx := t.Context()
	other, err := s.Create(ctx, "one", "owner", "alternate", "Alternate")
	require.NoError(t, err)
	pgscratch.MustExec(t, s.DB, `
INSERT INTO hosting_product_placements(tenant_id,project_id,environment_id,component_id,slug,name,kind,resource_id,resource_created_at,placement_id)
 SELECT e.tenant_id,e.project_id,e.id,'prod-'||n,'file-'||lpad(n::text,3,'0'),'Files','bucket',gen_random_uuid(),now(),gen_random_uuid()
 FROM hosting_environments e JOIN hosting_projects p ON p.id=e.project_id CROSS JOIN generate_series(1,199) n WHERE p.slug='sample';
INSERT INTO sandbox_app_services(id,tenant_id,name,kind,credential) VALUES('pg','one','pg','postgres','sealed');
INSERT INTO hosting_components(id,tenant_id,project_id,kind,slug,name)
 SELECT 'restored','one',id,'sandbox','restored','Restored' FROM hosting_projects WHERE slug='alternate';`)
	scope := ComponentScope{"one", p.ID, p.ProductionID}
	tx := s.DB.MustBegin()
	defer tx.Rollback()
	require.NoError(t, LockGroupingTx(ctx, tx, "one"))
	rows, err := ComponentsTx(ctx, tx, scope)
	require.NoError(t, err)
	require.Len(t, rows, 199)
	require.Equal(t, "file-001", rows[0].Slug)
	all, err := ComponentsTx(ctx, tx, ComponentScope{Tenant: "one"})
	require.NoError(t, err)
	require.Len(t, all, 200)
	missing, err := ComponentsTx(ctx, tx, ComponentScope{"one", p.ID, other.ProductionID})
	require.NoError(t, err)
	require.Empty(t, missing)
	for _, id := range []string{"prod-1", "restored"} {
		require.ErrorIs(t, ClaimComponentTx(ctx, tx, scope, "valid", id), ErrConflict)
	}
	require.ErrorIs(t, ClaimComponentTx(ctx, tx, scope, "file-001", uuid.NewString()), ErrConflict)
	require.ErrorIs(t, ClaimComponentTx(ctx, tx, ComponentScope{"one", other.ID, p.ProductionID}, "file-001", "new"), ErrNotFound)
	require.NoError(t, ClaimComponentTx(ctx, tx, ComponentScope{"one", other.ID, other.ProductionID}, "file-001", "new"))
	require.NoError(t, tx.Rollback())
	in.Slug = "file-001"
	_, err = s.Place(ctx, "one", p.ID, p.ProductionID, in)
	require.ErrorIs(t, err, ErrConflict)
	in.Slug = "machine"
	// A database and a machine competing for the 200th slot cannot both
	// win. The second request observes the prior committed definition.
	edits := make(chan error, 2)
	place := func(edit Placement) error {
		tx, err := BeginReservationTx(ctx, s.DB)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err = LockGroupingTx(ctx, tx, "one"); err != nil {
			return err
		}
		var revision int64
		if err = tx.Get(&revision, "SELECT revision FROM hosting_projects WHERE tenant_id='one' AND id=$1", p.ID); err != nil {
			return err
		}
		project, err := s.EditTx(ctx, tx, "one", p.ID, revision)
		if err != nil {
			return err
		}
		if _, err = s.PlaceTx(ctx, tx, "one", &project, p.ProductionID, edit); err != nil {
			return err
		}
		return tx.Commit()
	}
	for _, edit := range []Placement{in, {Name: "Data", Slug: "database", ServiceID: "pg"}} {
		go func() { edits <- place(edit) }()
	}
	a, b := <-edits, <-edits
	require.True(t, a == nil && errors.Is(b, ErrLimit) || b == nil && errors.Is(a, ErrLimit), "%v / %v", a, b)
	tx = s.DB.MustBegin()
	defer tx.Rollback()
	require.NoError(t, LockGroupingTx(ctx, tx, "one"))
	require.ErrorIs(t, ClaimComponentTx(ctx, tx, scope, "last", uuid.NewString()), ErrLimit)
}
