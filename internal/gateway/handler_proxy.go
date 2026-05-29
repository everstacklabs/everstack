package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/previewtoken"
)

// PortMappingLookup is the interface the gateway uses to resolve routes to backend targets.
type PortMappingLookup interface {
	// LookupPortMapping resolves a subdomain to a port mapping.
	LookupPortMapping(ctx context.Context, subdomain string) (*sandbox.PortMapping, error)

	// LookupPortMappingByID resolves a sandbox ID + port to a port mapping.
	LookupPortMappingByID(ctx context.Context, sandboxID string, port int) (*sandbox.PortMapping, error)
}

// ProxyHandler handles reverse proxy requests for sandbox ports.
type ProxyHandler struct {
	lookup    PortMappingLookup
	transport *TransportPool
	// signer, when non-nil, validates signed preview URL tokens. If nil,
	// token validation is skipped (all requests pass through as before).
	signer *previewtoken.Signer
}

// NewProxyHandler creates a new reverse proxy handler.
func NewProxyHandler(lookup PortMappingLookup, transport *TransportPool) *ProxyHandler {
	return &ProxyHandler{
		lookup:    lookup,
		transport: transport,
	}
}

// SetPreviewSigner configures the HMAC signer used to validate signed
// preview URL tokens. Call this after NewProxyHandler if you want to
// enable token validation. Passing nil disables validation (all requests
// are proxied without token checks -- the existing behavior).
func (h *ProxyHandler) SetPreviewSigner(s *previewtoken.Signer) {
	h.signer = s
}

// ServeSubdomain handles subdomain-based routing.
//
// If a preview signer is configured, it validates signed preview tokens
// when the _preview_token query parameter is present. A valid token causes
// the proxy to set a short-lived browser cookie so subsequent same-session
// requests (JS imports, images, XHR) don't need to re-verify.
//
// Requests without _preview_token are passed through unchanged (existing
// behavior). Token validation is therefore opt-in -- callers that generate
// signed URLs get protected sharing; existing direct access is unaffected.
func (h *ProxyHandler) ServeSubdomain(w http.ResponseWriter, r *http.Request, subdomain string) {
	// Token validation: only runs when a signer is configured AND the
	// request carries a _preview_token query parameter. Absent token =
	// pass-through (preserves existing behavior for non-signed access).
	if h.signer != nil {
		tokenStr := r.URL.Query().Get(previewtoken.QueryParam)
		cookieName := previewtoken.CookiePrefix + subdomain
		if tokenStr != "" {
			// Validate the signed token.
			claims, err := h.signer.Verify(tokenStr)
			if err != nil {
				if errors.Is(err, previewtoken.ErrTokenExpired) {
					http.Error(w, `{"error":"preview token expired"}`, http.StatusUnauthorized)
					return
				}
				http.Error(w, `{"error":"preview token invalid"}`, http.StatusUnauthorized)
				return
			}
			// Ensure the token is bound to this exact subdomain.
			if claims.Subdomain != subdomain {
				http.Error(w, `{"error":"preview token subdomain mismatch"}`, http.StatusForbidden)
				return
			}
			// Valid token: set a short-lived browser cookie so subsequent
			// same-session requests (JS imports, images) don't carry the
			// token. The MaxAge matches previewtoken.CookieMaxAge.
			http.SetCookie(w, &http.Cookie{
				Name:     cookieName,
				Value:    "1",
				Path:     "/",
				MaxAge:   int(previewtoken.CookieMaxAge.Seconds()),
				HttpOnly: true,
				SameSite: http.SameSiteStrictMode,
				Secure:   r.TLS != nil,
			})
		} else {
			// No token in query param: check the browser cookie set by a
			// prior validated request. If cookie present, allow through.
			// If neither token nor cookie: pass through (no enforcement yet).
			_, cookieErr := r.Cookie(cookieName)
			_ = cookieErr // not enforcing -- token is opt-in for sharing, not mandatory
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	mapping, err := h.lookup.LookupPortMapping(ctx, subdomain)
	if err != nil {
		logger.WithFields("subdomain", subdomain, "error", err.Error()).
			Debug("gateway: port mapping not found")
		http.Error(w, `{"error":"port mapping not found"}`, http.StatusNotFound)
		return
	}

	h.proxyToBackend(w, r, mapping)
}

// ServeByID handles header-based and path-based routing using sandbox ID + port.
func (h *ProxyHandler) ServeByID(w http.ResponseWriter, r *http.Request, sandboxID, portStr, rewritePath string) {
	port, err := strconv.Atoi(portStr)
	if err != nil {
		http.Error(w, `{"error":"invalid port"}`, http.StatusBadRequest)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	mapping, err := h.lookup.LookupPortMappingByID(ctx, sandboxID, port)
	if err != nil {
		logger.WithFields("sandbox_id", sandboxID, "port", port, "error", err.Error()).
			Debug("gateway: port mapping not found")
		http.Error(w, `{"error":"port mapping not found"}`, http.StatusNotFound)
		return
	}

	// Rewrite path for path-based routing — strip the /_sandbox/{id}/port/{port} prefix.
	if rewritePath != "" {
		r.URL.Path = rewritePath

		// Set a cookie so subsequent root-relative requests (e.g. /@vite/client,
		// /src/main.js) from the same browser can be routed to this sandbox.
		http.SetCookie(w, &http.Cookie{
			Name:     "_sbx_route",
			Value:    sandboxID + ":" + portStr,
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
		})
	}

	h.proxyToBackend(w, r, mapping)
}

// proxyToBackend creates a reverse proxy and forwards the request.
func (h *ProxyHandler) proxyToBackend(w http.ResponseWriter, r *http.Request, mapping *sandbox.PortMapping) {
	target, err := url.Parse("http://" + mapping.BackendTarget)
	if err != nil {
		http.Error(w, `{"error":"invalid backend target"}`, http.StatusInternalServerError)
		return
	}

	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.FlushInterval = -1 // SSE/streaming support
	proxy.Transport = h.transport.Transport()

	proxy.ErrorHandler = func(rw http.ResponseWriter, req *http.Request, proxyErr error) {
		logger.WithFields("target", mapping.BackendTarget, "sandbox_id", mapping.SandboxID, "error", proxyErr.Error()).
			Warn("gateway: proxy error")
		rw.Header().Set("Content-Type", "application/json")
		rw.WriteHeader(http.StatusBadGateway)
		json.NewEncoder(rw).Encode(map[string]string{
			"error":   "proxy error",
			"detail":  proxyErr.Error(),
			"target":  mapping.BackendTarget,
			"sandbox": mapping.SandboxID,
		})
	}

	proxy.ServeHTTP(w, r)
}

// ServeCookieFallback handles unmatched requests using the _sbx_route cookie
// set by path-based routing. This reliably catches all root-relative URLs
// (/@vite/client, /src/main.js, /node_modules/...) regardless of nesting
// depth, because the cookie persists across all requests from the same origin.
func (h *ProxyHandler) ServeCookieFallback(w http.ResponseWriter, r *http.Request) bool {
	cookie, err := r.Cookie("_sbx_route")
	if err != nil || cookie.Value == "" {
		return false
	}

	parts := strings.SplitN(cookie.Value, ":", 2)
	if len(parts) != 2 {
		return false
	}

	sandboxID := parts[0]
	port, err := strconv.Atoi(parts[1])
	if err != nil {
		return false
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	mapping, err := h.lookup.LookupPortMappingByID(ctx, sandboxID, port)
	if err != nil {
		return false
	}

	h.proxyToBackend(w, r, mapping)
	return true
}

// ServeRefererFallback handles requests that don't match any route but have a
// Referer pointing to a sandbox path. This catches root-relative asset URLs
// like /@vite/client or /src/main.jsx that the browser requests because Vite
// uses absolute paths in its HTML output.
func (h *ProxyHandler) ServeRefererFallback(w http.ResponseWriter, r *http.Request) bool {
	ref := r.Header.Get("Referer")
	if ref == "" {
		return false
	}

	refURL, err := url.Parse(ref)
	if err != nil || !strings.HasPrefix(refURL.Path, "/_sandbox/") {
		return false
	}

	// Parse the sandbox route from the referer path
	result, ok := parsePathRoute(refURL.Path)
	if !ok {
		return false
	}

	// Proxy to the same sandbox with the original request path
	port, err := strconv.Atoi(result.Port)
	if err != nil {
		return false
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	mapping, err := h.lookup.LookupPortMappingByID(ctx, result.SandboxID, port)
	if err != nil {
		return false
	}

	h.proxyToBackend(w, r, mapping)
	return true
}

// ServeNotFound returns a 400 for unresolvable requests.
func ServeNotFound(w http.ResponseWriter, _ *http.Request) {
	http.Error(w, `{"error":"no matching route"}`, http.StatusBadRequest)
}

// LookupPortMappingByIDAdapter adapts a SandboxManager that only has LookupPortMapping
// to also support LookupPortMappingByID via the sandbox_ports table.
type LookupPortMappingByIDAdapter struct {
	manager interface {
		LookupPortMapping(ctx context.Context, subdomain string) (*sandbox.PortMapping, error)
		LookupPortMappingByPort(ctx context.Context, sandboxID string, port int) (*sandbox.PortMapping, error)
	}
}

// LookupPortMapping delegates to the underlying manager.
func (a *LookupPortMappingByIDAdapter) LookupPortMapping(ctx context.Context, subdomain string) (*sandbox.PortMapping, error) {
	return a.manager.LookupPortMapping(ctx, subdomain)
}

// LookupPortMappingByID delegates to the underlying manager's port-based lookup.
func (a *LookupPortMappingByIDAdapter) LookupPortMappingByID(ctx context.Context, sandboxID string, port int) (*sandbox.PortMapping, error) {
	return a.manager.LookupPortMappingByPort(ctx, sandboxID, port)
}

// SimpleLookup wraps a SandboxManager to implement PortMappingLookup.
// For LookupPortMappingByID, it constructs the subdomain and delegates.
type SimpleLookup struct {
	lookupBySubdomain func(ctx context.Context, subdomain string) (*sandbox.PortMapping, error)
	lookupByPort      func(ctx context.Context, sandboxID string, port int) (*sandbox.PortMapping, error)
}

// NewSimpleLookup creates a SimpleLookup from function references.
func NewSimpleLookup(
	bySubdomain func(ctx context.Context, subdomain string) (*sandbox.PortMapping, error),
	byPort func(ctx context.Context, sandboxID string, port int) (*sandbox.PortMapping, error),
) *SimpleLookup {
	return &SimpleLookup{
		lookupBySubdomain: bySubdomain,
		lookupByPort:      byPort,
	}
}

func (s *SimpleLookup) LookupPortMapping(ctx context.Context, subdomain string) (*sandbox.PortMapping, error) {
	return s.lookupBySubdomain(ctx, subdomain)
}

func (s *SimpleLookup) LookupPortMappingByID(ctx context.Context, sandboxID string, port int) (*sandbox.PortMapping, error) {
	if s.lookupByPort != nil {
		return s.lookupByPort(ctx, sandboxID, port)
	}
	return nil, fmt.Errorf("lookup by sandbox ID not supported")
}
