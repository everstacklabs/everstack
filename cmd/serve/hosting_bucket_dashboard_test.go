package serve

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	agents "github.com/everstacklabs/everstack/internal/api/grpc/agents/v1"
	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/everstacklabs/everstack/internal/auth/sessionlive/sessionlivetest"
	"github.com/everstacklabs/everstack/internal/database/migrations/migratedpg"
	"github.com/everstacklabs/everstack/internal/hosting/buckets"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/hosting/receipts"
	"github.com/everstacklabs/everstack/internal/sandbox/apps"
	"github.com/everstacklabs/everstack/internal/services/encryption"
	"github.com/everstacklabs/everstack/internal/storage"
	"github.com/everstacklabs/everstack/internal/storage/managed"
	"github.com/everstacklabs/everstack/pkg/tenant"
	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

// Only the blob transport is synthetic. Deliberately leave every unrelated
// Storage method nil, including public links, provider listing and overwrites.
type dashboardCell struct {
	storage.BlobPlane
	files                          sync.Map
	puts, gets, deletes            atomic.Int32
	losePut, refuseDelete, badRead atomic.Bool
}

func (*dashboardCell) BlobCapabilities() storage.BlobCapabilities {
	return storage.BlobCapabilities{ContractVersion: storage.BlobPlaneV2, DirectRead: true, ConditionalWrite: true, SHA256: true, ClassifiedErrors: true}
}
func (*dashboardCell) Verify(context.Context, string) error {
	panic("unexpected provider administration")
}
func (c *dashboardCell) PutIfAbsent(_ context.Context, bucket, key string, body io.Reader, opt storage.PutOptions) (storage.ObjectInfo, error) {
	c.puts.Add(1)
	if bucket != "private-test" || !strings.HasPrefix(key, "hosting-buckets/v1/") || strings.Contains(key, "private-name") || opt.ContentType != "application/octet-stream" {
		return storage.ObjectInfo{}, errors.New("incorrect private cell key")
	}
	data, err := io.ReadAll(body)
	if err != nil {
		return storage.ObjectInfo{}, err
	}
	if storage.NewSHA256Checksum(data) != opt.Checksum {
		return storage.ObjectInfo{}, storage.NewOperationError("bad checksum", storage.ErrorChecksumMismatch, false, "BadDigest", 400)
	}
	if _, loaded := c.files.LoadOrStore(key, data); loaded {
		return storage.ObjectInfo{}, storage.NewOperationError("already present", storage.ErrorAlreadyExists, false, "PreconditionFailed", 412)
	}
	if c.losePut.Swap(false) {
		return storage.ObjectInfo{}, errors.New("private provider detail")
	}
	return storage.ObjectInfo{Key: key, SizeBytes: int64(len(data)), Checksum: opt.Checksum}, nil
}

func (c *dashboardCell) Get(_ context.Context, _, key string) (*storage.ObjectReader, error) {
	c.gets.Add(1)
	raw, ok := c.files.Load(key)
	if !ok {
		return nil, storage.NewOperationError("key gone", storage.ErrorNotFound, false, "NoSuchKey", 404)
	}
	data := raw.([]byte)
	if c.badRead.Load() {
		return nil, errors.New("private provider detail")
	}
	return &storage.ObjectReader{ObjectInfo: storage.ObjectInfo{Key: key, SizeBytes: int64(len(data))}, Body: io.NopCloser(bytes.NewReader(data))}, nil
}
func (c *dashboardCell) Delete(_ context.Context, _, key string) error {
	c.deletes.Add(1)
	if c.refuseDelete.Load() {
		return errors.New("private provider detail")
	}
	c.files.Delete(key)
	return nil
}

// registerTestBucketQuota puts ordinary Storage on the shared plan limit for
// the fixture pool, as startup does before installing the dashboard.
func registerTestBucketQuota(t *testing.T, db *sqlx.DB, instances projects.Instances, lookup func(context.Context, string) (*tenant.Config, error)) {
	t.Helper()
	remove, err := storage.RegisterManagedQuota(db, storage.ManagedQuotaConfig{ManagedGateway: true, Instances: instances.IDs(), Lookup: lookup})
	require.NoError(t, err)
	t.Cleanup(remove)
}

type dashboardInstance struct {
	id, host string
	project  projects.Project
}

func (i dashboardInstance) env() string {
	return "/v1/hosting/projects/" + i.project.ID + "/environments/" + i.project.ProductionID
}

type bucketHTTP struct {
	platform       *sessionlivetest.Env
	db             *sqlx.DB
	svc            *apps.Service
	engine         *buckets.Store
	dashboard      *buckets.Dashboard
	cell           *dashboardCell
	tokens         *deviceauth.TokenManager
	cookie, device string
	a, b           dashboardInstance
	server         *httptest.Server
	downloadBytes  atomic.Int64
}

func newBucketHTTP(t *testing.T) *bucketHTTP {
	t.Helper()
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
	t.Setenv("EVS_HOSTING_PROJECTS_ENABLED", "true")
	h := &bucketHTTP{platform: sessionlivetest.NewPlatform(t), db: migratedpg.New(t, "bucket_http"), cell: &dashboardCell{}}
	org := uuid.New()
	h.platform.AddOrgMembership(t, org, "owner")
	_, h.cookie = h.platform.LinkedSession(t, time.Hour)
	cipher, err := encryption.NewCredentialCipher("active", map[string]string{"active": strings.Repeat("s", 32)}, "", false)
	require.NoError(t, err)
	store := &projects.Store{DB: h.db, Accounts: h.platform.DB, Instances: projects.Instances{}}
	projects.RegisterBucketGuard(&store.Guards)
	h.svc = &apps.Service{DB: h.db, Projects: store, Cipher: cipher}
	for _, instance := range []*dashboardInstance{&h.a, &h.b} {
		id, workspace := uuid.NewString(), uuid.NewString()
		slug := "shop-" + id[:8]
		host := slug + "-" + id[30:] + ".example.test"
		schema := "inst_" + strings.ReplaceAll(id, "-", "_")
		origin := "https://" + host
		h.platform.Exec(t, `INSERT INTO everstack.workspaces(id,organization_id,slug,name,gateway_url)
 VALUES ($1,$2,$3,'Shop',$4)`, workspace, org, slug, origin)
		h.platform.Exec(t, `INSERT INTO everstack.managed_instances
 (id,organization_id,workspace_id,slug,org_slug,region,status,version,gateway_url,backend_type,db_schema_name)
 VALUES ($1,$2,$3,$4,'org','eu','running','test',$5,'shared',$6)`, id, org, workspace, slug, origin, schema)
		h.platform.Exec(t, `INSERT INTO everstack.tenant_config
 (instance_id,organization_id,workspace_id,slug,org_slug,schema_name,gateway_url,region,plan_tier,m2m_signing_key,api_key_hash_secret)
 VALUES ($1,$2,$3,$4,'org',$5,$6,'eu','pro','test-signing','test-hash')`, id, org, workspace, slug, schema, origin)
		store.Instances[id] = struct{}{}
		p, err := store.Create(t.Context(), id, h.platform.UserID.String(), "shop", "Shop")
		require.NoError(t, err)
		*instance = dashboardInstance{id: id, host: host, project: p}
	}
	t.Setenv("EVS_HOSTING_PROJECTS_INSTANCES", h.a.id+","+h.b.id)
	h.tokens, err = deviceauth.NewTokenManager([]byte(strings.Repeat("test", 8)), time.Hour)
	require.NoError(t, err)
	h.device, err = h.tokens.Issue(deviceauth.Identity{UserID: h.platform.UserID.String(), OrganizationID: org.String(), InstanceID: h.a.id, ClientID: "evs"})
	require.NoError(t, err)
	cfg := buckets.DashboardConfig{
		Projects: store, Instances: store.Instances, Receipts: &receipts.Store{DB: h.db, Cipher: cipher},
		Lookup: func(ctx context.Context, instance string) (*tenant.Config, error) {
			var tc tenant.Config
			err := h.platform.DB.GetContext(ctx, &tc, `SELECT instance_id,organization_id,workspace_id,gateway_url,
 status,paused_at,paused_reason,plan_tier FROM everstack.tenant_config WHERE instance_id=$1`, instance)
			return &tc, err
		},
		Retention: func(context.Context) (bool, error) { return false, nil },
	}
	h.engine, err = buckets.New(buckets.Config{DB: h.db, Accounts: h.platform.DB, Private: true, Access: cfg.Access,
		Cell:    managed.Cell{ID: "eu-one", Bucket: "private-test", Store: h.cell},
		Observe: func(_ context.Context, r buckets.Reading) { h.downloadBytes.Add(r.DownloadBytes) },
	})
	require.NoError(t, err)
	registerTestBucketQuota(t, h.db, store.Instances, cfg.Lookup)
	h.dashboard, err = buckets.NewDashboard(h.engine, cfg)
	require.NoError(t, err)
	h.server = h.start(t, h.dashboard, true)
	return h
}

func (h *bucketHTTP) start(t *testing.T, d *buckets.Dashboard, http2 bool) *httptest.Server {
	t.Helper()
	s := agents.CreateServer()
	s.SetSandboxApps(h.svc)
	s.HostingBuckets = d
	s.RegisterHostingBucketCapabilities()
	registerHostingCapabilities(&s.HostingCapabilities)
	router := mux.NewRouter()
	// Keep this fixture independent of when the production rollout adds
	// the registrar to the shared inventory. Exercise the real raw wrappers.
	table := &agents.HostingRoutes{}
	agents.RegisterHostingBucketRoutes(table)
	for _, row := range agents.NewHostingRoutes().Freeze() {
		if row.Owner == "projects" {
			table.Add(row)
		}
	}
	for _, row := range table.Freeze() {
		require.Equal(t, agents.AuthTenantVerified, row.Auth)
		require.Contains(t, []string{"projects", "buckets", "sites"}, row.Instances)
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { row.Handle(s, w, r) })
		next := withRawDeviceTokenAuth(s.RequireVerifiedTenant(handler), h.tokens, h.platform.DB, h.platform.DB)
		router.Handle(row.Template, withRawInstancePermission(h.platform.DB, row.Template, row.Permission, next, h.svc.Projects.Instances)).Methods(row.Method)
	}
	db := func() *sqlx.DB { return h.platform.DB }
	srv := httptest.NewUnstartedServer(cookieSessionAuthMiddleware(db, db)(router))
	srv.EnableHTTP2 = http2
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

func (h *bucketHTTP) request(t *testing.T, method, path, body string) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, h.server.URL+path, strings.NewReader(body))
	require.NoError(t, err)
	req.Host = h.a.host
	req.AddCookie(&http.Cookie{Name: "everstack_session", Value: h.cookie})
	req.Header.Set("Origin", "https://"+req.Host)
	req.Header.Set("X-Tenant-ID", h.b.id)
	req.Header.Set("X-User-Role", "owner")
	if method != "GET" {
		req.Header.Set("Content-Type", "application/json")
	}
	return req
}

func (h *bucketHTTP) upload(t *testing.T, path, key, body string) *http.Request {
	t.Helper()
	req := h.request(t, "PUT", path, body)
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("X-Bucket-Key", base64.RawURLEncoding.EncodeToString([]byte(key)))
	req.Header.Set("X-Content-SHA256", storage.NewSHA256Checksum([]byte(body)).Value)
	req.Header.Set("Idempotency-Key", uuid.NewString())
	return req
}

func (h *bucketHTTP) do(t *testing.T, req *http.Request, status int) (string, http.Header) {
	t.Helper()
	resp, err := h.server.Client().Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	content, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equalf(t, status, resp.StatusCode, "%s %s: %.300s", req.Method, req.URL.Path, content)
	require.Equal(t, "no-store", resp.Header.Get("Cache-Control"))
	require.NotContains(t, string(content), "private provider detail")
	require.NotContains(t, string(content), "hosting-buckets/v1/")
	require.NotContains(t, string(content), "private-test")
	return string(content), resp.Header
}

func (h *bucketHTTP) call(t *testing.T, method, path, body string, status int) string {
	t.Helper()
	out, _ := h.do(t, h.request(t, method, path, body), status)
	return out
}

func (h *bucketHTTP) create(t *testing.T) (string, buckets.Created, string) {
	t.Helper()
	in := fmt.Sprintf(`{"request_id":%q,"revision":1,"slug":"photos","name":"Photos"}`, uuid.NewString())
	out := h.call(t, "POST", h.a.env()+"/buckets", in, 201)
	var created buckets.Created
	require.NoError(t, json.Unmarshal([]byte(out), &created))
	require.NotEmpty(t, created.BucketID)
	require.NotEmpty(t, created.ComponentID)
	require.NotEmpty(t, created.PlacementID)
	require.JSONEq(t, fmt.Sprintf(`{"bucket_id":%q,"component_id":%q,"placement_id":%q,"kind":"bucket","revision":2,"usage":{"bytes":0,"objects":0,"reserved_bytes":0}}`, created.BucketID, created.ComponentID, created.PlacementID), out)
	return h.a.env() + "/buckets/" + created.BucketID, created, in
}

func TestHostingBucketDashboard(t *testing.T) {
	h := newBucketHTTP(t)
	const caps = "/v1/hosting/capabilities"
	var flags map[string]bool
	require.NoError(t, json.Unmarshal([]byte(h.call(t, "GET", caps, "", 200)), &flags))
	for _, key := range []string{"enabled", "buckets", "can_write_buckets", "can_delete_bucket_files", "can_delete_buckets"} {
		require.True(t, flags[key], key)
	}
	require.Contains(t, flags, "can_link_buckets")
	require.False(t, flags["can_link_buckets"])
	b, created, in := h.create(t)
	details := h.call(t, "GET", b, "", 200)
	require.Contains(t, details, `"links":[]`)
	require.Contains(t, details, `"file_bytes":16777216`)
	require.Contains(t, details, `"state":"ready"`)
	require.Contains(t, details, `"bucket_objects":5000`)
	require.NotContains(t, details, "cell_id")
	require.Zero(t, h.cell.puts.Load())
	require.Zero(t, h.cell.gets.Load())
	filePath := b + "/files"
	const key = "private-name/雪 +'\".html"
	const body = "\x00\xff\r\n<script>unsafe</script>\x00"
	put := h.upload(t, filePath, key, body)
	raw, _ := h.do(t, put, 201)
	var file buckets.File
	require.NoError(t, json.Unmarshal([]byte(raw), &file))
	require.Equal(t, key, file.Key)
	require.Equal(t, int64(len(body)), file.SizeBytes)
	require.Equal(t, storage.NewSHA256Checksum([]byte(body)).Value, file.SHA256)
	require.False(t, file.ChangedAt.IsZero())
	id := file.ID
	require.NotEmpty(t, id)
	retry := h.upload(t, filePath, key, body)
	retry.Header = put.Header.Clone()
	raw2, _ := h.do(t, retry, 200)
	require.JSONEq(t, raw, raw2)
	require.Equal(t, int32(1), h.cell.puts.Load())
	again := h.call(t, "POST", h.a.env()+"/buckets", in, 201)
	require.Contains(t, again, created.BucketID)
	require.Contains(t, again, `"objects":0`)
	got, headers := h.do(t, h.request(t, "GET", filePath+"/"+id, ""), 200)
	require.Equal(t, body, got)
	require.Equal(t, "application/octet-stream", headers.Get("Content-Type"))
	require.Equal(t, `attachment; filename*=UTF-8''%E9%9B%AA%20%2B%27%22.html`, headers.Get("Content-Disposition"))
	require.Equal(t, "nosniff", headers.Get("X-Content-Type-Options"))
	require.Equal(t, "sandbox; default-src 'none'", headers.Get("Content-Security-Policy"))
	require.Equal(t, "same-origin", headers.Get("Cross-Origin-Resource-Policy"))
	require.Empty(t, headers.Get("Location"))
	require.Equal(t, int64(len(body)), h.downloadBytes.Load())
	out := h.call(t, "GET", filePath+"?limit=1", "", 200)
	require.JSONEq(t, `{"files":[`+raw+`]}`, out)
	// Replaying an operation ID with changed bytes or key must never
	// reach the cell, even for a user allowed to write both names.
	other := h.upload(t, filePath, "different", "changed")
	other.Header.Set("Idempotency-Key", put.Header.Get("Idempotency-Key"))
	h.do(t, other, 409)
	require.Equal(t, int32(1), h.cell.puts.Load())
	h.do(t, h.upload(t, filePath, "empty-over-h2", ""), 201)
	h.call(t, "GET", filePath+"?after="+uuid.NewString(), "", 404)
	require.Contains(t, h.call(t, "DELETE", b, `{"confirm":"Photos","revision":2}`, 409), `"code":"not_empty"`)
}
