package gateway

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"net/http"
	"net/http/httputil"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/apps"
)

type AppLookup func(context.Context, string) (*sandbox.PortMapping, error)

func (g *Gateway) appLabel(r *http.Request) string {
	if g.config.AppLookup == nil {
		return ""
	}
	// Incoming HTTP requests normally carry the authority in Host only.
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	base := strings.ToLower(g.config.BaseDomain)
	// Outside the preview namespace the database only resolves a verified
	// host. Never pass an external host through the preview router.
	if g.config.PublicPreviewOnly && strings.Contains(host, ".") && host != base && !strings.HasSuffix(host, "."+base) && net.ParseIP(host) == nil {
		return host
	}
	label := extractSubdomain(host, base)
	if !apps.LabelPattern.MatchString(label) {
		return ""
	}
	return label
}

func (g *Gateway) serveApp(w http.ResponseWriter, r *http.Request, label string) {
	h := g.proxy
	var started time.Time
	if h.appTraffic != nil {
		started = time.Now()
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	mapping, err := g.config.AppLookup(ctx, label)
	cancel()
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	var record func(int)
	if err == nil && mapping != nil && mapping.Subdomain == label && mapping.HostingPlacementID != "" && h.appTraffic != nil {
		sw := &statusWriter{ResponseWriter: w}
		w = sw
		record = func(status int) {
			// A disconnected visitor can cause the reverse proxy to report a 502.
			if r.Context().Err() != nil {
				status = 499
			}
			h.appTraffic(mapping.TenantID, mapping.HostingPlacementID, started, time.Since(started), status)
			record = nil
		}
		defer func() {
			if record != nil {
				record(sw.status)
			}
		}()
	}
	if err != nil || mapping == nil || mapping.Subdomain != label || mapping.TenantID == "" || mapping.SandboxID == "" || h.portDialer == nil {
		http.Error(w, "Application unavailable", http.StatusServiceUnavailable)
		return
	}
	if !h.tenantActive(r.Context(), mapping.TenantID) {
		sandbox.WriteInstancePaused(w)
		return
	}
	if h.traffic != nil {
		sw := &statusWriter{ResponseWriter: w}
		w = sw
		defer func() { h.traffic.RecordIngress(mapping.TenantID, mapping.SandboxID, mapping.Port, sw.status) }()
	}
	// Public traffic is only ever dialed through the guest tunnel. Do not
	// fall back to a stored host port, even when a runner is out of date.
	transport := h.previewTransport.Clone()
	transport.DisableKeepAlives = true
	transport.DialContext = func(context.Context, string, string) (net.Conn, error) {
		return h.portDialer.DialPort(r.Context(), mapping.SandboxID, mapping.Port)
	}
	proxy := httputil.ReverseProxy{
		Transport: transport, FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = "http"
			pr.Out.URL.Host = pr.In.Host
			pr.SetXForwarded()
			stripPreviewCookies(pr.Out)
			for _, name := range []string{"X-Sandbox-ID", "X-Sandbox-Port", "X-Forwarded-Port"} {
				pr.Out.Header.Del(name)
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			// Measure an upgrade at the handshake, not at socket close.
			if resp.StatusCode == http.StatusSwitchingProtocols && record != nil {
				record(resp.StatusCode)
			}
			// Never allow an app to set a cookie for a sibling sandbox.
			cookies := resp.Header.Values("Set-Cookie")
			resp.Header.Del("Set-Cookie")
			for _, raw := range cookies {
				cookie, err := http.ParseSetCookie(raw)
				if err == nil && cookie.Domain == "" {
					resp.Header.Add("Set-Cookie", raw)
				}
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			var timeout net.Error
			if record != nil && errors.As(err, &timeout) && timeout.Timeout() {
				record(http.StatusGatewayTimeout)
			}
			http.Error(w, "Application unavailable", http.StatusBadGateway)
		},
	}
	proxy.ServeHTTP(w, r)
}
