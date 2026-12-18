package v1

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/everstacklabs/everstack/internal/hosting/authority"
	"github.com/everstacklabs/everstack/internal/hosting/buckets"
	"github.com/everstacklabs/everstack/internal/hosting/capabilities"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
)

const placementMovePath = placementPath + "/move"

// RegisterHostingProductRoutes adds the only new product route. Placement,
// detach and the opt-in reads extend the existing project handlers in place.
// The move route uses the "sites" instance set (placed Websites), so an
// instance without placement gets the router's 404, exactly as before.
func RegisterHostingProductRoutes(t *HostingRoutes) {
	add := t.group(HostingRoute{Owner: "projects", Instances: "sites", Auth: AuthTenantVerified, Handle: (*Server).HandleHostingProjects})
	add("POST", placementMovePath, "sandboxes.write")
}

// hostingProducts is nil unless a native product registered this instance
// on the serving project store. Unlisted instances behave like master.
func (s *Server) hostingProducts(instance string) *projects.Products {
	host := s.sandboxApps
	if host == nil || host.Projects == nil || host.CanaryTenant != "" && host.CanaryTenant != instance {
		return nil
	}
	store := host.Projects.For(instance)
	if store == nil || store.Products == nil || !store.Products.Available(instance) {
		return nil
	}
	return store.Products
}

// HostingProjectStore returns the serving project store and app canary for
// startup wiring. It is nil when Hosting projects are off.
func (s *Server) HostingProjectStore() (*projects.Store, string) {
	if s.sandboxApps == nil {
		return nil, ""
	}
	return s.sandboxApps.Projects, s.sandboxApps.CanaryTenant
}

var productKinds = [...]string{"site", "function", "agent"}

// RegisterHostingProductCapabilities must run before the registry freezes.
// The project store is read lazily, so startup order does not matter.
func (s *Server) RegisterHostingProductCapabilities() {
	s.HostingCapabilities.Provide("products", productCapabilityKeys(), s.productCapabilities)
}

// RegisterHostingProductCapabilitiesFor emits the product keys only for the
// listed instances. An empty list registers nothing, so every instance keeps
// the exact capability response it had before placed products existed.
func (s *Server) RegisterHostingProductCapabilitiesFor(instances projects.Instances) {
	if len(instances) == 0 {
		return
	}
	s.HostingCapabilities.ProvideFor("products", productCapabilityKeys(), instances, s.productCapabilities)
}

func productCapabilityKeys() []string {
	keys := []string{"product_placements"}
	for _, kind := range productKinds {
		keys = append(keys, kind+"s", "can_place_"+kind+"s")
	}
	return keys
}

func (s *Server) productCapabilities(ctx context.Context, in capabilities.Input) (map[string]bool, error) {
	p := s.hostingProducts(in.Tenant)
	if !in.Enabled || !in.Access.Read || p == nil || ctx.Value(rejectedBucketCredential{}) != nil {
		return nil, nil
	}
	a, err := p.Authorize(ctx, in.Tenant)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{"product_placements": a.Any()}
	for _, kind := range productKinds {
		out[kind+"s"] = a.Read(kind)
		out["can_place_"+kind+"s"] = in.Access.Production && a.Read(kind) && a.Place(kind)
	}
	return out, nil
}

// productBody reads the bounded JSON body once and reports whether it names
// one of the given top-level fields. The body is restored for the caller.
func productBody(w http.ResponseWriter, r *http.Request, field string) (bool, error) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, bucketJSONLimit))
	if err != nil {
		return false, projects.ErrInvalid
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil {
		return false, nil
	}
	_, ok := fields[field]
	return ok, nil
}

func decodeProductJSON(w http.ResponseWriter, r *http.Request, fields map[string]any) error {
	if err := decodeBucketJSON(w, r, fields); err != nil {
		return projects.ErrInvalid
	}
	return nil
}

// changeProduct handles native product placement edits. It returns handled
// false when the request is not for a native product, leaving the original
// handler and its errors unchanged.
func changeProduct(ctx context.Context, store *projects.Store, w http.ResponseWriter, r *http.Request, tenant, template string, vars map[string]string) (any, bool, error) {
	p := store.Products
	enabled := p != nil && p.Available(tenant)
	scope := projects.ComponentScope{Tenant: tenant, Project: vars["project_id"], Environment: vars["environment_id"]}
	switch r.Method + " " + template {
	case "POST " + placementMovePath:
		if !enabled {
			return nil, true, projects.ErrNotFound
		}
	case "POST " + placementsPath:
		// A new placement names its target type by the one target field.
		if !enabled {
			return nil, false, nil
		}
		named, err := productBody(w, r, "site_id")
		if err != nil || !named {
			return nil, err != nil, err
		}
	case "DELETE " + placementPath:
		// Detach follows the stored component, never the request body.
		if !enabled {
			return nil, false, nil
		}
		owned, err := p.Owns(ctx, scope, vars["component_id"])
		if err != nil {
			return nil, true, err
		}
		if !owned {
			// A detach for a placement that is gone, moved or foreign looks
			// missing. Any other body keeps the original removal and errors.
			named, err := productBody(w, r, "placement_id")
			if err != nil {
				return nil, true, err
			}
			if named {
				return nil, true, projects.ErrNotFound
			}
			return nil, false, nil
		}
	default:
		return nil, false, nil
	}
	// Never accept a bearer or device identity mixed with the dashboard cookie.
	if !authority.HumanHeaders(ctx, r.Header, tenant) {
		return nil, true, projects.ErrForbidden
	}
	switch template {
	case placementsPath:
		in := projects.ProductPlacement{Kind: "site"}
		err := decodeProductJSON(w, r, map[string]any{
			"request_id": &in.RequestID, "revision": &in.Revision, "site_id": &in.ResourceID,
			"slug": &in.Slug, "name": &in.Name, "automation_acknowledged": &in.AutomationAcknowledged,
		})
		if err != nil {
			return nil, true, err
		}
		result, err := p.Place(ctx, scope, in)
		return result, true, err
	case placementMovePath:
		var in projects.ProductMove
		err := decodeProductJSON(w, r, map[string]any{
			"request_id": &in.RequestID, "revision": &in.Revision, "placement_id": &in.PlacementID,
			"destination_project_id": &in.DestinationProjectID, "destination_environment_id": &in.DestinationEnvironmentID,
			"destination_revision": &in.DestinationRevision, "slug": &in.Slug, "name": &in.Name,
		})
		if err != nil {
			return nil, true, err
		}
		result, err := p.Move(ctx, scope, vars["component_id"], in)
		if err != nil {
			return nil, true, err
		}
		return struct {
			SourceRevision int64  `json:"source_revision"`
			Revision       int64  `json:"revision"`
			ComponentID    string `json:"component_id"`
			PlacementID    string `json:"placement_id"`
			Kind           string `json:"kind"`
		}{result.SourceRevision, result.Revision, result.ComponentID, result.PlacementID, result.Kind}, true, nil
	default:
		var in projects.ProductRemoval
		err := decodeProductJSON(w, r, map[string]any{"revision": &in.Revision, "placement_id": &in.PlacementID})
		if err != nil {
			return nil, true, err
		}
		project, err := p.Detach(ctx, scope, vars["component_id"], in)
		return project, true, err
	}
}

func bucketAbsent(err error) bool {
	return errors.Is(err, buckets.ErrNotFound) || errors.Is(err, buckets.ErrForbidden)
}
