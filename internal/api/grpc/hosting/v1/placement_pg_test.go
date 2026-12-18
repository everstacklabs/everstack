package v1

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/hosting"
	"github.com/everstacklabs/everstack/internal/hosting/producttest"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	keys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/hosting/v1"
	"github.com/stretchr/testify/require"
)

func placedSitesServer(t *testing.T, f *producttest.Fixture) (*Server, *historyStore) {
	t.Helper()
	st := &historyStore{files: map[string][]byte{}}
	return &Server{db: f.DB, store: st, cfg: Config{Bucket: "sites", BaseDomain: "example.test"}, purger: hosting.NoopPurger{}}, st
}

func publishTwice(t *testing.T, s *Server, st *historyStore, ctx context.Context, instance, slug string) {
	t.Helper()
	for i, text := range []string{"first", "second"} {
		_, err := s.PublishDirect(ctx, instance, slug, false, []hosting.DirectFile{{Path: "index.html", Content: []byte(text)}})
		require.NoError(t, err)
		st.files[hosting.ObjectKey(slug, int32(i+1), "index.html")] = []byte(text)
	}
}

func requirePlacementRefusal(t *testing.T, err error) {
	t.Helper()
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err), "%v", err)
	require.True(t, IsProductionPlacement(err), "%v", err)
}

// A placed site refuses every owned write from an API key or agent and
// accepts the same writes from an owner. Other sites and disabled gateways
// behave exactly as before.
func TestPGPlacedSiteWritesNeedProductionAuthority(t *testing.T) {
	f := producttest.New(t)
	s, st := placedSitesServer(t, f)
	require.NoError(t, s.RegisterSitePlacements(f.Products, f.Instances))
	require.Error(t, s.RegisterSitePlacements(f.Products, f.Instances), "registers once")
	machine := keys.WithAPIKeyID(keys.WithTenantAuthenticated(keys.WithTenantID(context.Background(), f.Instance)), "key")
	publishTwice(t, s, st, machine, f.Instance, "placed")
	publishTwice(t, s, st, machine, f.Instance, "loose")
	site, err := s.loadSiteBySlug(machine, "placed")
	require.NoError(t, err)
	a := f.Project(t, f.Instance, "alpha")
	_, err = f.Products.Place(f.Owner, a, producttest.Placement(site.ID))
	require.NoError(t, err)

	update := func() *connect.Request[pb.UpdateSiteRequest] {
		spa := true
		return connect.NewRequest(&pb.UpdateSiteRequest{Slug: "placed", SpaFallback: &spa})
	}
	rollback := connect.NewRequest(&pb.RollbackSiteRequest{Slug: "placed", Version: 1, ExpectedCurrentVersion: 2})
	retire := connect.NewRequest(&pb.DeleteSiteVersionRequest{Slug: "placed", Version: 1})
	remove := connect.NewRequest(&pb.DeleteSiteRequest{Slug: "placed"})

	_, err = s.UpdateSite(machine, update())
	requirePlacementRefusal(t, err)
	_, err = s.RollbackSite(machine, rollback)
	requirePlacementRefusal(t, err)
	_, err = s.DeleteSiteVersion(machine, retire)
	requirePlacementRefusal(t, err)
	_, err = s.DeleteSite(machine, remove)
	requirePlacementRefusal(t, err)
	_, err = s.PublishDirect(machine, f.Instance, "placed", false, []hosting.DirectFile{{Path: "index.html", Content: []byte("third")}})
	requirePlacementRefusal(t, err)
	_, err = s.PublishSite(machine, connect.NewRequest(&pb.PublishSiteRequest{Slug: "placed", Files: []*pb.FileManifestEntry{{Path: "index.html", SizeBytes: 1}}}))
	requirePlacementRefusal(t, err)
	// A version reserved before placement cannot be activated afterwards.
	var pending string
	require.NoError(t, f.DB.Get(&pending, `INSERT INTO site_versions(site_id,version) VALUES ($1,9) RETURNING id`, site.ID))
	_, _, err = s.activateVersion(machine, site, pending, 9, nil)
	requirePlacementRefusal(t, err)
	var current int32
	require.NoError(t, f.DB.Get(&current, `SELECT current_version FROM sites WHERE id=$1 AND status='active' AND NOT spa_fallback`, site.ID))
	require.Equal(t, int32(2), current)

	// A member and an admin without Sites write are refused too.
	for _, denied := range []context.Context{
		producttest.Restrict(t, f.Owner, "member"), producttest.Restrict(t, f.Owner, "admin", "sites.write"),
		keys.WithAgentHop(f.Owner, 1),
	} {
		_, err = s.UpdateSite(denied, update())
		requirePlacementRefusal(t, err)
	}

	// An unplaced site of the same instance is unaffected.
	_, err = s.UpdateSite(machine, connect.NewRequest(&pb.UpdateSiteRequest{Slug: "loose"}))
	require.NoError(t, err)

	// The owner keeps full control from the dashboard.
	_, err = s.UpdateSite(f.Owner, update())
	require.NoError(t, err)
	_, err = s.RollbackSite(f.Owner, rollback)
	require.NoError(t, err)
	_, err = s.DeleteSiteVersion(f.Owner, connect.NewRequest(&pb.DeleteSiteVersionRequest{Slug: "placed", Version: 2}))
	require.NoError(t, err)
	_, err = s.DeleteSite(f.Owner, remove)
	require.NoError(t, err)

	// The placement remains as a missing card, offering detach only.
	access, err := f.Products.Authorize(f.Owner, f.Instance)
	require.NoError(t, err)
	env, err := f.EnvironmentWithProducts(f.Owner, f.Instance, "alpha", "production", "", access)
	require.NoError(t, err)
	require.Len(t, env.Components, 1)
	require.Equal(t, "missing", env.Components[0].Placement)
}

func TestPGSiteWritesUnchangedWithoutPlacement(t *testing.T) {
	f := producttest.New(t)
	s, st := placedSitesServer(t, f)
	require.NoError(t, f.Products.RegisterSites(f.DB, f.Instances, nil))
	machine := keys.WithAPIKeyID(keys.WithTenantAuthenticated(keys.WithTenantID(context.Background(), f.Instance)), "key")
	publishTwice(t, s, st, machine, f.Instance, "placed")
	site, err := s.loadSiteBySlug(machine, "placed")
	require.NoError(t, err)
	_, err = f.Products.Place(f.Owner, f.Project(t, f.Instance, "alpha"), producttest.Placement(site.ID))
	require.NoError(t, err)
	// This server never installed the check, as on a gateway with the switch off.
	spa := true
	_, err = s.UpdateSite(machine, connect.NewRequest(&pb.UpdateSiteRequest{Slug: "placed", SpaFallback: &spa}))
	require.NoError(t, err)
	require.Error(t, (&Server{}).RegisterSitePlacements(f.Products, projects.Instances{f.Instance: {}}))
}
