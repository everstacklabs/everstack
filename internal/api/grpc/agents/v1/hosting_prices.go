package v1

import (
	"context"
	"net/http"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/capabilities"
	"github.com/everstacklabs/everstack/internal/hosting/pricing"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/sandbox"
)

func registerHostingPrices(t *HostingRoutes) {
	t.Add(HostingRoute{Owner: "prices", Method: http.MethodGet, Template: "/v1/hosting/prices",
		Permission: "sandboxes.read", Auth: AuthTenantVerified, Instances: "projects", Handle: (*Server).HandleHostingPrices})
}

func (s *Server) hostingPriceBook(tenant string, now time.Time) *pricing.Book {
	host := s.sandboxApps
	if host == nil || (host.CanaryTenant != "" && host.CanaryTenant != tenant) || host.Projects.For(tenant) == nil {
		return nil
	}
	return s.HostingPrices.ForMonth(now)
}

func (s *Server) HostingPriceCapabilities(_ context.Context, in capabilities.Input) (map[string]bool, error) {
	show := in.Enabled && in.Access.Read && s.hostingPriceBook(in.Tenant, time.Now()) != nil
	return map[string]bool{"show_prices": show}, nil
}

func (s *Server) HandleHostingPrices(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	tenant, ok := s.requireVerifiedTenantHTTP(w, r)
	if !ok {
		return
	}
	now := time.Now()
	book := s.hostingPriceBook(tenant, now)
	if book == nil || r.Method != http.MethodGet {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if !projects.Access(ctx, tenant).Read {
		writeJSONError(w, http.StatusForbidden, "hosting access denied")
		return
	}
	if r.URL.RawQuery != "" || r.ContentLength != 0 {
		writeHostingError(w, projects.ErrInvalid)
		return
	}
	// Only the immutable regional revision is cached. Project the tenant's
	// current meter separately for each authorized request.
	rates := s.sandboxMgr.CurrentProfileRates(ctx, tenant, now)
	view := book.Project(func(shape pricing.Selector, _ time.Time) (pricing.SandboxToday, bool) {
		for _, rate := range rates {
			if shape.Class == sandbox.LinuxCPUClass && shape.CPUMillis == rate.CPUMillis && shape.MemoryMiB == rate.MemoryMiB {
				return pricing.SandboxToday{HourMicros: rate.HourMicros, FullMonthMicros: rate.MonthMicros, PlanTier: rate.Tier}, true
			}
		}
		return pricing.SandboxToday{}, false
	})
	writeHostingJSON(w, view)
}
