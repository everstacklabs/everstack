package v1

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/hosting/usage"
	"github.com/gorilla/mux"
	"github.com/jmoiron/sqlx"
)

const (
	usagePath        = "/v1/hosting/usage"
	projectUsagePath = projectPath + "/usage"
)

func registerHostingUsage(t *HostingRoutes) {
	add := t.group(HostingRoute{Owner: "usage", Instances: "usage", Auth: AuthTenantVerified, Handle: (*Server).HandleHostingUsage})
	add(http.MethodGet, usagePath, "sandboxes.read")
	add(http.MethodGet, projectUsagePath, "sandboxes.read")
}

type hostingUsageReader struct {
	ledger   *usage.Ledger
	accounts *sqlx.DB
}

// SetHostingUsage installs the shared ledger before serving. The accounts
// primary is optional and only used to confirm current shared allowances.
func (s *Server) SetHostingUsage(ledger *usage.Ledger, accountsPrimary *sqlx.DB) {
	s.hostingUsage = hostingUsageReader{ledger: ledger, accounts: accountsPrimary}
}

func (s *Server) HostingUsageEnabled(tenant string) bool {
	host := s.sandboxApps
	return host != nil && (host.CanaryTenant == "" || host.CanaryTenant == tenant) &&
		host.Projects.EnabledFor(tenant) && s.hostingUsage.ledger.EnabledFor(tenant)
}

func (s *Server) HandleHostingUsage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	tenant, ok := s.requireVerifiedTenantHTTP(w, r.WithContext(ctx))
	if !ok {
		return
	}
	route := mux.CurrentRoute(r)
	if r.Method != http.MethodGet || route == nil || !s.HostingUsageEnabled(tenant) {
		http.NotFound(w, r)
		return
	}
	template, err := route.GetPathTemplate()
	if err != nil || template != usagePath && template != projectUsagePath {
		http.NotFound(w, r)
		return
	}
	access := projects.Access(ctx, tenant)
	d, _ := entryaccess.RequestDecision(ctx)
	d, verified := d.AwaitVerified(ctx, tenant)
	if !access.Read || !verified {
		writeJSONError(w, http.StatusForbidden, "hosting access denied")
		return
	}
	req, err := parseUsageRequest(r, template)
	if err != nil {
		writeHostingError(w, err)
		return
	}
	result, err := s.readHostingUsage(ctx, tenant, d, access, req)
	switch {
	case err == nil && ctx.Err() == nil:
		writeHostingJSON(w, result)
	case errors.Is(err, errUsageChanged):
		writeJSONError(w, http.StatusConflict, "usage changed, reload the report")
	case errors.Is(err, projects.ErrInvalid), errors.Is(err, projects.ErrNotFound), errors.Is(err, projects.ErrForbidden):
		writeHostingError(w, err)
	default:
		writeJSONError(w, http.StatusServiceUnavailable, "hosting unavailable")
	}
}

type usageRequest struct {
	query      usage.Query
	after      string
	totalsOnly bool
}

func parseUsageRequest(r *http.Request, template string) (usageRequest, error) {
	invalid := projects.ErrInvalid
	raw := r.URL.RawQuery
	if r.ContentLength != 0 || len(r.TransferEncoding) != 0 || len(r.URL.Path) > 2048 ||
		len(r.URL.EscapedPath()) > 2048 || len(raw) > 1024 {
		return usageRequest{}, invalid
	}
	if template == usagePath {
		if raw != "" {
			return usageRequest{}, invalid
		}
		return usageRequest{}, nil
	}
	id := mux.Vars(r)["project_id"]
	values, err := url.ParseQuery(raw)
	if err != nil || id == "" || strings.Contains(raw, "&&") || strings.HasPrefix(raw, "&") || strings.HasSuffix(raw, "&") {
		return usageRequest{}, invalid
	}
	for key, v := range values {
		if len(v) != 1 || v[0] == "" {
			return usageRequest{}, invalid
		}
		switch key {
		case "environment_id", "component_id":
		case "month":
			if month, err := time.Parse("2006-01", v[0]); err != nil || month.Year() < 1 {
				return usageRequest{}, invalid
			}
		case "after":
			if !validUsageCursor(v[0]) {
				return usageRequest{}, invalid
			}
		case "rows":
			if v[0] != "none" || values.Has("after") {
				return usageRequest{}, invalid
			}
		default:
			return usageRequest{}, invalid
		}
	}
	q := usage.Query{ProjectID: id, EnvironmentID: values.Get("environment_id"), ComponentID: values.Get("component_id"), Month: values.Get("month")}
	return usageRequest{query: q, after: values.Get("after"), totalsOnly: values.Has("rows")}, nil
}

func (s *Server) readHostingUsage(ctx context.Context, tenant string, d entryaccess.Decision, access projects.Permissions, req usageRequest) (any, error) {
	report, err := s.hostingUsage.ledger.Read(ctx, tenant, req.query)
	if err != nil {
		return nil, err
	}
	// Release the ledger transaction before touching the accounts database.
	allowances := s.hostingUsage.allowances(ctx, tenant, d, report.Month, time.Now().UTC())

	// A refresh during the read may have revoked prices. Closed months
	// keep their own pins, even if a newer proposal is now visible.
	now := time.Now().UTC()
	book := s.hostingPriceBook(tenant, now)
	show := book != nil && report.Pricing != nil && (report.Closed || book.Pin() == *report.Pricing)
	if req.query.ProjectID == "" {
		home := report.Home(show, allowances)
		home.Revision, err = usageRevision(home)
		return home, err
	}
	project, err := report.Project(req.query.ProjectID, show, allowances)
	if err != nil {
		return nil, err
	}
	err = pageUsage(&project, req, d, access)
	return project, err
}
