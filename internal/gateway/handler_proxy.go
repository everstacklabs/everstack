package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/previewtoken"
)

const routeCookieName = "_sbx_route"

// PortMappingLookup is the interface the gateway uses to resolve routes to backend targets.
type PortMappingLookup interface {
	// LookupPortMapping resolves a subdomain to a port mapping.
	LookupPortMapping(ctx context.Context, subdomain string) (*sandbox.PortMapping, error)

	// LookupPortMappingByID resolves a sandbox ID + port to a port mapping.
	LookupPortMappingByID(ctx context.Context, sandboxID string, port int) (*sandbox.PortMapping, error)
}

// ProxyHandler handles reverse proxy requests for sandbox ports.
type ProxyHandler struct {
	lookup           PortMappingLookup
	transport        *TransportPool
	previewTransport *http.Transport
	portDialer       sandbox.PortDialer
	guardUpgrade     func(http.ResponseWriter, *http.Request, *sandbox.PortMapping, http.Handler)
	// requirePreviewToken makes signed preview tokens mandatory for subdomain
	// access. Path/direct local routing remains available through ServeByID.
	requirePreviewToken bool
	// signer, when non-nil, validates signed preview URL tokens. If nil,
	// token validation is skipped (all requests pass through as before).
	signer *previewtoken.Signer
	// tenantActiveFn reports whether a tenant's instance may run compute.
	// Nil treats every tenant as active.
	tenantActiveFn atomic.Pointer[func(ctx context.Context, tenantID string) bool]
	// traffic, when set, counts every request proxied to a sandbox port.
	traffic      TrafficRecorder
	appTraffic   func(tenant, placement string, started time.Time, elapsed time.Duration, status int)
	recordAccess bool
}

// TrafficRecorder counts requests proxied to a sandbox's exposed ports.
type TrafficRecorder interface {
	RecordIngress(tenantID, sandboxID string, port, status int)
}

// SetTrafficRecorder installs the per-port request counter. Call before the
// gateway serves traffic.
func (h *ProxyHandler) SetTrafficRecorder(rec TrafficRecorder) {
	h.traffic = rec
}

// SetAppTrafficRecorder installs the production app observer before serving.
func (h *ProxyHandler) SetAppTrafficRecorder(record func(tenant, placement string, started time.Time, elapsed time.Duration, status int)) {
	h.appTraffic = record
}

// EnableAccessLog sends per-request metadata through the operational log exporter.
func (h *ProxyHandler) EnableAccessLog() { h.recordAccess = true }

// NewProxyHandler creates a new reverse proxy handler.
func NewProxyHandler(lookup PortMappingLookup, transport *TransportPool) *ProxyHandler {
	preview := transport.Transport().Clone()
	preview.ResponseHeaderTimeout = time.Duration(DefaultConfig().RequestTimeoutSecs) * time.Second
	return &ProxyHandler{
		lookup:           lookup,
		transport:        transport,
		previewTransport: preview,
	}
}

// SetPortDialer enables a backend's optional tunnel for signed subdomains.
func (h *ProxyHandler) SetPortDialer(dialer sandbox.PortDialer) {
	h.portDialer = dialer
}

// SetUpgradeGuard covers subdomain, path, header and fallback previews.
func (h *ProxyHandler) SetUpgradeGuard(guard func(http.ResponseWriter, *http.Request, *sandbox.PortMapping, http.Handler)) {
	h.guardUpgrade = guard
}

// SetPreviewSigner configures the HMAC signer used to validate signed preview
// URL tokens. Passing nil keeps unsigned direct preview access enabled.
func (h *ProxyHandler) SetPreviewSigner(s *previewtoken.Signer) {
	h.signer = s
}

// SetTenantActiveFn installs the paused-instance gate. fn returns false when
// the tenant's instance is paused; preview traffic to it is then refused with
// 403. Passing nil treats every tenant as active. Safe for concurrent use.
func (h *ProxyHandler) SetTenantActiveFn(fn func(ctx context.Context, tenantID string) bool) {
	if fn == nil {
		h.tenantActiveFn.Store(nil)
		return
	}
	h.tenantActiveFn.Store(&fn)
}

func (h *ProxyHandler) tenantActive(ctx context.Context, tenantID string) bool {
	if strings.TrimSpace(tenantID) == "" {
		return true
	}
	ptr := h.tenantActiveFn.Load()
	if ptr == nil {
		return true
	}
	return (*ptr)(ctx, tenantID)
}

// SetRequirePreviewToken rejects unsigned subdomain preview access when true.
func (h *ProxyHandler) SetRequirePreviewToken(require bool) {
	h.requirePreviewToken = require
}

func (h *ProxyHandler) lookupContext(r *http.Request) (context.Context, context.CancelFunc) {
	ctx := r.Context()
	if h.guardUpgrade != nil && r.Header.Get("Upgrade") != "" {
		ctx = sandbox.WithPreviewOwner(ctx)
	}
	return context.WithTimeout(ctx, 5*time.Second)
}

// ServeSubdomain handles subdomain-based routing.
//
// If a preview signer is configured, signed preview tokens are validated against
// the resolved port mapping: subdomain, sandbox ID, tenant ID, and port must all
// match. Requests with neither token nor preview cookie continue to serve the
// standard direct preview URL path unless require_preview_token is enabled.
func (h *ProxyHandler) ServeSubdomain(w http.ResponseWriter, r *http.Request, subdomain string) {
	ctx, cancel := h.lookupContext(r)
	defer cancel()

	mapping, err := h.lookup.LookupPortMapping(ctx, subdomain)
	if err != nil {
		logger.WithFields("subdomain", subdomain, "error", err.Error()).
			Debug("gateway: port mapping not found")
		http.Error(w, `{"error":"port mapping not found"}`, http.StatusNotFound)
		return
	}
	allowed, signed := h.validatePreviewAccess(w, r, subdomain, mapping)
	if !allowed {
		return
	}

	transport := h.previewTransport
	if signed && h.portDialer != nil {
		transport = h.previewTunnelTransport(r.Context(), mapping)
	}
	h.proxyToBackend(w, r, mapping, transport)
}

func (h *ProxyHandler) validatePreviewAccess(w http.ResponseWriter, r *http.Request, subdomain string, mapping *sandbox.PortMapping) (allowed, signed bool) {
	if h.signer == nil {
		if h.requirePreviewToken {
			logPreviewProxyAudit("preview_access_denied", subdomain, mapping, "").
				Warn("preview audit: signed preview enforcement unavailable")
			http.Error(w, `{"error":"signed preview enforcement unavailable"}`, http.StatusServiceUnavailable)
			return false, false
		}
		return true, false
	}

	query := r.URL.Query()
	tokenStr := query.Get(previewtoken.QueryParam)
	tokenSource := "query"
	if tokenStr == "" {
		cookie, err := r.Cookie(previewtoken.CookiePrefix + subdomain)
		if err == nil && cookie.Value != "" {
			tokenStr = cookie.Value
			tokenSource = "cookie"
		}
	}
	if tokenStr == "" {
		if h.requirePreviewToken {
			logPreviewProxyAudit("preview_access_denied", subdomain, mapping, "").
				Warn("preview audit: token required")
			http.Error(w, `{"error":"preview token required"}`, http.StatusUnauthorized)
			return false, false
		}
		logPreviewProxyAudit("preview_access_unsigned", subdomain, mapping, "").Debug("preview audit: unsigned access")
		return true, false
	}

	claims, err := h.signer.Verify(tokenStr)
	if err != nil {
		entry := logPreviewProxyAudit("preview_access_denied", subdomain, mapping, tokenSource)
		if errors.Is(err, previewtoken.ErrTokenExpired) {
			entry.Warn("preview audit: token expired")
			http.Error(w, `{"error":"preview token expired"}`, http.StatusUnauthorized)
			return false, false
		}
		entry.Warn("preview audit: token invalid")
		http.Error(w, `{"error":"preview token invalid"}`, http.StatusUnauthorized)
		return false, false
	}
	if err := validatePreviewClaimsAgainstMapping(claims, subdomain, mapping); err != nil {
		logPreviewProxyAudit("preview_access_denied", subdomain, mapping, tokenSource).
			WithField("error", err.Error()).Warn("preview audit: token scope mismatch")
		http.Error(w, `{"error":"preview token scope mismatch"}`, http.StatusForbidden)
		return false, false
	}
	if claims.FrameOrigin != "" {
		w.Header().Del("X-Frame-Options")
		w.Header().Add("Content-Security-Policy", "frame-ancestors "+claims.FrameOrigin)
		w.Header().Set("Referrer-Policy", "no-referrer")
	}
	if tokenSource == "query" {
		cookie := &http.Cookie{
			Name: previewtoken.CookiePrefix + subdomain, Value: tokenStr,
			Path: "/", MaxAge: previewCookieMaxAge(claims),
			HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil,
		}
		if claims.FrameOrigin != "" {
			cookie.SameSite, cookie.Secure, cookie.Partitioned = http.SameSiteNoneMode, true, true
		}
		http.SetCookie(w, cookie)
		query.Del(previewtoken.QueryParam)
		clean := *r.URL
		clean.RawQuery = query.Encode()
		clean.ForceQuery = false
		location := clean.RequestURI()
		if strings.HasPrefix(location, "//") {
			// A leading double slash must remain a path on the preview host.
			location = "/." + location
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Location", location)
		w.WriteHeader(http.StatusSeeOther)
		return false, false
	}
	stripPreviewCookies(r)
	logPreviewProxyAudit("preview_access_allowed", subdomain, mapping, tokenSource).Info("preview audit: access allowed")
	return true, true
}

// previewCookieMaxAge keeps the cookie for the token's remaining lifetime, so a
// shared link keeps loading assets until the link itself expires. The cookie
// value is the token, so expiry is still enforced on every request.
func previewCookieMaxAge(claims previewtoken.Claims) int {
	return max(1, int(claims.ExpiresAt-time.Now().Unix()))
}

// stripPreviewCookies keeps the proxy credential out of the user application's
// request. It filters the raw header pairs rather than re-encoding parsed
// cookies, so application cookies the Go parser rejects (JSON, backslashes,
// non-ASCII) reach the app byte for byte.
func stripPreviewCookies(r *http.Request) {
	values := r.Header.Values("Cookie")
	if len(values) == 0 {
		return
	}
	var kept []string
	for _, line := range values {
		for _, pair := range strings.Split(line, ";") {
			pair = strings.TrimSpace(pair)
			name, _, _ := strings.Cut(pair, "=")
			if pair == "" || strings.TrimSpace(name) == routeCookieName || strings.HasPrefix(strings.TrimSpace(name), previewtoken.CookiePrefix) {
				continue
			}
			kept = append(kept, pair)
		}
	}
	r.Header.Del("Cookie")
	if len(kept) > 0 {
		r.Header.Set("Cookie", strings.Join(kept, "; "))
	}
}

func validatePreviewClaimsAgainstMapping(claims previewtoken.Claims, subdomain string, mapping *sandbox.PortMapping) error {
	if mapping == nil {
		return fmt.Errorf("mapping is required")
	}
	// Tokens issued before hostnames were lowercased carry the mixed-case code.
	if !strings.EqualFold(claims.Subdomain, subdomain) {
		return fmt.Errorf("subdomain claim %q does not match %q", claims.Subdomain, subdomain)
	}
	if claims.SandboxID != mapping.SandboxID {
		return fmt.Errorf("sandbox claim %q does not match %q", claims.SandboxID, mapping.SandboxID)
	}
	if claims.Port != mapping.Port {
		return fmt.Errorf("port claim %d does not match %d", claims.Port, mapping.Port)
	}
	if claims.TenantID == "" || mapping.TenantID == "" || claims.TenantID != mapping.TenantID {
		return fmt.Errorf("tenant claim does not match mapping tenant")
	}
	return nil
}

func logPreviewProxyAudit(event, subdomain string, mapping *sandbox.PortMapping, tokenSource string) *logger.Entry {
	fields := []interface{}{
		"subdomain", subdomain,
		"token_source", tokenSource,
	}
	if mapping != nil {
		fields = append(fields,
			"sandbox_id", mapping.SandboxID,
			"tenant_id", mapping.TenantID,
			"port", mapping.Port,
		)
	}
	return logger.WithFields(fields...).WithLogEvent(event)
}

// ServeByID handles header-based and path-based routing using sandbox ID + port.
func (h *ProxyHandler) ServeByID(w http.ResponseWriter, r *http.Request, sandboxID, portStr, rewritePath string) {
	port, err := strconv.Atoi(portStr)
	if err != nil {
		http.Error(w, `{"error":"invalid port"}`, http.StatusBadRequest)
		return
	}

	ctx, cancel := h.lookupContext(r)
	defer cancel()

	mapping, err := h.lookup.LookupPortMappingByID(ctx, sandboxID, port)
	if productionLookupFailed(w, err) {
		return
	}
	if err != nil {
		logger.WithFields("sandbox_id", sandboxID, "port", port, "error", err.Error()).
			Debug("gateway: port mapping not found")
		http.Error(w, `{"error":"port mapping not found"}`, http.StatusNotFound)
		return
	}
	if rewritePath != "" && h.signer != nil && !isLocalPreviewHost(r.Host) {
		ok, err := h.routeCookieMatchesMapping(r, mapping)
		if productionLookupFailed(w, err) {
			return
		}
		if !ok {
			http.Error(w, `{"error":"path preview route requires signed route cookie"}`, http.StatusForbidden)
			return
		}
	}

	// Rewrite path for path-based routing — strip the /_sandbox/{id}/port/{port} prefix.
	if rewritePath != "" {
		r.URL.Path = rewritePath

		// Set a cookie so subsequent root-relative requests (e.g. /@vite/client,
		// /src/main.js) from the same browser can be routed to this sandbox.
		h.setRouteCookie(w, r, mapping)
	}

	h.proxyToBackend(w, r, mapping, h.transport.Transport())
}

func (h *ProxyHandler) previewTunnelTransport(requestCtx context.Context, mapping *sandbox.PortMapping) *http.Transport {
	transport := h.previewTransport.Clone()
	// The stream belongs to this request, including an upgraded connection.
	transport.DisableKeepAlives = true
	fallback := &net.Dialer{Timeout: 10 * time.Second}
	transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		// http.Transport can detach dials from request cancellation for
		// pooling. Bind this non-pooled stream to the actual request.
		conn, err := h.portDialer.DialPort(requestCtx, mapping.SandboxID, mapping.Port)
		if errors.Is(err, sandbox.ErrPortForwardUnsupported) {
			return fallback.DialContext(ctx, network, mapping.BackendTarget)
		}
		return conn, err
	}
	return transport
}

// proxyToBackend creates a reverse proxy and forwards the request.
func (h *ProxyHandler) proxyToBackend(w http.ResponseWriter, r *http.Request, mapping *sandbox.PortMapping, transport http.RoundTripper) {
	if !h.tenantActive(r.Context(), mapping.TenantID) {
		logger.WithFields("tenant_id", mapping.TenantID, "sandbox_id", mapping.SandboxID, "port", mapping.Port).
			Info("gateway: refusing preview; instance is paused")
		sandbox.WriteInstancePaused(w)
		return
	}
	target, err := url.Parse("http://" + mapping.BackendTarget)
	if err != nil {
		http.Error(w, `{"error":"invalid backend target"}`, http.StatusInternalServerError)
		return
	}

	if h.traffic != nil || h.recordAccess {
		started := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		w = sw
		defer func() {
			if h.recordAccess {
				// Preview URLs, headers and arbitrary HTTP method strings can contain credentials.
				method := r.Method
				switch method {
				case "GET", "HEAD", "POST", "PUT", "DELETE", "PATCH", "OPTIONS", "CONNECT", "TRACE":
				default:
					method = "OTHER"
				}
				logger.WithCategory(logger.CategoryOperational).WithLogEvent("sandbox.ingress").SetFields(
					"tenant_id", mapping.TenantID, "sandbox_id", mapping.SandboxID,
					"port", mapping.Port, "http_method", method,
					"http_status", sw.status, "duration_ms", time.Since(started).Milliseconds(),
				).Info("Sandbox preview request")
			}
			// A client that left before the app answered gets a 502 from the
			// error handler; that is not the app failing, so it isn't counted.
			if h.traffic == nil || (r.Context().Err() != nil && sw.status >= 500) {
				return
			}
			h.traffic.RecordIngress(mapping.TenantID, mapping.SandboxID, mapping.Port, sw.status)
		}()
	}

	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.FlushInterval = -1 // SSE/streaming support
	proxy.Transport = transport

	// A frame-ancestors directive takes precedence over upstream X-Frame-Options.
	// Retain an application's framing opt-out when embedding a signed preview.
	if w.Header().Get("Content-Security-Policy") != "" {
		proxy.ModifyResponse = func(resp *http.Response) error {
			if resp.Header.Get("X-Frame-Options") != "" {
				resp.Header.Add("Content-Security-Policy", "frame-ancestors 'none'")
			}
			return nil
		}
	}

	proxy.ErrorHandler = func(rw http.ResponseWriter, req *http.Request, proxyErr error) {
		logger.WithFields("target", mapping.BackendTarget, "sandbox_id", mapping.SandboxID, "error", proxyErr.Error()).
			Warn("gateway: proxy error")
		rw.Header().Set("Content-Type", "application/json")
		rw.WriteHeader(http.StatusBadGateway)
		var notListening *sandbox.PortNotListeningError
		if errors.As(proxyErr, &notListening) {
			_ = json.NewEncoder(rw).Encode(map[string]string{
				"error": fmt.Sprintf("nothing is listening on port %d inside the sandbox", mapping.Port),
			})
			return
		}
		_ = json.NewEncoder(rw).Encode(map[string]string{
			"error":   "proxy error",
			"detail":  proxyErr.Error(),
			"target":  mapping.BackendTarget,
			"sandbox": mapping.SandboxID,
		})
	}

	if h.guardUpgrade != nil && r.Header.Get("Upgrade") != "" {
		h.guardUpgrade(w, r, mapping, proxy)
		return
	}
	proxy.ServeHTTP(w, r)
}

// ServeCookieFallback handles unmatched requests using the _sbx_route cookie
// set by path-based routing. This reliably catches all root-relative URLs
// (/@vite/client, /src/main.js, /node_modules/...) regardless of nesting
// depth, because the cookie persists across all requests from the same origin.
func (h *ProxyHandler) ServeCookieFallback(w http.ResponseWriter, r *http.Request) bool {
	ctx, cancel := h.lookupContext(r)
	defer cancel()

	mapping, err := h.lookupRouteCookieMapping(ctx, r)
	if productionLookupFailed(w, err) {
		return true
	}
	if mapping == nil {
		return false
	}

	h.proxyToBackend(w, r, mapping, h.transport.Transport())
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

	ctx, cancel := h.lookupContext(r)
	defer cancel()

	mapping, err := h.lookup.LookupPortMappingByID(ctx, result.SandboxID, port)
	if err != nil {
		return productionLookupFailed(w, err)
	}
	if h.signer != nil {
		ok, err := h.routeCookieMatchesMapping(r, mapping)
		if !ok {
			return productionLookupFailed(w, err)
		}
	}

	h.proxyToBackend(w, r, mapping, h.transport.Transport())
	return true
}

func (h *ProxyHandler) setRouteCookie(w http.ResponseWriter, r *http.Request, mapping *sandbox.PortMapping) {
	value := mapping.SandboxID + ":" + strconv.Itoa(mapping.Port)
	if h.signer != nil {
		token, err := h.signer.Sign(previewtoken.Claims{
			SandboxID: mapping.SandboxID,
			Subdomain: mapping.Subdomain,
			TenantID:  mapping.TenantID,
			Port:      mapping.Port,
		}, previewtoken.CookieMaxAge)
		if err != nil {
			logger.WithFields("sandbox_id", mapping.SandboxID, "port", mapping.Port, "error", err.Error()).
				Warn("gateway: failed to sign sandbox route cookie")
			return
		}
		value = token
	}
	http.SetCookie(w, &http.Cookie{
		Name:     routeCookieName,
		Value:    value,
		Path:     "/",
		MaxAge:   int(previewtoken.CookieMaxAge.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   r.TLS != nil,
	})
}

// Denied previews retain the existing missing-mapping response. A failed
// authorization check must stop fallbacks instead of trying another route.
func productionLookupFailed(w http.ResponseWriter, err error) bool {
	if !errors.Is(err, sandbox.ErrProductionUnavailable) {
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, `{"error":"production access check unavailable"}`, http.StatusServiceUnavailable)
	return true
}

func (h *ProxyHandler) lookupRouteCookieMapping(ctx context.Context, r *http.Request) (*sandbox.PortMapping, error) {
	cookie, err := r.Cookie(routeCookieName)
	if err != nil || cookie.Value == "" {
		return nil, nil
	}
	if h.signer != nil {
		claims, err := h.signer.Verify(cookie.Value)
		if err != nil {
			return nil, nil
		}
		mapping, err := h.lookup.LookupPortMappingByID(ctx, claims.SandboxID, claims.Port)
		if err != nil {
			return nil, err
		}
		if err := validatePreviewClaimsAgainstMapping(claims, claims.Subdomain, mapping); err != nil {
			return nil, nil
		}
		return mapping, nil
	}
	parts := strings.SplitN(cookie.Value, ":", 2)
	if len(parts) != 2 {
		return nil, nil
	}
	port, err := strconv.Atoi(parts[1])
	if err != nil {
		return nil, nil
	}
	return h.lookup.LookupPortMappingByID(ctx, parts[0], port)
}

func (h *ProxyHandler) routeCookieMatchesMapping(r *http.Request, mapping *sandbox.PortMapping) (bool, error) {
	ctx, cancel := h.lookupContext(r)
	defer cancel()
	candidate, err := h.lookupRouteCookieMapping(ctx, r)
	return candidate != nil && candidate.SandboxID == mapping.SandboxID && candidate.Port == mapping.Port, err
}

func isLocalPreviewHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	return host == "localhost" || host == "127.0.0.1" || host == "0.0.0.0" || strings.HasSuffix(host, ".localhost")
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

// statusWriter remembers the status written to the client. Unwrap lets
// http.ResponseController reach the real writer's Flush and Hijack, which the
// reverse proxy uses for streaming and upgraded connections.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 || w.status < 200 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
