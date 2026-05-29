package v1

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/gorilla/mux"

	"github.com/everstacklabs/everstack/internal/sandbox/snapshots"
)

// HandleListSnapshots serves GET /v1/snapshots.
func (s *Server) HandleListSnapshots(w http.ResponseWriter, r *http.Request) {
	if s.snapshotRepo == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "snapshots not configured")
		return
	}
	tenantID, _ := s.resolveTenantID(r.Context(), r.URL.Query().Get("tenant_id"))
	snaps, err := s.snapshotRepo.ListByTenant(r.Context(), tenantID)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"snapshots": snaps,
		"total":     len(snaps),
	})
}

// HandleCreateSnapshot serves POST /v1/snapshots.
// Body: { "name": string, "image"?: string, "from_sandbox_id"?: string, "tenant_id"?: string }
func (s *Server) HandleCreateSnapshot(w http.ResponseWriter, r *http.Request) {
	if s.snapshotRepo == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "snapshots not configured")
		return
	}
	var body struct {
		Name          string `json:"name"`
		Image         string `json:"image"`
		FromSandboxID string `json:"from_sandbox_id"`
		TenantID      string `json:"tenant_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	tenantID, _ := s.resolveTenantID(r.Context(), body.TenantID)
	if body.Name == "" {
		writeJSONError(w, http.StatusBadRequest, "name is required")
		return
	}
	if body.Image == "" && body.FromSandboxID == "" {
		writeJSONError(w, http.StatusBadRequest, "image or from_sandbox_id is required")
		return
	}

	snap, err := s.snapshotRepo.Create(r.Context(), snapshots.CreateParams{
		TenantID:      tenantID,
		Name:          body.Name,
		Image:         body.Image,
		FromSandboxID: body.FromSandboxID,
	})
	if err != nil {
		if errors.Is(err, snapshots.ErrDuplicateName) {
			writeJSONError(w, http.StatusConflict, "a snapshot with this name already exists")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(snap)
}

// HandleGetSnapshot serves GET /v1/snapshots/{snapshot_id}.
func (s *Server) HandleGetSnapshot(w http.ResponseWriter, r *http.Request) {
	if s.snapshotRepo == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "snapshots not configured")
		return
	}
	tenantID, _ := s.resolveTenantID(r.Context(), r.URL.Query().Get("tenant_id"))
	id := mux.Vars(r)["snapshot_id"]
	snap, err := s.snapshotRepo.GetByID(r.Context(), tenantID, id)
	if err != nil {
		if errors.Is(err, snapshots.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "snapshot not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(snap)
}

// HandleDeleteSnapshot serves DELETE /v1/snapshots/{snapshot_id}.
func (s *Server) HandleDeleteSnapshot(w http.ResponseWriter, r *http.Request) {
	if s.snapshotRepo == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "snapshots not configured")
		return
	}
	tenantID, _ := s.resolveTenantID(r.Context(), r.URL.Query().Get("tenant_id"))
	id := mux.Vars(r)["snapshot_id"]
	if err := s.snapshotRepo.Delete(r.Context(), tenantID, id); err != nil {
		if errors.Is(err, snapshots.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "snapshot not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
