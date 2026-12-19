package v1

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/hosting/capabilities"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/hosting/scopes"
	"github.com/everstacklabs/everstack/internal/lib/httpcors"
	"github.com/gorilla/mux"
)

const (
	placesPath       = "/v1/hosting/scopes/places"
	placesPinPath    = "/v1/hosting/scopes/places/pins/{kind}/{ref_id}"
	placesRecentPath = "/v1/hosting/scopes/places/recents/{kind}/{ref_id}"
)

// registerHostingPlaces adds Pinned and Recent. The "personal" set is
// EVS_HOSTING_DEPLOYMENTS_PERSONAL_INSTANCES inside the nav set; with it
// empty the routes are not registered at all.
func registerHostingPlaces(t *HostingRoutes) {
	add := t.group(HostingRoute{Owner: "personal", Instances: "personal", Auth: AuthTenantVerified,
		Handle: (*Server).HandleHostingPlaces})
	add(http.MethodGet, placesPath, "sandboxes.read")
	add(http.MethodPut, placesPinPath, "sandboxes.read")
	add(http.MethodDelete, placesPinPath, "sandboxes.read")
	add(http.MethodPost, placesRecentPath, "sandboxes.read")
	// PUT hands over a recent a browser kept: it goes under the others.
	add(http.MethodPut, placesRecentPath, "sandboxes.read")
}

// RegisterHostingPlacesCapabilityFor emits deployments_personal only for the
// listed instances. An empty list registers nothing.
func (s *Server) RegisterHostingPlacesCapabilityFor(instances projects.Instances) {
	if len(instances) == 0 {
		return
	}
	s.HostingCapabilities.ProvideFor("personal", []string{"deployments_personal"}, instances,
		func(ctx context.Context, in capabilities.Input) (map[string]bool, error) {
			svc := s.hostingScopesFor(in.Tenant)
			on := in.Enabled && in.Access.Read && svc != nil && svc.PersonalFor(in.Tenant) &&
				hostingScopeReader(ctx, in.Tenant) && placesMember(ctx, in.Tenant).PlatformUserID != ""
			return map[string]bool{"deployments_personal": on}, nil
		})
}

// forPersonHeader says which signed-in person the page that sends a request
// was drawn for, as the console's session names them. Another tab can sign in
// as someone else while a page stays open, and the cookie then belongs to
// them. The value is only ever compared, never used as the identity.
const forPersonHeader = "X-Everstack-For"

var errOtherPerson = errors.New("signed in as another person")

// meantFor refuses a request meant for anyone but the verified caller. A
// request without the header is served as before.
//
// The session read prefers a gateway-local session, whose user id is the
// gateway's own, while this request may have been decided from the platform
// cookie beside it. So a name that is not the caller's is looked up once: a
// local account of the same platform person is the same person.
func (s *Server) meantFor(r *http.Request, caller entryaccess.Decision) error {
	values := r.Header.Values(forPersonHeader)
	if len(values) == 0 {
		return nil
	}
	if len(values) != 1 || values[0] == "" || len(values[0]) > 255 ||
		strings.ContainsFunc(values[0], func(c rune) bool { return unicode.IsControl(c) || unicode.IsSpace(c) }) {
		return projects.ErrInvalid
	}
	if values[0] == caller.UserID {
		return nil
	}
	if s.sandboxApps == nil || s.sandboxApps.Projects == nil {
		return errOtherPerson
	}
	p := s.sandboxApps.Projects
	if p.Accounts == nil || p.Accounts == p.DB {
		return errOtherPerson
	}
	same, err := entryaccess.LocalUserIs(r.Context(), p.Accounts, p.DB, values[0], caller.PlatformUserID)
	if err != nil {
		return errScopeUnavailable
	}
	if !same {
		return errOtherPerson
	}
	return nil
}

func writeMeantForError(w http.ResponseWriter, err error) {
	if errors.Is(err, errOtherPerson) {
		writeJSONError(w, http.StatusConflict, errOtherPerson.Error())
		return
	}
	writeHostingError(w, err)
}

// placesAnswer is one person's lists. Person repeats the name the request was
// compared under, so the console can tell lists that were checked from lists
// of a gateway that did not look.
type placesAnswer struct {
	Person string `json:"person,omitempty"`
	scopes.Places
}

// placesMember is the verified decision of a member of the instance, from
// this request's entry decision. That decision may come from the entry
// cache, which lives for at most sessionlive.MaxCacheTTL (30 seconds), as on
// the entry page: a person who just left the organization can still read and
// write their own lists for that long. After it they have no role and get
// nothing, whatever rows remain under their id.
func placesMember(ctx context.Context, tenant string) entryaccess.Decision {
	d := deploymentsCaller(ctx, tenant)
	if d.Role == "" {
		return entryaccess.Decision{}
	}
	return d
}

// HandleHostingPlaces serves one person's Pinned and Recent and their
// writes. Every answer is per caller and never cached. An instance outside
// the set gets master's unregistered-route 404, so no-store is set only
// after that gate.
func (s *Server) HandleHostingPlaces(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	tenant, ok := s.requireVerifiedTenantHTTP(w, r)
	if !ok {
		return
	}
	svc := s.hostingScopesFor(tenant)
	if svc == nil || !svc.PersonalFor(tenant) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	// Pins and recents are cookie-authenticated writes: a cross-site page
	// may not change what a person sees in their sidebar.
	if status, msg := hostingOrigins.CookieWriteRejection(r, httpcors.WriteGuardOptions{RequireJSON: true}); status != 0 {
		writeJSONError(w, status, msg)
		return
	}
	if !hostingScopeReader(ctx, tenant) {
		writeJSONError(w, http.StatusForbidden, "hosting access denied")
		return
	}
	caller := placesMember(ctx, tenant)
	person := caller.PlatformUserID
	if person == "" {
		writeJSONError(w, http.StatusForbidden, "hosting access denied")
		return
	}
	// Before the reference is looked at: "not found" for one person says
	// nothing about another's pin.
	if err := s.meantFor(r, caller); err != nil {
		writeMeantForError(w, err)
		return
	}
	if r.URL.RawQuery != "" || r.ContentLength > 0 || len(r.TransferEncoding) != 0 {
		writeHostingError(w, projects.ErrInvalid)
		return
	}
	ctx = s.scopeBucketCell(ctx, r, tenant)
	vars := mux.Vars(r)
	ref := scopes.PlaceRef{Kind: vars["kind"], ID: vars["ref_id"]}
	var (
		out any
		err error
	)
	switch {
	case r.URL.Path == placesPath && r.Method == http.MethodGet:
		var lists scopes.Places
		lists, err = svc.Places(ctx, tenant, person)
		out = placesAnswer{Person: r.Header.Get(forPersonHeader), Places: lists}
	case !scopes.ValidPlaceRef(ref):
		err = scopes.ErrNotFound
	case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, placesPath+"/recents/"):
		err = svc.OlderRecent(ctx, tenant, person, ref)
	case r.Method == http.MethodPut:
		err = svc.Pin(ctx, tenant, person, ref)
	case r.Method == http.MethodDelete:
		err = svc.Unpin(ctx, tenant, person, ref)
	case r.Method == http.MethodPost:
		err = svc.Recent(ctx, tenant, person, ref)
	default:
		err = scopes.ErrNotFound
	}
	switch {
	case err == nil && ctx.Err() == nil && out != nil:
		writeHostingJSON(w, out)
	case err == nil && ctx.Err() == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, scopes.ErrNotFound):
		writeJSONError(w, http.StatusNotFound, scopes.ErrNotFound.Error())
	case errors.Is(err, scopes.ErrPinsFull):
		writeJSONError(w, http.StatusConflict, scopes.ErrPinsFull.Error())
	default:
		writeJSONError(w, http.StatusServiceUnavailable, "hosting unavailable")
	}
}
