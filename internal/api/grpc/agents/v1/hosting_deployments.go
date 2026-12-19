package v1

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/hosting/capabilities"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/hosting/scopes"
	"github.com/everstacklabs/everstack/internal/lib/httpcors"
)

const (
	deploymentsVisitPath    = "/v1/hosting/me/visit"
	deploymentsOverviewPath = "/v1/hosting/scopes/overview"
	deploymentsNavPath      = "/v1/hosting/scopes/nav"
)

// registerHostingDeployments adds the Deployments entry routes. The
// "deployments" set is EVS_HOSTING_DEPLOYMENTS_NAV_INSTANCES inside the
// scopes set; with it empty the routes are not registered at all.
func registerHostingDeployments(t *HostingRoutes) {
	add := t.group(HostingRoute{Owner: "deployments", Instances: "deployments", Auth: AuthTenantVerified,
		Handle: (*Server).HandleHostingDeployments})
	add(http.MethodPost, deploymentsVisitPath, "sandboxes.read")
	add(http.MethodGet, deploymentsOverviewPath, "sandboxes.read")
	add(http.MethodGet, deploymentsNavPath, "sandboxes.read")
}

// RegisterHostingDeploymentsCapabilityFor emits deployments_nav only for the
// listed instances. An empty list registers nothing, so every other
// instance keeps the exact capability response it had before.
func (s *Server) RegisterHostingDeploymentsCapabilityFor(instances projects.Instances) {
	if len(instances) == 0 {
		return
	}
	s.HostingCapabilities.ProvideFor("deployments", []string{"deployments_nav"}, instances,
		func(ctx context.Context, in capabilities.Input) (map[string]bool, error) {
			svc := s.hostingScopesFor(in.Tenant)
			on := in.Enabled && in.Access.Read && svc != nil && svc.DeploymentsFor(in.Tenant) &&
				hostingScopeReader(ctx, in.Tenant)
			return map[string]bool{"deployments_nav": on}, nil
		})
}

// RegisterHostingDeploymentsPagesCapabilityFor emits deployments_pages only
// for the pages set, which sits inside the nav set. An empty list registers
// nothing, so every other instance keeps its capability response exactly.
// The registry also denies it without deployments_nav.
func (s *Server) RegisterHostingDeploymentsPagesCapabilityFor(instances projects.Instances) {
	if len(instances) == 0 {
		return
	}
	s.HostingCapabilities.ProvideFor("deployments_pages", []string{"deployments_pages"}, instances,
		func(ctx context.Context, in capabilities.Input) (map[string]bool, error) {
			svc := s.hostingScopesFor(in.Tenant)
			on := in.Enabled && in.Access.Read && svc != nil && svc.PagesFor(in.Tenant) &&
				hostingScopeReader(ctx, in.Tenant)
			return map[string]bool{"deployments_pages": on}, nil
		})
}

// deploymentsCaller is the verified decision of a dashboard person. Its
// PlatformUserID keys what is kept for them and never comes from the request.
func deploymentsCaller(ctx context.Context, tenant string) entryaccess.Decision {
	d, ok := entryaccess.RequestDecision(ctx)
	if !ok {
		return entryaccess.Decision{}
	}
	if d, ok = d.AwaitVerified(ctx, tenant); !ok {
		return entryaccess.Decision{}
	}
	return d
}

// deploymentsRange reads the one query the routes accept: the overview's
// time range, spelled exactly window=6h, window=24h or window=7d. The query
// is compared as raw text, so a repeat, an empty value, an encoded key or
// any other parameter is refused. The visit and the nav take no query.
func deploymentsRange(r *http.Request) (scopes.Range, bool) {
	raw := r.URL.RawQuery
	if raw == "" {
		return scopes.Range24h, true
	}
	if r.URL.Path != deploymentsOverviewPath {
		return "", false
	}
	value, found := strings.CutPrefix(raw, "window=")
	if !found {
		return "", false
	}
	return scopes.ParseRange(value)
}

type deploymentsVisit struct {
	LastVisit *time.Time `json:"last_visit"`
}

// HandleHostingDeployments serves the visit, the entry cards and the nav
// counts for one person. Responses are per caller and never cached. An
// instance outside the set gets master's unregistered-route 404, headers
// included, so no-store is set only after that gate.
func (s *Server) HandleHostingDeployments(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	tenant, ok := s.requireVerifiedTenantHTTP(w, r)
	if !ok {
		return
	}
	svc := s.hostingScopesFor(tenant)
	if svc == nil || !svc.DeploymentsFor(tenant) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	// The visit is a cookie-authenticated write like every console POST:
	// a cross-site page may not move a person's last visit.
	if status, msg := hostingOrigins.CookieWriteRejection(r, httpcors.WriteGuardOptions{RequireJSON: true}); status != 0 {
		writeJSONError(w, status, msg)
		return
	}
	if !hostingScopeReader(ctx, tenant) {
		writeJSONError(w, http.StatusForbidden, "hosting access denied")
		return
	}
	caller := deploymentsCaller(ctx, tenant)
	person := caller.PlatformUserID
	if person == "" {
		writeJSONError(w, http.StatusForbidden, "hosting access denied")
		return
	}
	if err := s.meantFor(r, caller); err != nil {
		writeMeantForError(w, err)
		return
	}
	span, ok := deploymentsRange(r)
	if !ok || r.ContentLength > 0 || len(r.TransferEncoding) != 0 {
		writeHostingError(w, projects.ErrInvalid)
		return
	}
	var (
		out any
		err error
	)
	switch r.URL.Path {
	case deploymentsVisitPath:
		var last *time.Time
		last, err = svc.Visit(ctx, tenant, person)
		out = deploymentsVisit{LastVisit: last}
	case deploymentsOverviewPath:
		out, err = svc.OverviewIn(s.scopeBucketCell(ctx, r, tenant), tenant, person, span)
	case deploymentsNavPath:
		out, err = svc.NavCounts(s.scopeBucketCell(ctx, r, tenant), tenant, person)
	default:
		http.NotFound(w, r)
		return
	}
	switch {
	case err == nil && ctx.Err() == nil:
		writeHostingJSON(w, out)
	case errors.Is(err, scopes.ErrNotFound):
		writeJSONError(w, http.StatusNotFound, scopes.ErrNotFound.Error())
	default:
		writeJSONError(w, http.StatusServiceUnavailable, "hosting unavailable")
	}
}
