package projects_test

import (
	"testing"

	"github.com/everstacklabs/everstack/internal/hosting/producttest"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/stretchr/testify/require"
)

func siteComponent(t *testing.T, env projects.Environment, id string) projects.Component {
	t.Helper()
	for _, c := range env.Components {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("component %s not in map", id)
	return projects.Component{}
}

func TestProductReadsShowOnlyReadableLiveSites(t *testing.T) {
	f := siteFixture(t)
	ctx := f.Owner
	a := f.Project(t, f.Instance, "alpha")
	placed := f.Site(t, f.Instance, "placed")
	loose := f.Site(t, f.Instance, "loose")
	f.Site(t, f.Sibling, "sibling")
	f.Site(t, f.Org, "organization")
	f.DB.MustExec(`UPDATE sites SET current_version=3,file_count=2,total_bytes=10,last_published_at=now() WHERE id=$1`, placed)
	p, err := f.Products.Place(ctx, a, producttest.Placement(placed))
	require.NoError(t, err)
	access, err := f.Products.Authorize(ctx, f.Instance)
	require.NoError(t, err)
	require.True(t, access.Read("site"))
	require.True(t, access.Place("site"))

	legacy, err := f.Environment(ctx, f.Instance, "alpha", "production")
	require.NoError(t, err)
	require.Empty(t, legacy.Components, "the original map keeps its closed set of kinds")

	env, err := f.EnvironmentWithProducts(ctx, f.Instance, "alpha", "production", "", access)
	require.NoError(t, err)
	require.Len(t, env.Components, 1)
	c := siteComponent(t, env, p.ComponentID)
	require.Equal(t, "site", c.Kind)
	require.Equal(t, "placed", c.Placement)
	require.Equal(t, p.PlacementID, c.PlacementID)
	require.Equal(t, placed, c.ProductID)
	require.Empty(t, c.BucketID)
	site, ok := c.Product.(projects.SiteProduct)
	require.True(t, ok)
	require.Equal(t, "placed", site.Slug)
	require.Equal(t, "active", site.Status)
	require.Equal(t, int32(3), *site.CurrentVersion)
	require.Empty(t, site.URL, "no URL without a servable manifest and a URL builder")
	require.NotEmpty(t, env.Activity)
	require.Equal(t, "site", env.Activity[0].ResourceKind)
	require.Equal(t, "resource_added", env.Activity[0].Action)

	dir, err := f.DirectoryWithProducts(ctx, f.Instance, "", "", access)
	require.NoError(t, err)
	require.Equal(t, []projects.DirectoryEntry{{ProjectID: a.Project, ProjectSlug: "alpha", Slug: "website", Name: "Website",
		Kind: "site", ComponentID: p.ComponentID, TargetID: placed}}, dir.Services)
	legacyDir, err := f.Directory(ctx, f.Instance, "")
	require.NoError(t, err)
	require.Empty(t, legacyDir.Services)

	inv, err := f.UnplacedWithProducts(ctx, f.Instance, "", access)
	require.NoError(t, err)
	require.Len(t, inv.Resources, 1, "placed, sibling and organization sites are not unplaced here")
	require.Equal(t, loose, inv.Resources[0].ID)
	require.Equal(t, "site", inv.Resources[0].Kind)
	require.Equal(t, "loose", inv.Resources[0].Name)
	require.Equal(t, "active", inv.Resources[0].Status)
	require.Equal(t, "loose", inv.Resources[0].Product.(projects.SiteProduct).Slug)
	inv, err = f.UnplacedWithProducts(ctx, f.Instance, "site/"+loose, access)
	require.NoError(t, err)
	require.Empty(t, inv.Resources)
	_, err = f.UnplacedWithProducts(ctx, f.Instance, "site/not-a-uuid", access)
	require.ErrorIs(t, err, projects.ErrInvalid)
	legacyInv, err := f.Unplaced(ctx, f.Instance, "")
	require.NoError(t, err)
	require.Empty(t, legacyInv.Resources)

	// A replacement with the same ID is not the placed incarnation.
	f.DB.MustExec(`UPDATE sites SET created_at=created_at+interval '1 hour' WHERE id=$1`, placed)
	env, err = f.EnvironmentWithProducts(ctx, f.Instance, "alpha", "production", "", access)
	require.NoError(t, err)
	c = siteComponent(t, env, p.ComponentID)
	require.Equal(t, "missing", c.Placement)
	require.Empty(t, c.ProductID)
	require.Nil(t, c.Product)
	require.Equal(t, p.PlacementID, c.PlacementID)
	dir, err = f.DirectoryWithProducts(ctx, f.Instance, "", "", access)
	require.NoError(t, err)
	require.Empty(t, dir.Services)
	inv, err = f.UnplacedWithProducts(ctx, f.Instance, "", access)
	require.NoError(t, err)
	require.Len(t, inv.Resources, 1, "a grouped ID is never offered again")

	// Without Sites read there is no native view and no expanded read.
	reader := producttest.Restrict(t, ctx, "owner", "sites.read")
	none, err := f.Products.Authorize(reader, f.Instance)
	require.NoError(t, err)
	require.False(t, none.Any())
	_, err = f.EnvironmentWithProducts(reader, f.Instance, "alpha", "production", "", none)
	require.ErrorIs(t, err, projects.ErrForbidden)
	_, err = f.UnplacedWithProducts(reader, f.Instance, "", none)
	require.ErrorIs(t, err, projects.ErrForbidden)

	// Access is bound to its instance. The sibling's own project is foreign here.
	f.Project(t, f.Sibling, "sibling-project")
	_, err = f.EnvironmentWithProducts(ctx, f.Sibling, "sibling-project", "production", "", access)
	require.ErrorIs(t, err, projects.ErrForbidden)
	_, err = f.EnvironmentWithProducts(ctx, f.Instance, "sibling-project", "production", "", access)
	require.ErrorIs(t, err, projects.ErrNotFound)

	// Members read the same projection without placement rights.
	member := producttest.Restrict(t, ctx, "member")
	readOnly, err := f.Products.Authorize(member, f.Instance)
	require.NoError(t, err)
	require.True(t, readOnly.Read("site"))
	require.False(t, readOnly.Place("site"))
}
