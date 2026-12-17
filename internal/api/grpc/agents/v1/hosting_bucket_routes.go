package v1

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/everstacklabs/everstack/internal/hosting/authority"
	"github.com/everstacklabs/everstack/internal/hosting/buckets"
	"github.com/everstacklabs/everstack/internal/hosting/capabilities"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
)

const (
	bucketsPath     = projectPath + "/environments/{environment_id}/buckets"
	bucketPath      = bucketsPath + "/{bucket_id}"
	bucketFilesPath = bucketPath + "/files"
	bucketFilePath  = bucketFilesPath + "/{object_id}"
)

// RegisterHostingBucketRoutes registers only dashboard paths. There is no
// app data plane, app credential or public access path in this slice. The
// "buckets" instance set is the exact EVS_HOSTING_BUCKETS_INSTANCES list, so
// every other instance gets the router's 404, exactly as before.
func RegisterHostingBucketRoutes(t *HostingRoutes) {
	add := t.group(HostingRoute{Owner: "buckets", Instances: "buckets", Auth: AuthTenantVerified, Handle: (*Server).HandleHostingBuckets})
	add("POST", bucketsPath, "storage.write")
	add("GET", bucketPath, "storage.read")
	add("DELETE", bucketPath, "storage.delete")
	add("GET", bucketFilesPath, "storage.read")
	add("PUT", bucketFilesPath, "storage.write")
	add("GET", bucketFilePath, "storage.read")
	add("DELETE", bucketFilePath, "storage.delete")
}

func (s *Server) hostingBucketDashboard(instance string) *buckets.Dashboard {
	host := s.sandboxApps
	if host == nil || host.Projects == nil || host.CanaryTenant != "" && host.CanaryTenant != instance ||
		s.HostingBuckets.ProjectsFor(instance) != host.Projects {
		return nil
	}
	return s.HostingBuckets
}

// Reject mixed credentials even if an outer layer selected a valid cookie.
// A bearer is accepted only with the identity installed by device auth.
// Keep this marker local to bucket features on shared project endpoints.
type rejectedBucketCredential struct{}

func bucketCredentialContext(ctx context.Context, r *http.Request, instance string) context.Context {
	if !authority.HumanHeaders(ctx, r.Header, instance) {
		return context.WithValue(ctx, rejectedBucketCredential{}, true)
	}
	return ctx
}

var bucketCapabilityKeys = []string{
	"buckets", "can_write_buckets", "can_delete_bucket_files", "can_delete_buckets", "can_link_buckets",
}

func (s *Server) RegisterHostingBucketCapabilities() {
	s.HostingCapabilities.Provide("buckets", bucketCapabilityKeys, s.bucketCapabilities)
}

// RegisterHostingBucketCapabilitiesFor emits the bucket keys only for the
// listed instances. An empty list registers nothing, so every instance keeps
// the exact capability response it had before buckets existed.
func (s *Server) RegisterHostingBucketCapabilitiesFor(instances projects.Instances) {
	if len(instances) == 0 {
		return
	}
	s.HostingCapabilities.ProvideFor("buckets", bucketCapabilityKeys, instances, s.bucketCapabilities)
}

func (s *Server) bucketCapabilities(ctx context.Context, in capabilities.Input) (map[string]bool, error) {
	d := s.hostingBucketDashboard(in.Tenant)
	if !in.Enabled || !in.Access.Read || d == nil || ctx.Value(rejectedBucketCredential{}) != nil {
		return nil, nil
	}
	_, g, err := d.Authorize(ctx, in.Tenant)
	if err != nil {
		return nil, err
	}
	return map[string]bool{
		"buckets":                 g.Read,
		"can_write_buckets":       in.Access.Production && g.Write,
		"can_delete_bucket_files": in.Access.Production && g.DeleteFiles,
		"can_delete_buckets":      in.Access.Production && in.Access.Delete && g.DeleteBuckets,
		"can_link_buckets":        false,
	}, nil
}

func productReadError(err error) error {
	switch {
	case errors.Is(err, buckets.ErrNotFound):
		return projects.ErrNotFound
	case errors.Is(err, buckets.ErrForbidden):
		return projects.ErrForbidden
	default:
		return err
	}
}

// Product reads are opt-in. Legacy clients have a closed kind enum and must
// not receive even the activity of a bucket. An empty inventory expansion is
// valid because private buckets are always placed at creation.
func (s *Server) readHostingProducts(ctx context.Context, instance, template string, vars map[string]string, q url.Values) (any, error) {
	if len(q["include"]) != 1 || q.Get("include") != "products" {
		return nil, projects.ErrInvalid
	}
	q.Del("include")
	after := q.Get("after")
	if template != environmentPath {
		q.Del("after")
	}
	if template == projectsPath && len(q["view"]) == 1 && q.Get("view") == "services" {
		q.Del("view")
	} else if template != environmentPath && template != unplacedPath {
		return nil, projects.ErrInvalid
	}
	if len(q) != 0 {
		return nil, projects.ErrInvalid
	}
	d, products := s.hostingBucketDashboard(instance), s.hostingProducts(instance)
	if d == nil && products == nil {
		return nil, projects.ErrInvalid
	}
	if ctx.Value(rejectedBucketCredential{}) != nil {
		return nil, projects.ErrForbidden
	}
	// Either view is enough. A caller without the other one reads without
	// it, but an unavailable check never silently narrows the page.
	var g buckets.Grant
	if d != nil {
		bctx, grant, err := d.Authorize(ctx, instance)
		switch {
		case err == nil && grant.Read:
			ctx, g = bctx, grant
		case products == nil && err != nil:
			return nil, productReadError(err)
		case products == nil:
			return nil, projects.ErrForbidden
		case err != nil && !bucketAbsent(err):
			return nil, productReadError(err)
		}
	}
	var access projects.ProductAccess
	if products != nil {
		var err error
		access, err = products.Authorize(ctx, instance)
		if err != nil && (g.Cell == "" || !errors.Is(err, projects.ErrForbidden) && !errors.Is(err, projects.ErrNotFound)) {
			return nil, err
		}
	}
	if g.Cell == "" && !access.Any() {
		return nil, projects.ErrForbidden
	}
	store := s.sandboxApps.Projects.For(instance)
	if store == nil || d != nil && g.Cell != "" && d.ProjectsFor(instance) != store {
		return nil, projects.ErrNotFound
	}
	var out any
	var err error
	switch template {
	case environmentPath:
		var env projects.Environment
		env, err = store.EnvironmentWithProducts(ctx, instance, vars["project_slug"], vars["environment_slug"], g.Cell, access)
		out = struct {
			projects.Environment
			BucketLinks []struct{} `json:"bucket_links"`
		}{env, []struct{}{}}
	case projectsPath:
		out, err = store.DirectoryWithProducts(ctx, instance, after, g.Cell, access)
	case unplacedPath:
		if access.Any() {
			out, err = store.UnplacedWithProducts(ctx, instance, after, access)
		} else {
			out, err = store.Unplaced(ctx, instance, after)
		}
	}
	if err != nil {
		return nil, err
	}
	// Overview enrichment can wait for other services. Do not publish a
	// completed response under a revoked or replacement membership.
	if g.Cell != "" {
		_, fresh, err := d.Authorize(ctx, instance)
		if err != nil {
			return nil, productReadError(err)
		}
		if !fresh.Read || fresh.Scope != g.Scope || fresh.Cell != g.Cell {
			return nil, projects.ErrForbidden
		}
	}
	if err := access.Recheck(ctx); err != nil {
		return nil, err
	}
	return out, nil
}
