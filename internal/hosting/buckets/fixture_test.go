package buckets

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/lib/access"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/storage"
	"github.com/everstacklabs/everstack/internal/storage/managed"
	"github.com/everstacklabs/everstack/pkg/tenant"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

const (
	migrationName  = "hosting_placement_buckets_20261217153700"
	fenceMigration = "hosting_bucket_fences_20261218064501"
	privateBucket  = "private-cell-bucket"
	cellName       = "eu-one"
)

func migration(t testing.TB, name, direction string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("../../database/migrations/sql/postgres", name, direction+".sql"))
	require.NoError(t, err)
	return string(data)
}

func fixtureDB(t testing.TB) *sqlx.DB {
	t.Helper()
	db := pgscratch.New(t, "buckets")
	// Only the machine and database parent keys are needed by the existing
	// grouping migration. Use the actual migrations for every table we touch.
	pgscratch.MustExec(t, db, `CREATE SCHEMA everstack;
 CREATE TABLE sandbox_instances (id varchar(255) PRIMARY KEY);
 CREATE TABLE sandbox_app_services (tenant_id text, id text, kind text, UNIQUE(tenant_id,id,kind))`)
	for _, name := range []string{
		"object_storage_init_20260226001900", "rls_tenant_isolation_20260507141542",
		"object_storage_rls_policies_20260807230000", "storage_upload_lifecycle_20260811100000",
		"hosting_projects_20261216010000", "hosting_overview_20261216081337",
	} {
		pgscratch.MustExec(t, db, migration(t, name, "up"))
	}
	return db
}

type fixture struct {
	*Store
	blob     *fakeCell
	disabled atomic.Bool
	mu       sync.Mutex
	readings []Reading
}

func newFixture(t testing.TB) *fixture {
	t.Helper()
	db := fixtureDB(t)
	pgscratch.MustExec(t, db, migration(t, migrationName, "up"), migration(t, fenceMigration, "up"))
	return fixtureForDB(t, db)
}

func fixtureForDB(t testing.TB, db *sqlx.DB) *fixture {
	t.Helper()
	f := &fixture{blob: &fakeCell{data: map[string][]byte{}}}
	var err error
	f.Store, err = New(Config{
		DB: db, Accounts: db, Private: true,
		Cell: managed.Cell{ID: cellName, Bucket: privateBucket, Store: f.blob},
		Access: func(ctx context.Context, instance string) Access {
			return Access{Enabled: !f.disabled.Load(), Read: true, Production: true, Delete: true}
		},
		Observe: func(_ context.Context, r Reading) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.readings = append(f.readings, r)
		},
	})
	require.NoError(t, err)
	// Unit fixtures use synthetic tenant and actor names. Keep the real
	// gateway trigger, and replace only the platform enrollment boundary.
	// The split-database tests use the constructor's real checks.
	f.admission = func(ctx context.Context, tx *sqlx.Tx, instance, org string, check admissionCheck) error {
		if check == enrollBucket {
			_, err := tx.ExecContext(ctx, `INSERT INTO hosting_bucket_fences (tenant_id)
 VALUES ($1) ON CONFLICT (tenant_id) DO NOTHING`, instance)
			return err
		}
		return nil
	}
	f.membership = func(ctx context.Context, _ *sqlx.DB, actor string, target entryaccess.Target) entryaccess.Decision {
		d, _ := entryaccess.RequestDecision(ctx)
		d.UserID = actor
		d.MembershipID = "member-" + actor
		return d
	}
	return f
}

func login(ctx context.Context, p Scope, role, tier string) context.Context {
	user := "login-" + p.Actor
	ctx = contextkeys.WithTenantAuthenticated(contextkeys.WithUserID(contextkeys.WithTenantID(ctx, p.Tenant), user))
	ctx = tenant.WithConfig(ctx, &tenant.Config{InstanceID: p.Tenant, OrganizationID: "org", Status: "active", PlanTier: &tier})
	return entryaccess.WithDecision(ctx, entryaccess.Decision{
		UserID: user, PlatformUserID: p.Actor, InstanceID: p.Tenant, OrgID: "org", Known: true, Allowed: true,
		Mode: entryaccess.Enforce, Role: role, Perms: access.Set{
			"sandboxes.read": {}, "sandboxes.write": {}, "sandboxes.delete": {},
			"storage.read": {}, "storage.write": {}, "storage.delete": {},
		},
	})
}

func project(t testing.TB, db *sqlx.DB, instance string) Scope {
	t.Helper()
	p := Scope{Tenant: instance, Project: uuid.NewString(), Environment: uuid.NewString(), Actor: "alice", Membership: "member-alice"}
	db.MustExec(`INSERT INTO hosting_projects (tenant_id,id,name,slug,created_by)
 VALUES ($1,$2,'Shop',$3,$4)`, p.Tenant, p.Project, "shop-"+p.Project, p.Actor)
	db.MustExec(`INSERT INTO hosting_environments (tenant_id,project_id,id,name,slug,kind)
 VALUES ($1,$2,$3,'Production','production','production')`, p.Tenant, p.Project, p.Environment)
	return p
}

func allowClaim(context.Context, *sqlx.Tx, Scope, string, string) error { return nil }

func (f *fixture) createBucket(t testing.TB, p Scope, slug string) Scope {
	t.Helper()
	p.Bucket = ""
	ctx := login(t.Context(), p, "owner", "pro")
	parent := &projects.Store{DB: f.db, Instances: projects.Instances{p.Tenant: {}}}
	tx, err := projects.BeginReservationTx(ctx, f.db)
	require.NoError(t, err)
	defer tx.Rollback()
	require.NoError(t, database.SetTenantGUC(ctx, tx, p.Tenant))
	require.NoError(t, projects.LockGroupingTx(ctx, tx, p.Tenant))
	var revision int64
	require.NoError(t, tx.Get(&revision, `SELECT revision FROM hosting_projects WHERE tenant_id=$1 AND id=$2`,
		p.Tenant, p.Project))
	b, err := f.CreateTx(ctx, tx, p, Create{RequestID: uuid.NewString(), Slug: slug, Name: "Photos", Revision: revision}, allowClaim)
	require.NoError(t, err)
	updated, err := parent.EditTx(ctx, tx, p.Tenant, p.Project, revision)
	require.NoError(t, err)
	require.Equal(t, revision+1, updated.Revision)
	require.Equal(t, p.Environment, updated.ProductionID)
	require.NoError(t, tx.Commit())
	p.Bucket = b.ID
	return p
}

func (f *fixture) setup(t testing.TB, instance string) (context.Context, Scope) {
	t.Helper()
	p := f.createBucket(t, project(t, f.db, instance), "photos")
	return login(t.Context(), p, "owner", "pro"), p
}

func input(key, content string) Upload {
	return Upload{Key: key, Body: strings.NewReader(content), RequestID: uuid.NewString(),
		SizeBytes: int64(len(content)), SHA256: storage.NewSHA256Checksum([]byte(content)).Value}
}

func (f *fixture) put(t testing.TB, ctx context.Context, p Scope, key, content string) File {
	t.Helper()
	out, err := f.Put(ctx, p, input(key, content))
	require.NoError(t, err)
	require.False(t, out.Pending)
	require.False(t, out.Replay)
	require.True(t, canonicalID(out.File.ID))
	return out.File
}

func (f *fixture) due(p Scope, id string) {
	f.db.MustExec(`UPDATE hosting_bucket_objects SET
 lease_until=CASE WHEN lease_until IS NOT NULL THEN now()-interval '1 minute' END,
 retry_at=now()-interval '1 minute' WHERE tenant_id=$1 AND bucket_id=$2 AND id=$3 AND retry_at IS NOT NULL`,
		p.Tenant, p.Bucket, id)
}

func (f *fixture) checkUsage(t testing.TB, p Scope, bucket, instance, shared [4]int64) {
	t.Helper()
	for _, row := range []struct {
		table string
		want  [4]int64
		query string
		args  []any
	}{
		{"bucket", bucket, `SELECT bytes,objects,reserved_bytes,reserved_objects FROM hosting_buckets
 WHERE tenant_id=$1 AND project_id=$2 AND environment_id=$3 AND id=$4`, []any{p.Tenant, p.Project, p.Environment, p.Bucket}},
		{"instance", instance, `SELECT bytes,objects,reserved_bytes,reserved_objects FROM hosting_bucket_usage WHERE tenant_id=$1`, []any{p.Tenant}},
		{"shared", shared, `SELECT total_bytes,object_count,reserved_bytes,reserved_object_count FROM object_storage_usage WHERE tenant_id=$1`, []any{p.Tenant}},
	} {
		var got [4]int64
		require.NoError(t, f.db.QueryRow(row.query, row.args...).Scan(&got[0], &got[1], &got[2], &got[3]))
		require.Equal(t, row.want, got, row.table)
	}
}

func (f *fixture) equalUsage(t testing.TB, p Scope, want [4]int64) {
	t.Helper()
	f.checkUsage(t, p, want, want, want)
}

type call struct{ op, bucket, key string }

// An unexpected ObjectStore operation (especially presign or list) panics
// through the deliberately nil embedded interface.
type fakeCell struct {
	storage.BlobPlane
	mu                                             sync.Mutex
	data                                           map[string][]byte
	calls                                          []call
	beforePut, afterPut                            func(string) error
	afterGet                                       func(*storage.ObjectReader)
	wrongPutKey, offline, noSuchBucket, loseDelete bool
}

func (f *fakeCell) BlobCapabilities() storage.BlobCapabilities {
	return storage.BlobCapabilities{ContractVersion: storage.BlobPlaneV2, DirectRead: true,
		ConditionalWrite: true, SHA256: true, ClassifiedErrors: true}
}

func (f *fakeCell) Verify(context.Context, string) error {
	panic("bucket verification must not be called on the request path")
}

func (f *fakeCell) record(op, bucket, key string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call{op, bucket, key})
}

func (f *fakeCell) PutIfAbsent(_ context.Context, bucket, key string, body io.Reader, opt storage.PutOptions) (storage.ObjectInfo, error) {
	f.record("put", bucket, key)
	if f.beforePut != nil {
		if err := f.beforePut(key); err != nil {
			return storage.ObjectInfo{}, err
		}
	}
	data, err := io.ReadAll(body)
	if err != nil {
		return storage.ObjectInfo{}, err
	}
	if opt.ExpectedSize == nil || int64(len(data)) != *opt.ExpectedSize {
		return storage.ObjectInfo{}, storage.NewOperationError("size", storage.ErrorInvalidArgument, false, "SizeMismatch", 0)
	}
	if storage.NewSHA256Checksum(data) != opt.Checksum {
		return storage.ObjectInfo{}, storage.NewOperationError("checksum", storage.ErrorChecksumMismatch, false, "BadDigest", 400)
	}
	f.mu.Lock()
	_, exists := f.data[key]
	if !exists {
		f.data[key] = data
	}
	f.mu.Unlock()
	if exists {
		return storage.ObjectInfo{}, storage.NewOperationError("put", storage.ErrorAlreadyExists, false, "PreconditionFailed", 412)
	}
	if f.afterPut != nil {
		if err := f.afterPut(key); err != nil {
			return storage.ObjectInfo{}, err
		}
	}
	if f.wrongPutKey {
		key += "-wrong"
	}
	return storage.ObjectInfo{Key: key, SizeBytes: int64(len(data)), Checksum: opt.Checksum}, nil
}

func (f *fakeCell) Get(_ context.Context, bucket, key string) (*storage.ObjectReader, error) {
	f.record("get", bucket, key)
	f.mu.Lock()
	data, ok := f.data[key]
	f.mu.Unlock()
	if f.noSuchBucket {
		return nil, storage.NewOperationError("get", storage.ErrorNotFound, false, "NoSuchBucket", 404)
	}
	if !ok {
		return nil, storage.NewOperationError("get", storage.ErrorNotFound, false, "NoSuchKey", 404)
	}
	obj := &storage.ObjectReader{ObjectInfo: storage.ObjectInfo{Key: key, SizeBytes: int64(len(data))},
		Body: io.NopCloser(bytes.NewReader(data))}
	if f.afterGet != nil {
		f.afterGet(obj)
	}
	return obj, nil
}

func (f *fakeCell) Delete(_ context.Context, bucket, key string) error {
	f.record("delete", bucket, key)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.offline {
		return errors.New("provider-secret-delete")
	}
	delete(f.data, key)
	if f.loseDelete {
		return errors.New("provider-secret-lost-delete")
	}
	return nil
}
