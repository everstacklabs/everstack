package v1

import (
	"context"
	"encoding/base64"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/everstacklabs/everstack/internal/api/common"
	http_util "github.com/everstacklabs/everstack/internal/api/http"
	"github.com/everstacklabs/everstack/internal/lib/logger"
)

const (
	// shellAuthTimestampWindow is the maximum age of a signed shell auth request.
	// Prevents replay attacks while allowing reasonable clock skew.
	shellAuthTimestampWindow = 60 * time.Second
)

// authenticateShellRequest checks whether the HTTP request is authorized
// to open a WebSocket shell to the given sandbox.
//
// Two auth paths are supported:
//  1. Same-origin (admin UI): browser sends Origin/Referer/Sec-Fetch-Site headers
//     that prove the request comes from the same origin. These headers cannot be
//     forged by cross-origin JavaScript.
//  2. SSH key signature (CLI): query params ts, sig, fp, alg carry a signed message
//     that is verified against the user's registered SSH public key.
func (s *Server) authenticateShellRequest(r *http.Request, sandboxID, tenantID string) error {
	// Path 1: same-origin browser request (admin UI)
	if isSameOriginShellRequest(r) {
		return nil
	}

	// Path 2: SSH key signature (CLI)
	return s.verifySSHSignature(r, sandboxID, tenantID)
}

// isSameOriginShellRequest checks whether the request originates from the same
// origin as the server. Mirrors the logic in api_key_interceptor.go but is
// callable without an APIKeyInterceptor instance.
func isSameOriginShellRequest(r *http.Request) bool {
	dc := http_util.DomainContext(r.Context())
	serverOrigin := dc.Origin()

	// 1) Explicit Origin header match
	if o := r.Header.Get(common.Origin); o != "" && o == serverOrigin {
		return true
	}
	// 2) Referer matches server origin
	if ref := r.Header.Get("Referer"); ref != "" && strings.HasPrefix(ref, serverOrigin+"/") {
		return true
	}
	// 3) Sec-Fetch-Site header (cannot be spoofed by scripts)
	// "same-site" covers dev setups where the admin UI (e.g. localhost:5173) and the
	// API server (e.g. localhost:8089) share the same host but use different ports.
	if sfs := r.Header.Get("Sec-Fetch-Site"); strings.EqualFold(sfs, "same-origin") || strings.EqualFold(sfs, "same-site") || strings.EqualFold(sfs, "none") {
		return true
	}

	// 4) WebSocket upgrade: browsers send Origin but NOT Sec-Fetch-* headers on
	// WebSocket connections. For same-host requests (e.g. localhost:5173 → localhost:8089),
	// check that the Origin hostname matches the server hostname (port may differ in dev).
	if isWebSocketUpgrade(r) {
		if o := r.Header.Get(common.Origin); o != "" {
			return sameHost(o, serverOrigin)
		}
	}

	return false
}

// isWebSocketUpgrade returns true if the request is a WebSocket upgrade.
func isWebSocketUpgrade(r *http.Request) bool {
	return strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
}

// sameHost returns true if two origin URLs share the same hostname (ignoring port and scheme).
func sameHost(a, b string) bool {
	return extractHost(a) == extractHost(b)
}

// extractHost returns the hostname portion of an origin URL, stripping scheme and port.
func extractHost(origin string) string {
	// Strip scheme
	h := origin
	if idx := strings.Index(h, "://"); idx >= 0 {
		h = h[idx+3:]
	}
	// Strip port
	if idx := strings.LastIndex(h, ":"); idx >= 0 {
		h = h[:idx]
	}
	// Strip trailing slash/path
	if idx := strings.Index(h, "/"); idx >= 0 {
		h = h[:idx]
	}
	return strings.ToLower(h)
}

// verifySSHSignature validates the SSH key signature sent as query parameters.
//
// Expected query params:
//   - ts:  unix timestamp (seconds)
//   - sig: base64-encoded SSH signature blob
//   - fp:  SHA256 fingerprint of the signing key (e.g. "SHA256:abc...")
//   - alg: key algorithm (e.g. "ssh-ed25519", "ssh-rsa", "ecdsa-sha2-nistp256")
//
// The signed message is: "{ts}:{sandboxID}"
func (s *Server) verifySSHSignature(r *http.Request, sandboxID, tenantID string) error {
	if s.sshKeyStore == nil {
		return fmt.Errorf("SSH key authentication is not configured; ensure SSH is enabled in server config")
	}

	q := r.URL.Query()
	tsStr := q.Get("ts")
	sigB64 := q.Get("sig")
	fp := q.Get("fp")

	if tsStr == "" || sigB64 == "" || fp == "" {
		return fmt.Errorf("missing shell auth parameters; use --identity-file or add an SSH key with `mf sandbox ssh-keys add`")
	}

	// Validate timestamp is within the allowed window.
	ts, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil {
		return fmt.Errorf("invalid timestamp: %w", err)
	}
	now := time.Now().Unix()
	if math.Abs(float64(now-ts)) > shellAuthTimestampWindow.Seconds() {
		return fmt.Errorf("shell auth timestamp expired (clock skew > %s)", shellAuthTimestampWindow)
	}

	// Decode signature blob.
	sigBytes, err := base64.StdEncoding.DecodeString(sigB64)
	if err != nil {
		// Try URL-safe base64
		sigBytes, err = base64.URLEncoding.DecodeString(sigB64)
		if err != nil {
			return fmt.Errorf("invalid signature encoding: %w", err)
		}
	}

	// Look up the public key by fingerprint within the tenant.
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	sshKey, err := s.sshKeyStore.LookupKeyByFingerprint(ctx, tenantID, fp)
	if err != nil {
		logger.WithFields("fingerprint", fp, "tenant_id", tenantID, "error", err.Error()).
			Warn("shell_auth: key lookup failed")
		return fmt.Errorf("SSH key not registered; add your public key with `mf sandbox ssh-keys add`")
	}

	// Parse the stored public key.
	pubKey, _, _, _, err := ssh.ParseAuthorizedKey([]byte(sshKey.PublicKey))
	if err != nil {
		logger.WithFields("key_id", sshKey.ID, "error", err.Error()).
			Warn("shell_auth: failed to parse stored public key")
		return fmt.Errorf("SSH key not found or not authorized")
	}

	// Reconstruct the signed message.
	message := []byte(tsStr + ":" + sandboxID)

	// Parse and verify the SSH signature.
	sig := &ssh.Signature{}
	if err := ssh.Unmarshal(sigBytes, sig); err != nil {
		return fmt.Errorf("invalid SSH signature format: %w", err)
	}

	if err := pubKey.Verify(message, sig); err != nil {
		logger.WithFields("fingerprint", fp, "sandbox_id", sandboxID).
			Warn("shell_auth: signature verification failed")
		return fmt.Errorf("SSH signature verification failed")
	}

	// Auth passed: the user holds a registered key in this tenant and the
	// signature is cryptographically valid. This is sufficient for shell access.
	// The SSH proxy also enforces per-sandbox ACLs for direct SSH, but for
	// WebSocket shells the tenant-scoped key registration is the access control.

	// Update last-used timestamp (background, non-blocking).
	go s.sshKeyStore.TouchKeyLastUsed(context.Background(), sshKey.ID)

	return nil
}
