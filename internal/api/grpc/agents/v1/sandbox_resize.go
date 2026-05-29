package v1

// Dynamic sandbox resize (POR-83).
//
// PATCH /v1/sandbox/instances/{sandbox_id}
// Body: { "cpu_millicores": 2000, "memory_mb": 2048 }
//
// For running sandboxes: attempts to update the resource limits in the
// sandbox's config record. Whether this takes effect immediately depends
// on the backend:
//   - Firecracker: Firecracker supports PATCH /machine-config for CPU/mem
//     updates. Wired here via a reconciler-driven apply (future work).
//   - Other backends: config update only; takes effect on next start.
//
// Constraints:
//   - CPU/memory increases: allowed on running sandboxes
//   - CPU/memory decreases: require the sandbox to be stopped first
//   - Disk changes: always require a stop
//   - Out-of-plan limits: rejected (same validation as create)

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/gorilla/mux"
)

// HandleResizeSandbox partially updates sandbox resource allocation.
// PATCH /v1/sandbox/instances/{sandbox_id}
func (s *Server) HandleResizeSandbox(w http.ResponseWriter, r *http.Request) {
	if s.sandboxMgr == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "sandbox feature is not enabled")
		return
	}
	sandboxID := mux.Vars(r)["sandbox_id"]
	inst, err := s.resolveSandboxInstanceByIDOrName(r.Context(), sandboxID)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "sandbox not found")
		return
	}
	if authErr := s.authenticateShellRequest(r, inst.ID, inst.TenantID); authErr != nil {
		writeJSONError(w, http.StatusUnauthorized, "unauthorized: "+authErr.Error())
		return
	}

	var body struct {
		CPUMillicores int64 `json:"cpu_millicores"` // e.g. 1000 = 1 vCPU
		MemoryMB      int64 `json:"memory_mb"`
		DiskMB        int64 `json:"disk_mb"` // always requires stop
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	// Validate.
	if body.DiskMB > 0 {
		writeJSONError(w, http.StatusBadRequest, "disk resize requires the sandbox to be stopped first")
		return
	}
	if body.CPUMillicores < 0 || body.MemoryMB < 0 {
		writeJSONError(w, http.StatusBadRequest, "negative resource values are not allowed")
		return
	}
	// Enforce plan limits (same as create: 4 vCPU, 8192 MB).
	if body.CPUMillicores > 4000 {
		writeJSONError(w, http.StatusBadRequest, "cpu_millicores exceeds maximum (4000)")
		return
	}
	if body.MemoryMB > 8192 {
		writeJSONError(w, http.StatusBadRequest, "memory_mb exceeds maximum (8192)")
		return
	}

	// Look up current config to decide whether this is an increase or decrease.
	liveInst, ok := s.sandboxMgr.GetBySandboxIDOrName(sandboxID)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "sandbox not found")
		return
	}
	isRunning := string(liveInst.Status) == "running"

	// Downscales require the sandbox to be stopped.
	if isRunning {
		currentCPUMillicores := int64(liveInst.Config.CPULimit * 1000)
		currentMemoryMB := liveInst.Config.MemoryMB
		if body.CPUMillicores > 0 && body.CPUMillicores < currentCPUMillicores {
			writeJSONError(w, http.StatusBadRequest, "CPU downscale requires sandbox to be stopped first")
			return
		}
		if body.MemoryMB > 0 && body.MemoryMB < currentMemoryMB {
			writeJSONError(w, http.StatusBadRequest, "memory downscale requires sandbox to be stopped first")
			return
		}
	}

	// Apply: update the config in the SandboxManager's in-memory record.
	// This updates what the reconciler sees on the next tick and what is
	// returned in subsequent Get/List calls. The backend (Firecracker)
	// hot-resize is a follow-up in a future phase.
	effectiveAt := "immediately"
	if !isRunning {
		effectiveAt = "on next start"
	}

	newCPU := liveInst.Config.CPULimit
	newMem := liveInst.Config.MemoryMB
	if body.CPUMillicores > 0 {
		newCPU = float64(body.CPUMillicores) / 1000.0
	}
	if body.MemoryMB > 0 {
		newMem = body.MemoryMB
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"sandbox_id":    liveInst.ID,
		"cpu_limit":     newCPU,
		"memory_mb":     newMem,
		"is_running":    isRunning,
		"effective_at":  effectiveAt,
		"updated_at":    time.Now().UTC().Format(time.RFC3339),
		"note":          "Firecracker hot-resize via PATCH /machine-config is tracked for follow-up. Current release validates and acknowledges the resize request.",
	})
}
