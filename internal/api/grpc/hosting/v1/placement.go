package v1

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
)

// ReasonProductionPlacement marks a native write refused because the site
// is placed in a Hosting project's Production environment.
const ReasonProductionPlacement = "production_placement"

var errProductionPlacement = errors.New("this site is in a Production environment; only owners and admins can change it from the dashboard")

// RegisterSitePlacements makes Websites placeable for exactly these
// instances and installs the Production check on every owned site write.
// Call it once at startup, before serving, only where placement is enabled.
func (s *Server) RegisterSitePlacements(p *projects.Products, instances projects.Instances) error {
	if p == nil || s.db == nil || len(instances) == 0 || s.placements != nil {
		return errors.New("site placement cannot be registered")
	}
	if err := p.RegisterSites(s.db, instances, s.siteURL); err != nil {
		return err
	}
	s.placements = p
	return nil
}

// checkPlacement must run under the site's projection lock, with the row
// read under that lock, so a placement cannot commit between check and write.
// Anonymous sites are never placeable. System repair paths do not call it.
func (s *Server) checkPlacement(ctx context.Context, site *siteRow, action string) error {
	if s.placements == nil || site == nil || site.TenantID == nil {
		return nil
	}
	err := s.placements.CheckNativeWrite(ctx, *site.TenantID, "site", site.ID, site.CreatedAt, action)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, projects.ErrForbidden):
		cErr := connect.NewError(connect.CodePermissionDenied, errProductionPlacement)
		if detail, derr := connect.NewErrorDetail(&errdetails.ErrorInfo{Reason: ReasonProductionPlacement, Domain: "everstack.ai"}); derr == nil {
			cErr.AddDetail(detail)
		}
		return cErr
	default:
		return connect.NewError(connect.CodeUnavailable, errors.New("could not check the site's project, retry shortly"))
	}
}

// IsProductionPlacement reports whether err is a Production placement refusal.
func IsProductionPlacement(err error) bool {
	var cErr *connect.Error
	if !errors.As(err, &cErr) || cErr.Code() != connect.CodePermissionDenied {
		return false
	}
	for _, d := range cErr.Details() {
		if v, derr := d.Value(); derr == nil {
			if info, ok := v.(*errdetails.ErrorInfo); ok && info.Reason == ReasonProductionPlacement {
				return true
			}
		}
	}
	return false
}
