package serve

import (
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox/volstore"
	"github.com/stretchr/testify/require"
)

func TestProductionPoolPlacement(t *testing.T) {
	h := hostingFixture(t)
	h.productionPool(t)
	db := h.store.DB
	pgscratch.MustExec(t, db, `DELETE FROM hosting_placements WHERE sandbox_id='one-main';
 DELETE FROM sandbox_crons; DELETE FROM sandbox_webhooks;
 UPDATE sandbox_app_targets SET wanted=false WHERE sandbox_id='one-peer';
 INSERT INTO sandbox_volumes(id,tenant_id,name) VALUES ('disk','one','Disk')`)
	ctx := hostingCallers[0].context(t.Context(), "one")
	p, err := h.store.Create(ctx, "one", "user", "target", "Target")
	require.NoError(t, err)
	path := projectRoot + "/" + p.ID + "/environments/" + p.ProductionID + "/placements"
	place := func(want int) string {
		t.Helper()
		return h.call(t, ctx, "POST", path, `{"revision":1,"sandbox_id":"one-main","slug":"web","name":"Web"}`, want)
	}
	const volume = "Production apps can't use volumes yet. Unmount the volume first."
	pgscratch.MustExec(t, db, `INSERT INTO sandbox_volume_mounts(tenant_id,volume_id,sandbox_id,mount_path,read_only) VALUES ('one','disk','one-peer','/data',true)`)
	require.Contains(t, place(409), volume)
	pgscratch.MustExec(t, db, `DELETE FROM sandbox_volume_mounts; UPDATE sandbox_instances SET config='{"storage_mounts":[{"type":"everstack-volume","bucket":"disk"}]}' WHERE id='one-main'`)
	require.Contains(t, place(409), volume)
	pgscratch.MustExec(t, db, `UPDATE sandbox_instances SET config='{}' WHERE id='one-main'`)
	_, err = db.Exec(`UPDATE sandbox_instances SET config=jsonb_build_object('env_vars',jsonb_build_object(
 'SANDBOX_MOUNTS_JSON',jsonb_build_array(jsonb_build_object('Type','r2','Bucket',$1::text,'SubPath','volumes/disk','secret_access_key','DO_NOT_RETURN'))::text))
 WHERE id='one-peer'`, volstore.BucketName("one"))
	require.NoError(t, err)
	require.Contains(t, place(409), volume)
	// A mount belonging to the former incarnation of a peer is irrelevant.
	pgscratch.MustExec(t, db, `UPDATE sandbox_apps SET port=3000 WHERE sandbox_id='one-main';
 UPDATE sandbox_instances SET workspace_incarnation='replaced',config='{"storage_mounts":[{"type":"everstack-volume","bucket":"disk"}]}' WHERE id='one-peer';
 UPDATE sandbox_instances SET config='{"storage_mounts":[{"type":"s3","bucket":"external"}],"env_vars":{"SANDBOX_MOUNTS_JSON":"invalid"}}' WHERE id='one-main'`)
	require.Contains(t, place(200), `"revision":2`)
}

func TestProductionDeploymentMountedPeer(t *testing.T) {
	h := hostingFixture(t)
	h.place(t, "one", h.create(t, "one"))
	owner := hostingCallers[0].context(t.Context(), "one")
	pgscratch.MustExec(t, h.store.DB, `UPDATE sandbox_instances SET config=config||'{"storage_mounts":[{"type":"everstack-volume","bucket":"disk"}]}' WHERE id='one-peer'`)
	body := `{"public":true,"port":3000,"keep_running":true,"source":{"repo":"sample/app","start":"run","pool":["one-peer"]}}`
	require.Contains(t, h.call(t, owner, "POST", hostingApp, body, 409), "Production apps can't use volumes yet.")
	h.apps.Projects = nil
	h.call(t, owner, "POST", hostingApp, body, 200)
}
