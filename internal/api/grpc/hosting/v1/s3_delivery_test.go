package v1

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/hosting"
	keys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/storage/s3"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/hosting/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/hosting/v1/hostingconnect"
)

// Run against a disposable loopback S3 emulator with an empty "sites" bucket.
// This exercises real Connect serialization, signed HTTP PUTs, verification,
// rollback and pointer reads. Authentication is supplied by the test harness.
func TestPGSiteS3Delivery(t *testing.T) {
	endpoint := os.Getenv("EVS_TEST_SITES_S3_URL")
	if endpoint == "" {
		t.Skip("set EVS_TEST_SITES_S3_URL for the local S3 integration test")
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() != "127.0.0.1" || u.Scheme != "http" {
		t.Fatal("expected loopback S3 test origin")
	}
	ctx := t.Context()
	s := takedownScratch(t)
	store, err := s3.New(ctx, s3.Config{Endpoint: endpoint, Region: "us-east-1", Bucket: "sites", ForcePathStyle: true, CreateOnlyUploads: true, AccessKeyID: "test-access", SecretAccessKey: "test-secret"})
	if err != nil {
		t.Fatal(err)
	}
	s = CreateServerWithDeps(ctx, s.db, store, Config{Bucket: "sites", BaseDomain: "example.test"})
	_, handler := s.RegisterConnectServer()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(w, r.WithContext(keys.WithTenantAuthenticated(keys.WithTenantID(r.Context(), takedownInstX))))
	}))
	defer server.Close()
	client := hostingconnect.NewSitesServiceClient(server.Client(), server.URL)
	slug := "local-delivery"
	read := func(ctx context.Context, key string) string {
		obj, err := store.Get(ctx, "sites", key)
		if err != nil {
			t.Fatal(err)
		}
		defer obj.Body.Close()
		body, err := io.ReadAll(obj.Body)
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
	check := func(version int32, text string) {
		var m hosting.Manifest
		if err := json.Unmarshal([]byte(read(ctx, hosting.ManifestKey(slug))), &m); err != nil {
			t.Fatal(err)
		}
		if m.Version != version || !m.NoIndex || !m.SPAFallback || read(ctx, m.Files["/index.html"].Key) != text {
			t.Fatal("incorrect public manifest", m)
		}
	}
	if os.Getenv("EVS_TEST_SITES_DASHBOARD") == "1" {
		cmd := exec.CommandContext(ctx, "node_modules/.bin/vitest", "run", "src/server/site-delivery.integration.test.ts")
		cmd.Dir = "../../../../../apps/admin"
		cmd.Env = append(os.Environ(), "EVS_TEST_SITES_GATEWAY="+server.URL, "VITE_API_BASE_URL="+server.URL, "VITE_CONNECT_BASE_PATH=")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("dashboard integration: %v\n%s", err, output)
		}
		t.Log("dashboard upload, redeploy, history, restore and removal passed")
		slug = "dashboard-delivery"
		check(1, "first build")
		if css := read(ctx, "sites/"+slug+"/v1/css/style.css"); css != "body{}" {
			t.Fatal("missing nested asset")
		}
		if _, err := client.DeleteSite(ctx, connect.NewRequest(&pb.DeleteSiteRequest{Slug: slug})); err != nil {
			t.Fatal(err)
		}
		slug = "local-delivery"
	}
	for i, text := range []string{"first build", "second build"} {
		pub, err := client.PublishSite(ctx, connect.NewRequest(&pb.PublishSiteRequest{Slug: slug, CreateOnly: i == 0, SpaFallback: true, Access: pb.SiteAccess_SITE_ACCESS_NOINDEX, Files: []*pb.FileManifestEntry{{Path: "index.html", SizeBytes: int64(len(text)), ContentType: "text/html", Sha256: fmt.Sprintf("%x", sha256.Sum256([]byte(text)))}}}))
		if err != nil {
			t.Fatal(err)
		}
		upload := pub.Msg.Uploads[0]
		for _, want := range []int{200, 412} {
			req, err := http.NewRequestWithContext(ctx, "PUT", upload.UploadUrl, strings.NewReader(text))
			if err != nil {
				t.Fatal("bad upload URL")
			}
			for k, v := range upload.Headers {
				req.Header.Set(k, v)
			}
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal("object upload failed")
			}
			res.Body.Close()
			if res.StatusCode != want {
				t.Fatalf("PUT got %d, want %d", res.StatusCode, want)
			}
		}
		_, err = client.FinalizeSite(ctx, connect.NewRequest(&pb.FinalizeSiteRequest{Slug: slug, Version: pub.Msg.Version, FinalizeToken: pub.Msg.FinalizeToken}))
		if err != nil {
			t.Fatal(err)
		}
		check(int32(i+1), text)
	}
	history, err := client.ListSiteVersions(ctx, connect.NewRequest(&pb.ListSiteVersionsRequest{Slug: slug}))
	if err != nil || len(history.Msg.Versions) != 2 {
		t.Fatal("version history", err)
	}
	if _, err = client.RollbackSite(ctx, connect.NewRequest(&pb.RollbackSiteRequest{Slug: slug, Version: 1, ExpectedCurrentVersion: 2})); err != nil {
		t.Fatal(err)
	}
	check(1, "first build")
	if _, err = client.DeleteSiteVersion(ctx, connect.NewRequest(&pb.DeleteSiteVersionRequest{Slug: slug, Version: 2})); err != nil {
		t.Fatal(err)
	}
	if _, err = client.DeleteSite(ctx, connect.NewRequest(&pb.DeleteSiteRequest{Slug: slug})); err != nil {
		t.Fatal(err)
	}
	if objects, err := store.List(ctx, "sites", "sites/"+slug+"/"); err != nil || len(objects) != 0 {
		t.Fatal("site objects left after delete", err)
	}
}
