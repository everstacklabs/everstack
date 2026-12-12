package v1

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/hosting"
	keys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/storage"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/hosting/v1"
)

type historyStore struct {
	cleanupObjectStore
	files map[string][]byte
}

func (store *historyStore) Get(_ context.Context, _, key string) (*storage.ObjectReader, error) {
	body, ok := store.files[key]
	if !ok {
		return nil, errors.New("missing")
	}
	return &storage.ObjectReader{Body: io.NopCloser(bytes.NewReader(body))}, nil
}
func versionFixture(t *testing.T) (*Server, *historyStore, context.Context) {
	t.Helper()
	s := takedownScratch(t)
	st := &historyStore{files: map[string][]byte{}}
	s.store = st
	ctx := keys.WithTenantAuthenticated(keys.WithTenantID(t.Context(), takedownInstX))
	for i, text := range []string{"first", "second"} {
		if _, err := s.PublishDirect(ctx, takedownInstX, "history-demo", false, []hosting.DirectFile{{Path: "index.html", Content: []byte(text)}}); err != nil {
			t.Fatal(err)
		}
		st.files[hosting.ObjectKey("history-demo", int32(i+1), "index.html")] = []byte(text)
	}
	return s, st, ctx
}
func restoreRequest() *connect.Request[pb.RollbackSiteRequest] {
	return connect.NewRequest(&pb.RollbackSiteRequest{Slug: "history-demo", Version: 1, ExpectedCurrentVersion: 2})
}
func TestPGSiteVersionRestore(t *testing.T) {
	s, st, ctx := versionFixture(t)
	other := keys.WithTenantAuthenticated(keys.WithTenantID(ctx, takedownOrgB))
	list := connect.NewRequest(&pb.ListSiteVersionsRequest{Slug: "history-demo"})
	if _, err := s.ListSiteVersions(other, list); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatal(err)
	}
	if _, err := s.RollbackSite(other, restoreRequest()); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatal(err)
	}
	if _, err := s.RollbackSite(t.Context(), restoreRequest()); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatal(err)
	}
	if _, err := s.PublishSite(ctx, connect.NewRequest(&pb.PublishSiteRequest{Slug: "history-demo", CreateOnly: true, Files: []*pb.FileManifestEntry{{Path: "index.html", SizeBytes: 1}}})); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatal(err)
	}
	pgscratch.MustExec(t, s.db, `UPDATE sites SET spa_fallback=true,access='noindex',kill_switch=true WHERE slug='history-demo'`)
	if _, err := s.RollbackSite(ctx, restoreRequest()); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatal(err)
	}
	pgscratch.MustExec(t, s.db, `UPDATE sites SET kill_switch=false WHERE slug='history-demo'`)
	var pending string
	if err := s.db.Get(&pending, `INSERT INTO site_versions(site_id,version) SELECT id,3 FROM sites WHERE slug='history-demo' RETURNING id`); err != nil {
		t.Fatal(err)
	}
	st.files["sites/history-demo/v1/index.html"] = []byte("wrong")
	if _, err := s.RollbackSite(ctx, restoreRequest()); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatal(err)
	}
	st.files["sites/history-demo/v1/index.html"] = []byte("first")
	restored, err := s.RollbackSite(ctx, restoreRequest())
	if err != nil {
		t.Fatal(err)
	}
	if site := restored.Msg.Site; site.CurrentVersion != 1 || site.TotalBytes != 5 || !site.SpaFallback || site.Access != pb.SiteAccess_SITE_ACCESS_NOINDEX {
		t.Fatal(site)
	}
	var m hosting.Manifest
	if err = json.Unmarshal(st.putBody[len(st.putBody)-1], &m); err != nil || m.Version != 1 || !m.NoIndex || !m.SPAFallback || m.Files["/index.html"].Key != "sites/history-demo/v1/index.html" {
		t.Fatal(m, err)
	}
	if _, err := s.RollbackSite(ctx, restoreRequest()); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatal(err)
	}
	site, err := s.loadSiteBySlug(ctx, "history-demo")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.activateVersion(ctx, site, pending, 3, nil); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatal("pre-rollback upload superseded restored site", err)
	}
	page, err := s.ListSiteVersions(ctx, list)
	if err != nil || page.Msg.CurrentVersion != 1 || len(page.Msg.Versions) != 2 || page.Msg.Versions[0].Version != 2 {
		t.Fatal(page, err)
	}
	if _, err = s.PublishDirect(ctx, takedownInstX, site.Slug, true, []hosting.DirectFile{{Path: "index.html", Content: []byte("four")}}); err != nil {
		t.Fatal(err)
	}
	page, err = s.ListSiteVersions(ctx, list)
	if err != nil || page.Msg.CurrentVersion != 4 {
		t.Fatal(page, err)
	}
}
func TestPGSiteVersionRetention(t *testing.T) {
	s, st, ctx := versionFixture(t)
	del := connect.NewRequest(&pb.DeleteSiteVersionRequest{Slug: "history-demo", Version: 2})
	if _, err := s.DeleteSiteVersion(ctx, del); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatal("deleted current", err)
	}
	del.Msg.Version = 1
	if _, err := s.DeleteSiteVersion(keys.WithTenantID(ctx, takedownOrgB), del); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatal(err)
	}
	if _, err := s.DeleteSiteVersion(ctx, del); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RollbackSite(ctx, restoreRequest()); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatal(err)
	}
	if n, err := s.ReapStalePending(ctx, 10); err != nil || n != 0 {
		t.Fatal("signed upload window", n, err)
	}
	pgscratch.MustExec(t, s.db, `UPDATE site_versions SET created_at=now()-interval '2 hours'`)
	st.failKey = "sites/history-demo/v1/index.html"
	if _, err := s.ReapStalePending(ctx, 10); err == nil {
		t.Fatal("lost failed deletion")
	}
	list := connect.NewRequest(&pb.ListSiteVersionsRequest{Slug: "history-demo"})
	page, err := s.ListSiteVersions(ctx, list)
	if err != nil || len(page.Msg.Versions) != 2 || !page.Msg.Versions[1].DeletionPending {
		t.Fatal(page, err)
	}
	st.failKey = ""
	if n, err := s.ReapStalePending(ctx, 10); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	page, err = s.ListSiteVersions(ctx, list)
	if err != nil || len(page.Msg.Versions) != 1 || page.Msg.Versions[0].Version != 2 {
		t.Fatal(page, err)
	}
	for _, key := range st.deleted {
		if key != "sites/history-demo/v1/index.html" {
			t.Fatal("wrong object", key)
		}
	}
}
func TestPGSiteManifestRecovery(t *testing.T) {
	s, st, ctx := versionFixture(t)
	if n, err := s.ReconcileSiteManifests(ctx, 10); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	// A failed PUT followed by failed synchronous repair leaves durable work.
	st.putBody = nil
	st.putErrors = []error{errors.New("write failed"), errors.New("repair failed"), errors.New("offline")}
	if _, err := s.RollbackSite(ctx, restoreRequest()); err == nil {
		t.Fatal("reported success")
	}
	if n, err := s.ReconcileSiteManifests(ctx, 10); err == nil || n != 0 {
		t.Fatal(n, err)
	}
	if n, err := s.ReconcileSiteManifests(ctx, 10); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	var m hosting.Manifest
	if err := json.Unmarshal(st.putBody[len(st.putBody)-1], &m); err != nil || m.Version != 2 {
		t.Fatal(m, err)
	}
	if n, err := s.ReconcileSiteManifests(ctx, 10); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	// Simulate loss after the external write. An intervening moderation action wins.
	pgscratch.MustExec(t, s.db, `UPDATE sites SET kill_switch=true,manifest_repair_at=now() WHERE slug='history-demo'`)
	if n, err := s.ReconcileSiteManifests(ctx, 10); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if err := json.Unmarshal(st.putBody[len(st.putBody)-1], &m); err != nil || m.Status == "active" {
		t.Fatal(m, err)
	}
}

func TestPGVersionCursorAndCleanupIdentity(t *testing.T) {
	s, store, ctx := versionFixture(t)
	pgscratch.MustExec(t, s.db, `INSERT INTO site_versions(site_id,version,status,finalized_at)
 SELECT id,generate_series(3,27),'finalized',now() FROM sites WHERE slug='history-demo'`)
	req := connect.NewRequest(&pb.ListSiteVersionsRequest{Slug: "history-demo"})
	first, err := s.ListSiteVersions(ctx, req)
	if err != nil || len(first.Msg.Versions) != 25 || first.Msg.NextBeforeVersion != 3 {
		t.Fatal(first, err)
	}
	req.Msg.BeforeVersion = first.Msg.NextBeforeVersion
	last, err := s.ListSiteVersions(ctx, req)
	if err != nil || len(last.Msg.Versions) != 2 || last.Msg.Versions[0].Version != 2 || last.Msg.NextBeforeVersion != 0 {
		t.Fatal(last, err)
	}
	// Another reaper already deleted the original version 28. This candidate
	// must leave the new upload with the same number intact.
	pgscratch.MustExec(t, s.db, `INSERT INTO site_versions(site_id,version) SELECT id,28 FROM sites WHERE slug='history-demo'`)
	if err = s.cleanupVersionLocked(ctx, "history-demo", 28, "previous-id"); err != nil {
		t.Fatal(err)
	}
	var remaining int
	if err = s.db.Get(&remaining, `SELECT count(*) FROM site_versions WHERE version=28`); err != nil || remaining != 1 || len(store.deleted) != 0 {
		t.Fatal(remaining, err)
	}
}
