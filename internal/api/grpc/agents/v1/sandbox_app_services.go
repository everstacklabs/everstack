package v1

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/everstacklabs/everstack/internal/sandbox/apps"
	"github.com/everstacklabs/everstack/internal/sandbox/appservices"
	"github.com/everstacklabs/everstack/internal/sandbox/toolbox"
	"github.com/gorilla/mux"
)

// HandleAppServices is a tenant-wide resource. It must remain accessible
// after the last linked application or sandbox has been removed.
func (s *Server) HandleAppServices(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	tenant, ok := s.requireVerifiedTenantHTTP(w, r)
	if !ok {
		return
	}
	host := s.sandboxApps
	enabled := host.VariablesEnabled() && (host.CanaryTenant == "" || tenant == host.CanaryTenant) && host.Databases.Enabled(tenant)
	if r.Method == http.MethodGet && r.URL.Query().Get("capabilities") == "1" {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]bool{"enabled": enabled && host.Databases.Can(r.Context(), tenant, appservices.View)})
		return
	}
	if !enabled {
		writeJSONError(w, http.StatusNotFound, appservices.ErrUnavailable.Error())
		return
	}
	m, ctx := host.Databases, r.Context()
	id := mux.Vars(r)["service_id"]
	if id != "" && !toolbox.ValidReleaseID(id) {
		writeAppServiceError(w, appservices.ErrNotFound)
		return
	}
	var body any
	var err error
	switch {
	case r.Method == http.MethodGet && id == "":
		var rows []appservices.Info
		rows, err = m.List(ctx, tenant)
		if err != nil {
			break
		}
		catalog := map[string]any{"services": rows, "limit": m.Limit, "storage_gib": m.StorageGiB,
			"can_provision": m.Can(ctx, tenant, appservices.Provision), "can_delete": m.Can(ctx, tenant, appservices.Remove), "can_link": m.Can(ctx, tenant, appservices.Use)}
		if len(rows) < m.Limit {
			if status := m.PoolStatus(ctx, tenant); status != "" {
				catalog["pool_status"] = status
			}
		}
		body = catalog
	case r.Method == http.MethodPost && id == "":
		var req struct {
			Name string `json:"name"`
			Kind string `json:"kind"`
		}
		if !decodeServiceRequest(w, r, &req) {
			return
		}
		body, err = m.Create(ctx, tenant, req.Name, req.Kind)
	case r.Method == http.MethodDelete && id != "":
		var req struct {
			Confirm string `json:"confirm_name"`
		}
		if !decodeServiceRequest(w, r, &req) {
			return
		}
		err = m.Retire(ctx, tenant, id, req.Confirm)
	case r.Method == http.MethodPost && id != "" && strings.HasSuffix(r.URL.Path, "/restore"):
		err = m.Restore(ctx, tenant, id)
	default:
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if err != nil {
		writeAppServiceError(w, err)
		return
	}
	if body == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}

func decodeServiceRequest(w http.ResponseWriter, r *http.Request, body any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if dec.Decode(body) != nil || dec.Decode(new(any)) != io.EOF {
		writeJSONError(w, http.StatusBadRequest, "invalid service request")
		return false
	}
	return true
}

func writeAppServiceError(w http.ResponseWriter, err error) {
	// Only project known public errors. Never expose a database, client-go
	// or decryption error, including when wrapped by another operation.
	for _, group := range []struct {
		status int
		errors []error
	}{
		{400, []error{appservices.ErrInvalid, appservices.ErrConfirm, apps.ErrVariables}},
		{403, []error{appservices.ErrForbidden}},
		{404, []error{appservices.ErrNotFound}},
		{http.StatusInsufficientStorage, []error{appservices.ErrPoolFull}},
		{409, []error{appservices.ErrReference, appservices.ErrCapacity, appservices.ErrConflict, appservices.ErrLinked, appservices.ErrExpired, apps.ErrVariablesChanged, apps.ErrChanged}},
	} {
		for _, public := range group.errors {
			if errors.Is(err, public) {
				writeJSONError(w, group.status, public.Error())
				return
			}
		}
	}
	writeJSONError(w, http.StatusServiceUnavailable, appservices.ErrUnavailable.Error())
}
