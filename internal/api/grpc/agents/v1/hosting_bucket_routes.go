package v1

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/everstacklabs/everstack/internal/api/common"
	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/everstacklabs/everstack/internal/hosting/buckets"
	"github.com/everstacklabs/everstack/internal/hosting/capabilities"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/lib/apikey"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
)

const (
	bucketsPath     = projectPath + "/environments/{environment_id}/buckets"
	bucketPath      = bucketsPath + "/{bucket_id}"
	bucketFilesPath = bucketPath + "/files"
	bucketFilePath  = bucketFilesPath + "/{object_id}"
)

// RegisterHostingBucketRoutes registers only dashboard paths. There is no
// app data plane, app credential or public access path in this slice.
func RegisterHostingBucketRoutes(t *HostingRoutes) {
	add := t.group(HostingRoute{Owner: "buckets", Instances: "projects", Auth: AuthTenantVerified, Handle: (*Server).HandleHostingBuckets})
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
	for _, header := range []string{common.EverstackApiKey, common.LegacyMFApiKey, common.LegacyEverstackApiKey, "X-API-Key"} {
		if len(r.Header.Values(header)) != 0 {
			return context.WithValue(ctx, rejectedBucketCredential{}, true)
		}
	}
	if values := r.Header.Values(common.Authorization); len(values) != 0 {
		token, bearer := strings.CutPrefix(values[0], "Bearer ")
		login, verified := deviceauth.VerifiedLogin(ctx, instance)
		if len(values) != 1 || !bearer || strings.TrimSpace(token) == "" || apikey.HasIssuedKeyPrefix(strings.TrimSpace(token)) ||
			!verified || login.UserID != contextkeys.GetAuthenticatedUserID(ctx) {
			return context.WithValue(ctx, rejectedBucketCredential{}, true)
		}
	}
	return ctx
}

func (s *Server) RegisterHostingBucketCapabilities() {
	s.HostingCapabilities.Provide("buckets", []string{
		"buckets", "can_write_buckets", "can_delete_bucket_files", "can_delete_buckets", "can_link_buckets",
	}, func(ctx context.Context, in capabilities.Input) (map[string]bool, error) {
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
	})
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
	d := s.hostingBucketDashboard(instance)
	if d == nil {
		return nil, projects.ErrInvalid
	}
	if ctx.Value(rejectedBucketCredential{}) != nil {
		return nil, projects.ErrForbidden
	}
	ctx, g, err := d.Authorize(ctx, instance)
	if err != nil {
		return nil, productReadError(err)
	}
	if !g.Read {
		return nil, projects.ErrForbidden
	}
	store := d.ProjectsFor(instance)
	var out any
	switch template {
	case environmentPath:
		var env projects.Environment
		env, err = store.EnvironmentWithBuckets(ctx, instance, vars["project_slug"], vars["environment_slug"], g.Cell)
		out = struct {
			projects.Environment
			BucketLinks []struct{} `json:"bucket_links"`
		}{env, []struct{}{}}
	case projectsPath:
		out, err = store.DirectoryWithBuckets(ctx, instance, after, g.Cell)
	case unplacedPath:
		out, err = store.Unplaced(ctx, instance, after)
	}
	if err != nil {
		return nil, err
	}
	// Overview enrichment can wait for other services. Do not publish a
	// completed response under a revoked or replacement membership.
	_, fresh, err := d.Authorize(ctx, instance)
	if err != nil {
		return nil, productReadError(err)
	}
	if !fresh.Read || fresh.Scope != g.Scope || fresh.Cell != g.Cell {
		return nil, projects.ErrForbidden
	}
	return out, nil
}
