package v1

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"

	"github.com/everstacklabs/everstack/internal/hosting"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/storage/s3"
	hostingpb "github.com/everstacklabs/everstack/pkg/grpc/everstack/hosting/v1"
)

func TestPGHostingReservationCleanup(t *testing.T) {
	s := takedownScratch(t)
	s.store = &cleanupObjectStore{}
	pgscratch.MustExec(t, s.db, `INSERT INTO site_versions(site_id,version,created_at)
 SELECT id,2,now()-interval '2 hours' FROM sites WHERE slug='x-one'`)
	if n, err := s.ReapStalePending(context.Background(), 10); err != nil || n != 1 {
		t.Fatalf("cleaned %d: %v", n, err)
	}
}

func TestInvalidHostingMetadata(t *testing.T) {
	for _, f := range []*hostingpb.FileManifestEntry{
		{Path: "//index.html", SizeBytes: 1},
		{Path: "index.html", ContentType: "text/html\r\nBad: header", SizeBytes: 1},
		{Path: "index.html", Sha256: strings.Repeat("z", 64), SizeBytes: 1},
	} {
		if _, _, err := validateManifest([]*hostingpb.FileManifestEntry{f}); err == nil {
			t.Errorf("accepted %v", f)
		}
	}
}

func TestPGDirectPublishPreservesNoIndex(t *testing.T) {
	s := takedownScratch(t)
	store := &cleanupObjectStore{}
	s.store = store
	pgscratch.MustExec(t, s.db, `UPDATE sites SET access='noindex',current_version=NULL WHERE slug='x-one'`)
	_, err := s.PublishDirect(context.Background(), takedownInstX, "x-one", false, []hosting.DirectFile{{Path: "index.html", Content: []byte("hello")}})
	if err != nil {
		t.Fatal(err)
	}
	var m hosting.Manifest
	if err := json.Unmarshal(store.putBody[len(store.putBody)-1], &m); err != nil || !m.NoIndex {
		t.Fatalf("noindex lost: %+v %v", m, err)
	}
}

func TestPGHostingFailedSettingsProjection(t *testing.T) {
	s := takedownScratch(t)
	s.store = &cleanupObjectStore{putErrors: []error{errors.New("offline")}}
	ctx := contextkeys.WithTenantAuthenticated(contextkeys.WithTenantID(context.Background(), takedownInstX))
	spa := true
	if _, err := s.UpdateSite(ctx, connect.NewRequest(&hostingpb.UpdateSiteRequest{Slug: "x-one", SpaFallback: &spa})); err == nil {
		t.Error("reported success while R2 unavailable")
	}
	row, err := s.loadSiteBySlug(ctx, "x-one")
	if err != nil || row.SPAFallback {
		t.Fatal("DB changed without a live manifest", err)
	}
}

func TestPGHostingStaleActivation(t *testing.T) {
	s := takedownScratch(t)
	store := &cleanupObjectStore{}
	s.store = store
	pgscratch.MustExec(t, s.db, `UPDATE sites SET current_version=3 WHERE slug='x-one'`)
	site, err := s.loadSiteBySlug(context.Background(), "x-one")
	if err != nil {
		t.Fatal(err)
	}
	var id string
	if err := s.db.Get(&id, "INSERT INTO site_versions(site_id,version) VALUES ($1,2) RETURNING id", site.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.activateVersion(context.Background(), site, id, 2, nil); connect.CodeOf(err) != connect.CodeFailedPrecondition || len(store.putKeys) != 0 {
		t.Fatalf("stale deployment not rejected: %v", err)
	}
}

// Use the real presigner and object client, with a local HTTP origin in place
// of R2. An upload of the right length with different bytes must not activate.
func TestPGHostingPresignedDelivery(t *testing.T) {
	var manifest []byte
	var mu sync.Mutex
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "GET":
			if strings.Contains(r.URL.Path, "/v1/") {
				fmt.Fprint(w, "wrong")
			} else {
				fmt.Fprint(w, "hello")
			}
		case "PUT":
			mu.Lock()
			defer mu.Unlock()
			manifest, _ = io.ReadAll(r.Body)
		default:
			t.Errorf("unexpected storage request %s", r.Method)
			w.WriteHeader(405)
		}
	}))
	defer origin.Close()
	s := takedownScratch(t)
	ctx := contextkeys.WithTenantAuthenticated(contextkeys.WithTenantID(context.Background(), takedownInstX))
	store, err := s3.New(ctx, s3.Config{Endpoint: origin.URL, Bucket: "sites", ForcePathStyle: true, CreateOnlyUploads: true, AccessKeyID: "test-access", SecretAccessKey: "test-secret"})
	if err != nil {
		t.Fatal(err)
	}
	s = CreateServerWithDeps(ctx, s.db, store, Config{Bucket: "sites"})
	for i := 1; i <= 2; i++ {
		access := hostingpb.SiteAccess_SITE_ACCESS_UNSPECIFIED
		if i == 1 {
			access = hostingpb.SiteAccess_SITE_ACCESS_NOINDEX
		}
		start, err := s.PublishSite(ctx, connect.NewRequest(&hostingpb.PublishSiteRequest{Slug: "sample-app", Access: access, Files: []*hostingpb.FileManifestEntry{{Path: "index.html", SizeBytes: 5, Sha256: fmt.Sprintf("%x", sha256.Sum256([]byte("hello")))}}}))
		if err != nil {
			t.Fatal(err)
		}
		upload := start.Msg.Uploads[0]
		u, err := url.Parse(upload.UploadUrl)
		if err != nil || !strings.Contains(u.Query().Get("X-Amz-SignedHeaders"), "if-none-match") || upload.Headers["If-None-Match"] != "*" {
			t.Error("version upload is not create-only")
		}
		res, err := s.FinalizeSite(ctx, connect.NewRequest(&hostingpb.FinalizeSiteRequest{Slug: start.Msg.Slug, Version: start.Msg.Version, FinalizeToken: start.Msg.FinalizeToken}))
		mu.Lock()
		body := string(manifest)
		mu.Unlock()
		if i == 1 {
			if connect.CodeOf(err) != connect.CodeFailedPrecondition || body != "" {
				t.Fatalf("accepted wrong bytes: %v", err)
			}
		} else if err != nil || res.Msg.Url != "https://sample-app.evs.run" || !strings.Contains(body, "sites/sample-app/v2/index.html") || !strings.Contains(body, `"noindex":true`) {
			t.Fatalf("correct publish failed: %v %s", err, body)
		}
	}
}

// The Worker imports the very same JSON. Catch drift in field names, object
// keys and moderation state even when Go and TypeScript both still compile.
func TestSitesWorkerManifestContract(t *testing.T) {
	b, err := os.ReadFile("../../../../../infra/cloudflare/publish-worker/test/gateway-manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	site := &siteRow{ID: "site-a", Slug: "demo", Status: "active", Access: "noindex", SPAFallback: true, ModerationGeneration: 2}
	files := []siteFileRow{{Path: "index.html", R2Key: hosting.ObjectKey(site.Slug, 1, "index.html"), ContentType: "text/html", SizeBytes: 5}}
	encoded, err := json.Marshal((&Server{}).buildManifest(site, 1, files, false, nil))
	if err != nil {
		t.Fatal(err)
	}
	var got, want any
	if json.Unmarshal(b, &want) != nil || json.Unmarshal(encoded, &got) != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Worker fixture differs from gateway output: %s", encoded)
	}
}
