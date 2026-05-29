package v1

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/gorilla/mux"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/sandbox/previewtoken"
)

// SetPreviewSigner configures the HMAC signer used to generate signed preview
// URLs. Must be called before the server starts serving.
func (s *Server) SetPreviewSigner(signer *previewtoken.Signer) {
	s.previewTokenSigner = signer
}

func (s *Server) previewSigner() *previewtoken.Signer {
	return s.previewTokenSigner
}

// previewURLRequest is the JSON body for POST .../preview-url.
type previewURLRequest struct {
	Port            int `json:"port"`
	ExpiresInSeconds int `json:"expires_in_seconds"`
}

// previewURLResponse is the JSON response from POST .../preview-url.
type previewURLResponse struct {
	URL       string `json:"url"`
	ExpiresAt string `json:"expires_at"` // RFC 3339
}

// HandleGetSandboxPreviewURL generates a signed preview URL for a sandbox port.
//
// POST /v1/sandbox/instances/{sandbox_id}/preview-url
// Body: { "port": 3000, "expires_in_seconds": 3600 }
// Response: { "url": "https://...", "expires_at": "..." }
func (s *Server) HandleGetSandboxPreviewURL(w http.ResponseWriter, r *http.Request) {
	if s.sandboxMgr == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "sandbox feature is not enabled")
		return
	}

	signer := s.previewSigner()
	if signer == nil {
		writeJSONError(w, http.StatusNotImplemented, "signed preview URLs are not configured")
		return
	}

	sandboxID := mux.Vars(r)["sandbox_id"]
	if sandboxID == "" {
		writeJSONError(w, http.StatusBadRequest, "sandbox_id is required")
		return
	}

	// Resolve sandbox to get tenant and short code for URL construction.
	inst, err := s.resolveSandboxInstanceByIDOrName(r.Context(), sandboxID)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "sandbox not found")
		return
	}

	// Authenticate caller.
	if err := s.authenticateShellRequest(r, inst.ID, inst.TenantID); err != nil {
		writeJSONError(w, http.StatusUnauthorized, "unauthorized: "+err.Error())
		return
	}

	// Parse request body.
	var req previewURLRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}
	if req.Port < 1 || req.Port > 65535 {
		writeJSONError(w, http.StatusBadRequest, "port must be between 1 and 65535")
		return
	}
	ttlSecs := req.ExpiresInSeconds
	if ttlSecs <= 0 {
		ttlSecs = 3600 // default 1 hour
	}
	if ttlSecs > 86400 {
		ttlSecs = 86400 // max 24 hours
	}
	ttl := time.Duration(ttlSecs) * time.Second

	// Build the subdomain for this sandbox + port. Mirrors the logic in
	// sandbox/manager.go: short_code-port when short_code is set, else sbx-{subId}-port.
	shortCode := inst.ShortCode
	var subdomain string
	if shortCode != "" {
		subdomain = shortCode + "-" + strconv.Itoa(req.Port)
	} else {
		// Fallback: use the last 8 chars of the sandbox ID.
		id := inst.ID
		if len(id) > 8 {
			id = id[len(id)-8:]
		}
		subdomain = "sbx-" + id + "-" + strconv.Itoa(req.Port)
	}

	// Build the full URL (mirrors buildPortURL logic in sandbox_ports.go).
	baseURL := s.buildPortURLForSubdomain(subdomain)

	// Sign the token.
	claims := previewtoken.Claims{
		SandboxID: inst.ID,
		Subdomain: subdomain,
		TenantID:  inst.TenantID,
		Port:      req.Port,
	}
	token, err := signer.Sign(claims, ttl)
	if err != nil {
		logger.WithFields("sandbox_id", inst.ID, "error", err.Error()).
			Error("preview_url: sign token failed")
		writeJSONError(w, http.StatusInternalServerError, "failed to generate token")
		return
	}

	// Append token as query parameter.
	signedURL := baseURL + "?" + previewtoken.QueryParam + "=" + token
	expiresAt := time.Now().Add(ttl).UTC().Format(time.RFC3339)

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(previewURLResponse{
		URL:       signedURL,
		ExpiresAt: expiresAt,
	})
}

// buildPortURLForSubdomain constructs a URL from the subdomain using the
// server's configured port exposure domain and TLS settings.
func (s *Server) buildPortURLForSubdomain(subdomain string) string {
	scheme := "http"
	if s.portExposureTLSEnabled {
		scheme = "https"
	}
	baseDomain := s.portExposureBaseDomain
	if baseDomain == "" {
		baseDomain = "localhost"
	}
	defaultPort := "80"
	if s.portExposureTLSEnabled {
		defaultPort = "443"
	}
	if s.portExposureListenPort != "" && s.portExposureListenPort != defaultPort {
		return scheme + "://" + subdomain + "." + baseDomain + ":" + s.portExposureListenPort
	}
	return scheme + "://" + subdomain + "." + baseDomain
}
