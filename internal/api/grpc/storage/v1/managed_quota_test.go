package v1

import (
	"bytes"
	"context"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cqrs"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/query"
	storagequery "github.com/everstacklabs/everstack/internal/query/handlers/storage"
	"github.com/everstacklabs/everstack/internal/storage"
	"github.com/everstacklabs/everstack/internal/storageauth"
	storagepb "github.com/everstacklabs/everstack/pkg/grpc/everstack/storage/v1"
	"github.com/everstacklabs/everstack/pkg/tenant"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type quotaBackend struct {
	lifecycleBlobStore
	missing bool
}

func (b *quotaBackend) Get(ctx context.Context, bucket, key string) (*storage.ObjectReader, error) {
	if b.missing {
		return nil, storage.NewOperationError("get", storage.ErrorNotFound, false, "NoSuchKey", 404)
	}
	return b.lifecycleBlobStore.Get(ctx, bucket, key)
}

func (b *quotaBackend) PutPresignedURL(_ context.Context, _, key, _ string, n int64, _ time.Duration) (string, map[string]string, error) {
	b.presignCalls++
	return "https://storage.invalid/" + key, map[string]string{"Content-Length": strconv.FormatInt(n, 10)}, b.presignErr
}

func (b *quotaBackend) List(context.Context, string, string) ([]storage.BucketObject, error) {
	return []storage.BucketObject{{Key: "from-provider.txt", SizeBytes: int64(len(b.data)), LastModified: time.Unix(12345, 0)}}, nil
}

func TestManagedQuotaStorageTransports(t *testing.T) {
	db := pgscratch.New(t, "storage_transports")
	pgscratch.MustExec(t, db, "CREATE SCHEMA everstack")
	for _, migration := range []string{
		"tenant_volume_buckets_20260530173710",
		"object_storage_init_20260226001900",
		"rls_tenant_isolation_20260507141542",
		"object_storage_rls_policies_20260807230000",
		"object_storage_credentials_20260808090000",
		"storage_upload_lifecycle_20260811100000",
		"managed_storage_default_20260816000000",
	} {
		data, err := os.ReadFile(filepath.Join("../../../../database/migrations/sql/postgres", migration, "up.sql"))
		require.NoError(t, err)
		pgscratch.MustExec(t, db, string(data))
	}
	store := &quotaBackend{}
	defaults, err := storage.NewPostgresManagedDefaults(db, "r2-eu-test")
	require.NoError(t, err)
	bus := query.NewQueryBus()
	bus.RegisterHandler(storagequery.NewGetStorageUsageHandler(db))
	bus.RegisterHandler(storagequery.NewGetStorageConfigHandler(db))
	bus.RegisterHandler(storagequery.NewListStorageConfigsHandler(db))
	base := cqrs.WithSystem(t.Context(), &cqrs.System{QueryBus: bus})
	server := CreateServerWithSecurityDeps(base, nil, db, nil, nil)
	server.SetManagedStorage(defaults, &recordingManagedResolver{store: store})
	id, other, tier := uuid.NewString(), uuid.NewString(), "free"
	cfg := &tenant.Config{InstanceID: id, OrganizationID: "org", Status: "active", PlanTier: &tier}
	ctx := tenant.WithConfig(storageauth.WithSystemPrincipal(base, id), cfg)
	unlisted := tenant.WithConfig(storageauth.WithSystemPrincipal(base, other), &tenant.Config{
		InstanceID: other, OrganizationID: "org", Status: "active", PlanTier: &tier,
	})
	var lookupErr error
	remove, err := storage.RegisterManagedQuota(db, storage.ManagedQuotaConfig{
		ManagedGateway: true, Instances: []string{id}, Lookup: func(_ context.Context, instance string) (*tenant.Config, error) {
			require.Equal(t, id, instance)
			return cfg, lookupErr
		},
	})
	require.NoError(t, err)
	t.Cleanup(remove)
	const capBytes int64 = 524288000
	db.MustExec(`INSERT INTO object_storage_usage(tenant_id,total_bytes,object_count,reserved_bytes,reserved_object_count)
		VALUES ($1,$2,1,4,1)`, id, capBytes-7)
	usage := func(ctx context.Context, requestID string) (*storagepb.StorageUsage, error) {
		reply, err := server.GetStorageUsage(ctx, connect.NewRequest(&storagepb.GetStorageUsageRequest{TenantId: requestID}))
		if err != nil {
			return nil, err
		}
		return reply.Msg.Usage, nil
	}
	presign := func(ctx context.Context, n int64, key string) (*connect.Response[storagepb.GetPresignedUploadURLResponse], error) {
		return server.GetPresignedUploadURL(ctx, connect.NewRequest(&storagepb.GetPresignedUploadURLRequest{
			Filename: "sample.txt", SizeBytes: n, IdempotencyKey: key,
		}))
	}
	proxy := func() int {
		var body bytes.Buffer
		w := multipart.NewWriter(&body)
		file, err := w.CreateFormFile("file", "sample.txt")
		require.NoError(t, err)
		_, err = file.Write([]byte("ab"))
		require.NoError(t, err)
		require.NoError(t, w.Close())
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/storage/upload", &body)
		req.Header.Set("Content-Type", w.FormDataContentType())
		res := httptest.NewRecorder()
		server.UploadProxyHandler().ServeHTTP(res, req)
		return res.Code
	}
	sync := func() int {
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/storage/sync", nil)
		res := httptest.NewRecorder()
		server.SyncHandler().ServeHTTP(res, req)
		return res.Code
	}
	// A tenant ID in the request must not select the quota or the counters.
	u, err := usage(ctx, other)
	require.NoError(t, err)
	require.Equal(t, id, u.TenantId)
	require.Equal(t, capBytes, u.QuotaBytes)
	require.Equal(t, capBytes-7, u.TotalBytes)
	require.EqualValues(t, 4, u.ReservedBytes)
	u, err = usage(unlisted, id)
	require.NoError(t, err)
	require.Equal(t, other, u.TenantId)
	require.EqualValues(t, -1, u.QuotaBytes)
	require.Zero(t, u.TotalBytes)
	_, err = presign(ctx, 0, "empty")
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	_, err = presign(ctx, 4, "large")
	require.Equal(t, connect.CodeResourceExhausted, connect.CodeOf(err))
	require.Zero(t, store.presignCalls)
	store.presignErr = errors.New("signer offline")
	_, err = presign(ctx, 1, "retry")
	require.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
	u, err = usage(ctx, id)
	require.NoError(t, err)
	require.EqualValues(t, 4, u.ReservedBytes)
	store.presignErr = nil
	first, err := presign(ctx, 1, "retry")
	require.NoError(t, err)
	second, err := presign(ctx, 1, "retry")
	require.NoError(t, err)
	require.Equal(t, first.Msg.ObjectId, second.Msg.ObjectId)
	require.NotEmpty(t, second.Msg.UploadUrl)
	_, err = server.DeleteObject(unlisted, connect.NewRequest(&storagepb.DeleteObjectRequest{ObjectId: first.Msg.ObjectId}))
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	_, err = server.DeleteObject(ctx, connect.NewRequest(&storagepb.DeleteObjectRequest{ObjectId: first.Msg.ObjectId}))
	require.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
	require.Zero(t, store.deleteCalls)
	store.data = []byte("abc")
	require.Equal(t, http.StatusConflict, sync())
	store.data = []byte("ab")
	require.Equal(t, http.StatusOK, sync())
	require.Equal(t, http.StatusOK, sync())
	require.Equal(t, http.StatusConflict, proxy())
	u, err = usage(ctx, id)
	require.NoError(t, err)
	require.Equal(t, capBytes-5, u.TotalBytes)
	require.True(t, u.UpdatedAt.AsTime().After(time.Now().Add(-time.Minute)))
	require.EqualValues(t, 5, u.ReservedBytes)
	require.EqualValues(t, 2, u.ObjectCount)
	require.EqualValues(t, 2, u.ReservedObjectCount)
	lookupErr = errors.New("private lookup error")
	_, err = usage(ctx, id)
	require.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
	require.NotContains(t, err.Error(), "private")
	_, err = presign(ctx, 1, "unavailable")
	require.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
	require.Equal(t, http.StatusServiceUnavailable, proxy())
	// Cleanup must still work through the real worker during a platform
	// outage. A readable key after DELETE keeps the signed reservation.
	reconciler := storage.NewUploadReconciler(server.uploadLifecycle, server)
	later := time.Now().Add(time.Hour)
	n, err := reconciler.RunOnce(base, later)
	require.Equal(t, 1, n)
	require.Error(t, err)
	counter, err := storage.NewQuotaEnforcer(db).GetUsage(ctx, id)
	require.NoError(t, err)
	require.EqualValues(t, 5, counter.ReservedBytes)
	store.missing = true
	n, err = reconciler.RunOnce(base, later.Add(time.Hour))
	require.NoError(t, err)
	require.Equal(t, 1, n)
	counter, err = storage.NewQuotaEnforcer(db).GetUsage(ctx, id)
	require.NoError(t, err)
	require.EqualValues(t, 4, counter.ReservedBytes)
	require.Equal(t, capBytes-5, counter.TotalBytes)
	require.Equal(t, 2, store.deleteCalls)
	// The same pool can still serve an unlisted tenant in the same org.
	_, err = presign(unlisted, capBytes+1, "unlisted")
	require.NoError(t, err)
	_, err = presign(unlisted, 0, "empty")
	require.NoError(t, err)
	lookupErr = nil
	db.MustExec(`DELETE FROM object_storage_usage WHERE tenant_id=$1`, id)
	_, err = usage(ctx, id)
	require.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
}
