package buckets

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"testing"

	"github.com/everstacklabs/everstack/internal/database/migrations/migratedpg"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

func TestDashboardOrigin(t *testing.T) {
	require.True(t, managedOrigin("https://host.example.invalid"))
	for _, v := range []string{"", "http://host.example", "https://host.example:0", "https://*.example", "https://x@host.example",
		"https://host.example?", "https://host.example#", "https://host.example/%2f", "https://host.example/path", "https://host..example"} {
		require.False(t, managedOrigin(v), v)
	}
}

func TestGatewayMigration(t *testing.T) {
	f := fixtureForDB(t, migratedpg.New(t, "hosting_buckets_migrated"))
	ctx, p := f.setup(t, "one")
	file := f.put(t, ctx, p, "sample", "bytes")
	f.equalUsage(t, p, [4]int64{5, 1, 0, 0})
	pending, err := f.Delete(ctx, p, file.ID, file.ID)
	require.NoError(t, err)
	require.False(t, pending)
	f.equalUsage(t, p, [4]int64{})
}

func TestPlacementMigration(t *testing.T) {
	db := fixtureDB(t)
	p := project(t, db, "one")
	db.MustExec(`INSERT INTO object_storage_usage (tenant_id,total_bytes,object_count) VALUES ($1,19,3)`, p.Tenant)
	up, down := migration(t, migrationName, "up"), migration(t, migrationName, "down")
	pgscratch.MustExec(t, db, up)
	db.MustExec(`INSERT INTO hosting_product_placements
 (tenant_id,project_id,environment_id,component_id,slug,name,kind,resource_id,resource_created_at,placement_id)
 SELECT $1,$2,$3,gen_random_uuid()::text,kind,'Product',kind,$4,now(),gen_random_uuid()
 FROM unnest(ARRAY['site','function','agent','bucket']) kind`, p.Tenant, p.Project, p.Environment, uuid.NewString())
	_, err := db.Exec(down)
	require.ErrorContains(t, err, "refusing to drop")
	db.MustExec(`DELETE FROM hosting_product_placements WHERE tenant_id=$1`, p.Tenant)
	db.MustExec(`INSERT INTO hosting_bucket_usage (tenant_id,reserved_objects) VALUES ($1,1)`, p.Tenant)
	_, err = db.Exec(down)
	require.ErrorContains(t, err, "refusing to drop")
	db.MustExec(`UPDATE hosting_bucket_usage SET reserved_objects=0 WHERE tenant_id=$1`, p.Tenant)
	pgscratch.MustExec(t, db, down, up)
	var total int
	require.NoError(t, db.Get(&total, `SELECT total_bytes FROM object_storage_usage WHERE tenant_id=$1`, p.Tenant))
	require.Equal(t, 19, total)
	require.NoError(t, db.Get(&total, `SELECT count(*) FROM hosting_environments WHERE tenant_id=$1 AND id=$2`, p.Tenant, p.Environment))
	require.Equal(t, 1, total)
}

func TestFileLifecycle(t *testing.T) {
	f := newFixture(t)
	ctx, p := f.setup(t, "one")
	require.Empty(t, f.blob.calls)
	in := input("receipts/東京.pdf", "secret!")
	out, err := f.Put(ctx, p, in)
	require.NoError(t, err)
	require.False(t, out.Pending)
	require.False(t, out.Replay)
	require.Equal(t, in.Key, out.File.Key)
	require.Equal(t, in.SHA256, out.File.SHA256)
	h := sha256.Sum256([]byte(p.Tenant))
	key := "hosting-buckets/v1/" + hex.EncodeToString(h[:]) + "/" + p.Project + "/" + p.Environment + "/" + p.Bucket + "/" + out.File.ID
	require.Equal(t, []call{{"put", privateBucket, key}, {"get", privateBucket, key}}, f.blob.calls)
	want := [4]int64{7, 1, 0, 0}
	f.equalUsage(t, p, want)
	again, err := f.Put(ctx, p, in)
	require.NoError(t, err)
	require.True(t, again.Replay)
	require.Equal(t, out.File, again.File)
	other := input(in.Key, "different")
	other.RequestID = in.RequestID
	_, err = f.Put(ctx, p, other)
	require.ErrorIs(t, err, ErrConflict)
	_, err = f.Put(ctx, p, input(in.Key, "different"))
	require.ErrorIs(t, err, ErrConflict)
	page, err := f.List(ctx, p, ListOptions{})
	require.NoError(t, err)
	require.Equal(t, []File{out.File}, page.Files)
	require.Len(t, f.blob.calls, 2)
	b, err := f.Get(ctx, p)
	require.NoError(t, err)
	require.Equal(t, "Photos", b.Name)
	require.EqualValues(t, 1, b.Usage.Objects)
	require.EqualValues(t, 7, b.Usage.Bytes)
	public, err := json.Marshal(b)
	require.NoError(t, err)
	for _, secret := range []string{cellName, privateBucket, in.Key, "secret!", p.Actor, p.Membership} {
		require.NotContains(t, string(public), secret)
	}
	var buf bytes.Buffer
	err = f.Download(ctx, p, out.File.ID, func(file File) (io.Writer, error) {
		require.Equal(t, out.File, file)
		return &buf, nil
	})
	require.NoError(t, err)
	require.Equal(t, "secret!", buf.String())
	pending, err := f.Delete(ctx, p, out.File.ID, out.File.ID)
	require.NoError(t, err)
	require.False(t, pending)
	f.equalUsage(t, p, [4]int64{})
	require.Empty(t, f.blob.data)
	_, err = f.Put(ctx, p, in)
	require.ErrorIs(t, err, ErrConflict)
	newFile := f.put(t, ctx, p, in.Key, "replacement")
	require.NotEqual(t, out.File.ID, newFile.ID)
	pending, err = f.Delete(ctx, p, out.File.ID, out.File.ID)
	require.NoError(t, err)
	require.False(t, pending)
	f.due(p, out.File.ID)
	report, err := f.Reconcile(ctx, p.Tenant, 8)
	require.NoError(t, err)
	require.Equal(t, Sweep{Claimed: 1, Completed: 1}, report)
	require.Len(t, f.blob.data, 1)
	f.equalUsage(t, p, [4]int64{11, 1, 0, 0})
	require.Len(t, f.readings, 4)
	require.EqualValues(t, 1, f.readings[0].ObjectsDelta)
	require.EqualValues(t, 7, f.readings[1].DownloadBytes)
	require.EqualValues(t, -7, f.readings[2].BytesDelta)
	require.EqualValues(t, -1, f.readings[2].ObjectsDelta)
	for _, r := range f.readings {
		require.Equal(t, p.Tenant, r.Tenant)
		require.Equal(t, p.Project, r.Project)
		require.Equal(t, p.Environment, r.Environment)
		require.Equal(t, p.Bucket, r.Bucket)
		require.False(t, r.At.IsZero())
	}
}

func TestProjectTransaction(t *testing.T) {
	f := newFixture(t)
	ctx, p := f.setup(t, "one")
	tx := f.db.MustBegin()
	_, _, err := f.RemoveTx(ctx, tx, p, Removal{Revision: 1, Confirm: "Photos"})
	require.ErrorIs(t, err, ErrChanged)
	_, _, err = f.RemoveTx(ctx, tx, p, Removal{Revision: 2, Confirm: "photos"})
	require.ErrorIs(t, err, ErrInvalid)
	require.NoError(t, tx.Rollback())
	_, err = f.db.Exec(`DELETE FROM hosting_projects WHERE tenant_id=$1 AND id=$2`, p.Tenant, p.Project)
	require.Error(t, err)
	_, err = f.db.Exec(`DELETE FROM hosting_product_placements WHERE tenant_id=$1 AND resource_id=$2`, p.Tenant, p.Bucket)
	require.Error(t, err)
	parent := p
	parent.Bucket = ""
	in := Create{RequestID: uuid.NewString(), Revision: 2, Slug: "uploads", Name: "Uploads"}
	tx = f.db.MustBegin()
	_, err = f.CreateTx(ctx, tx, parent, in, nil)
	require.ErrorIs(t, err, ErrUnavailable)
	_, err = f.CreateTx(ctx, tx, parent, in, func(context.Context, *sqlx.Tx, Scope, string, string) error { return ErrConflict })
	require.ErrorIs(t, err, ErrConflict)
	b, err := f.CreateTx(ctx, tx, parent, in, allowClaim)
	require.NoError(t, err)
	require.NoError(t, tx.Rollback()) // receipt or activity failed after provisioning
	var n int
	require.NoError(t, f.db.Get(&n, `SELECT count(*) FROM hosting_bucket_creates WHERE tenant_id=$1 AND bucket_id=$2`, p.Tenant, b.ID))
	require.Zero(t, n)
	tx = f.db.MustBegin()
	b, err = f.CreateTx(ctx, tx, parent, in, allowClaim)
	require.NoError(t, err)
	require.NoError(t, tx.Commit())
	child := p
	child.Bucket = b.ID
	tx = f.db.MustBegin()
	_, closing, err := f.RemoveTx(ctx, tx, child, Removal{Revision: 2, Confirm: in.Name})
	require.NoError(t, err)
	require.False(t, closing)
	require.NoError(t, tx.Commit())
	_, err = f.Get(ctx, child)
	require.ErrorIs(t, err, ErrNotFound)
	tx = f.db.MustBegin()
	in.Revision = 1
	_, err = f.CreateTx(ctx, tx, parent, in, allowClaim)
	require.ErrorIs(t, err, ErrRequestUsed)
	require.NoError(t, tx.Rollback())
	require.Empty(t, f.blob.calls)
}

func TestBoundedClose(t *testing.T) {
	f := newFixture(t)
	ctx, p := f.setup(t, "one")
	f.db.MustExec(`INSERT INTO hosting_bucket_objects
 (tenant_id,project_id,environment_id,bucket_id,id,request_id,writer_id,membership_id,size_bytes,state)
 SELECT $1,$2,$3,$4,gen_random_uuid(),gen_random_uuid(),$5,$6,0,'deleted' FROM generate_series(1,513)`,
		p.Tenant, p.Project, p.Environment, p.Bucket, p.Actor, p.Membership)
	for _, wantClosing := range []bool{true, false} {
		tx := f.db.MustBegin()
		_, closing, err := f.RemoveTx(ctx, tx, p, Removal{Revision: 2, Confirm: "Photos"})
		require.NoError(t, err)
		require.Equal(t, wantClosing, closing)
		require.NoError(t, tx.Commit())
		if closing {
			b, err := f.Get(ctx, p)
			require.NoError(t, err)
			require.Equal(t, "closing", b.State)
			var left int
			require.NoError(t, f.db.Get(&left, `SELECT count(*) FROM hosting_bucket_objects
 WHERE tenant_id=$1 AND bucket_id=$2`, p.Tenant, p.Bucket))
			require.Equal(t, 1, left)
			_, err = f.Put(ctx, p, input("new", "x"))
			require.ErrorIs(t, err, ErrPending)
		}
	}
	_, err := f.Get(ctx, p)
	require.ErrorIs(t, err, ErrNotFound)
	require.Empty(t, f.blob.calls)
}
