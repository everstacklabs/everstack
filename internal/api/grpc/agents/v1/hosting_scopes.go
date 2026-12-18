package v1

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/hosting/buckets"
	"github.com/everstacklabs/everstack/internal/hosting/capabilities"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/hosting/scopes"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/sandbox"
)

const scopesResolvePath = "/v1/hosting/scopes/resolve"

// registerHostingScopes adds the scoped-read routes. The "scopes" instance
// set is EVS_HOSTING_SCOPES_INSTANCES; every other instance gets the
// router's 404 before dispatch, exactly as before.
func registerHostingScopes(t *HostingRoutes) {
	add := t.group(HostingRoute{Owner: "scopes", Instances: "scopes", Auth: AuthTenantVerified, Handle: (*Server).HandleHostingScopes})
	add(http.MethodGet, scopesResolvePath, "sandboxes.read")
	registerHostingScopeReads(t)
}

// SetHostingScopes installs the shared scopes service before serving.
func (s *Server) SetHostingScopes(service *scopes.Service) {
	s.hostingScopes = service
	if s.hostingScopeReads == nil {
		s.hostingScopeReads = newScopeReadState()
	}
}

func (s *Server) hostingScopesFor(tenant string) *scopes.Service {
	host := s.sandboxApps
	if s.hostingScopes == nil || s.hostingScopeReads == nil || !s.hostingScopes.EnabledFor(tenant) || host == nil || host.Projects == nil ||
		!host.Projects.EnabledFor(tenant) || host.CanaryTenant != "" && host.CanaryTenant != tenant {
		return nil
	}
	return s.hostingScopes
}

// hostingScopeReader is the principal check of the build-settings branch's
// hostingLogReader (hosting_log_access.go:39-43 at fffa3e759), copied under
// its own name. projects.Access alone does not refuse agents.
func hostingScopeReader(ctx context.Context, tenant string) bool {
	d, ok := entryaccess.RequestDecision(ctx)
	return ok && d.UserID != "" && entryaccess.HumanPrincipal(d.UserID) && d.UserID == contextkeys.GetAuthenticatedUserID(ctx) &&
		contextkeys.GetTenantID(ctx) == tenant && contextkeys.IsDashboardUser(ctx) && contextkeys.AgentHop(ctx) == 0 &&
		!sandbox.IsAgentSandbox(ctx) && projects.Access(ctx, tenant).Read
}

// HandleHostingScopes resolves a scope named by slugs or ids. A foreign,
// missing, deleted or unreadable scope gets one 404 with one body.
func (s *Server) HandleHostingScopes(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	tenant, ok := s.requireVerifiedTenantHTTP(w, r)
	if !ok {
		return
	}
	svc := s.hostingScopesFor(tenant)
	if r.Method != http.MethodGet || svc == nil {
		http.NotFound(w, r)
		return
	}
	if !hostingScopeReader(ctx, tenant) {
		writeJSONError(w, http.StatusForbidden, "hosting access denied")
		return
	}
	ref, err := parseScopeRef(r)
	if err != nil {
		writeHostingError(w, projects.ErrInvalid)
		return
	}
	resolved, err := svc.Resolve(s.scopeBucketCell(ctx, r, tenant), tenant, ref, scopes.Window{From: time.Now().Add(-time.Hour)})
	switch {
	case err == nil && ctx.Err() == nil:
		writeHostingJSON(w, resolved)
	case errors.Is(err, scopes.ErrNotFound):
		writeJSONError(w, http.StatusNotFound, scopes.ErrNotFound.Error())
	default:
		writeJSONError(w, http.StatusServiceUnavailable, "hosting unavailable")
	}
}

// scopeBucketCell attaches the private bucket cell only after the bucket
// dashboard's own custody check, as the environment map does. Without it,
// buckets are simply not readable at this scope.
func (s *Server) scopeBucketCell(ctx context.Context, r *http.Request, tenant string) context.Context {
	d := s.hostingBucketDashboard(tenant)
	if d == nil {
		return ctx
	}
	if bucketCredentialContext(ctx, r, tenant).Value(rejectedBucketCredential{}) != nil {
		return ctx
	}
	bctx, grant, err := d.Authorize(ctx, tenant)
	if err != nil && !errors.Is(err, buckets.ErrForbidden) && !errors.Is(err, buckets.ErrNotFound) {
		return scopes.WithBucketUnknown(ctx)
	}
	if err != nil || !grant.Read || grant.Cell == "" {
		return ctx
	}
	return scopes.WithBucketCell(bctx, grant.Cell)
}

// parseScopeRef accepts exactly project, env, kind and id, each at most
// once, non-empty and printable. Slugs and ids are resolved on the server.
func parseScopeRef(r *http.Request) (scopes.ScopeRef, error) {
	invalid := projects.ErrInvalid
	raw := r.URL.RawQuery
	if r.ContentLength != 0 || len(r.TransferEncoding) != 0 || len(raw) > 1024 {
		return scopes.ScopeRef{}, invalid
	}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return scopes.ScopeRef{}, invalid
	}
	for key, v := range values {
		switch key {
		case "project", "env", "kind", "id":
		default:
			return scopes.ScopeRef{}, invalid
		}
		if len(v) != 1 || !validScopeValue(v[0]) {
			return scopes.ScopeRef{}, invalid
		}
	}
	return scopes.ScopeRef{Project: values.Get("project"), Environment: values.Get("env"),
		Kind: values.Get("kind"), ID: values.Get("id")}, nil
}

func validScopeValue(v string) bool {
	return v != "" && len(v) <= 255 && utf8.ValidString(v) && strings.IndexFunc(v, unicode.IsControl) < 0
}

// RegisterHostingScopeCapabilitiesFor emits scoped_features only for the
// scopes set. An empty set registers nothing (ProvideFor panics on one), so
// every other instance keeps its capability response exactly.
func (s *Server) RegisterHostingScopeCapabilitiesFor(instances projects.Instances) {
	if len(instances) == 0 {
		return
	}
	s.HostingCapabilities.ProvideFor("scopes", []string{"scoped_features"}, instances, s.hostingScopeCapabilities)
}

// Capabilities only decide whether UI shows. They never make a request safe.
func (s *Server) hostingScopeCapabilities(ctx context.Context, in capabilities.Input) (map[string]bool, error) {
	on := in.Enabled && in.Access.Read && s.hostingScopesFor(in.Tenant) != nil && hostingScopeReader(ctx, in.Tenant)
	return map[string]bool{"scoped_features": on}, nil
}
