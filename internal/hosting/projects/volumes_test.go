package projects

import (
	"context"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/stretchr/testify/require"
)

func TestVolumePlacementSerialization(t *testing.T) {
	store := newStore(t)
	ctx := t.Context()
	pgscratch.MustExec(t, store.DB, `INSERT INTO sandbox_instances(id,session_id,tenant_id,instance_id,backend,image,lifecycle_state,workspace_incarnation)
 SELECT id,'session-'||id,'backend','one','firecracker','image','running','inc-'||id FROM unnest(ARRAY['main','another']) id;
 INSERT INTO sandbox_apps(sandbox_id,tenant_id,incarnation,run_id,label,port,health_path,keep_running,published,revision)
 SELECT id,'one',workspace_incarnation,workspace_run_id,'app-'||md5(id),3000,'/',true,false,1 FROM sandbox_instances WHERE id='main';
 INSERT INTO sandbox_volumes(id,tenant_id,name) VALUES('data','one','Data');
 INSERT INTO sandbox_volume_mounts(tenant_id,volume_id,sandbox_id,mount_path) VALUES('one','data','main','/data')`)
	project, err := store.Create(ctx, "one", "user", "site", "Site")
	require.NoError(t, err)
	place := func(ctx context.Context) error {
		_, err := store.Place(ctx, "one", project.ID, project.ProductionID, Placement{Revision: 1, Name: "Site", Slug: "site", SandboxID: "main"})
		return err
	}
	// The delete fence protects this machine without blocking unrelated edits.
	release, err := store.LockVolumeDelete(ctx, "one", "data")
	require.NoError(t, err)
	defer release()
	limited, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	require.ErrorIs(t, place(limited), ErrBusy)
	_, err = store.Create(ctx, "one", "user", "other", "Other")
	require.NoError(t, err)
	release()
	tx, err := store.DB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	require.NoError(t, store.CheckVolumeMounts(ctx, tx, "one", "another", []string{"data"}))
	_, err = tx.ExecContext(ctx, `INSERT INTO sandbox_volume_mounts(tenant_id,volume_id,sandbox_id,mount_path) VALUES('one','data','another','/data')`)
	require.NoError(t, err)
	placed := make(chan error, 1)
	go func() { placed <- place(ctx) }()
	require.Eventually(t, func() bool {
		var waiting bool
		return store.DB.GetContext(ctx, &waiting, `SELECT EXISTS(SELECT 1 FROM pg_locks WHERE database=(SELECT oid FROM pg_database WHERE datname=current_database())
  AND locktype='advisory' AND NOT granted AND mode='ExclusiveLock')`) == nil && waiting
	}, 5*time.Second, 10*time.Millisecond)
	require.NoError(t, tx.Commit())
	require.ErrorIs(t, <-placed, ErrVolume)
	pgscratch.MustExec(t, store.DB, `DELETE FROM sandbox_volume_mounts`)
	require.NoError(t, place(ctx))
	require.ErrorIs(t, store.CheckVolumeMounts(ctx, nil, "one", "main", []string{"unrelated"}), ErrForbidden)
	// Placements created before this restriction still protect their volumes.
	pgscratch.MustExec(t, store.DB, `INSERT INTO sandbox_volume_mounts(tenant_id,volume_id,sandbox_id,mount_path) VALUES('one','data','main','/data')`)
	require.ErrorIs(t, store.CheckVolumeMounts(ctx, nil, "one", "another", []string{"data"}), ErrForbidden)
	_, err = store.LockVolumeDelete(ctx, "one", "data")
	require.ErrorIs(t, err, ErrForbidden)
	pgscratch.MustExec(t, store.DB, `UPDATE sandbox_instances SET workspace_incarnation='new' WHERE id='main'`)
	require.NoError(t, store.CheckVolumeMounts(ctx, nil, "one", "another", []string{"data"}))
}
