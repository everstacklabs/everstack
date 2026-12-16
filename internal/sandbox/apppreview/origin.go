// Package apppreview renders public applications in an offline Chromium.
// No browser request is ever continued on the network. An anonymous,
// origin-bound reader supplies the allowed responses over the CDP pipe.
package apppreview

import (
	"context"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/go-rod/rod/lib/proto"
)

const (
	maxDownload  = 8 << 20 // includes headers, failed requests, redirects and the icon
	maxResource  = 3 << 20
	maxIconFile  = 256 << 10
	maxRequests  = 80
	maxRedirects = 4
	maxURL       = 4096
	// Header sandbox restrictions apply even if the page replaces its DOM.
	// No popups, forms, dialogs, downloads, frames, plugins or workers.
	capturePolicy = "sandbox allow-scripts allow-same-origin; default-src 'self' data:; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; connect-src 'self'; frame-src 'none'; object-src 'none'; worker-src 'none'; form-action 'none'; base-uri 'self'"
)

var (
	errBlocked    = errors.New("app preview request denied")
	errLimit      = errors.New("app preview limit reached")
	errCapture    = errors.New("app preview unavailable")
	canonicalHost = regexp.MustCompile(`^app-[a-f0-9]{32}\.[a-z0-9.-]+$`)
)

type originReader struct {
	origin              *url.URL
	dial                func(context.Context) (net.Conn, error)
	remaining           atomic.Int64
	requests, redirects int
}

func newReader(address string, dial func(context.Context) (net.Conn, error)) (*originReader, error) {
	u, err := url.Parse(address)
	if err != nil || dial == nil || u.Scheme != "https" || !canonicalHost.MatchString(u.Hostname()) ||
		u.User != nil || u.Opaque != "" || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, errBlocked
	}
	r := &originReader{origin: u, dial: dial}
	r.remaining.Store(maxDownload)
	return r, nil
}

func (r *originReader) allowed(u *url.URL) bool {
	return u != nil && u.Scheme == r.origin.Scheme && u.Host == r.origin.Host && u.User == nil && u.Opaque == "" &&
		strings.HasPrefix(u.Path, "/") && !strings.HasPrefix(u.Path, "//") && !strings.Contains(u.Path, `\`) && len(u.String()) <= maxURL
}

type budgetConn struct {
	net.Conn
	remaining *atomic.Int64
}

// Charge the actual reads, not Content-Length. This also bounds framing,
// 1xx responses and chunked bodies from a guest that lies about its size.
func (c budgetConn) Read(p []byte) (int, error) {
	for {
		left := c.remaining.Load()
		if left <= 0 {
			return 0, errLimit
		}
		size := min(int64(len(p)), left)
		if !c.remaining.CompareAndSwap(left, left-size) {
			continue
		}
		n, err := c.Conn.Read(p[:size])
		c.remaining.Add(size - int64(n))
		return n, err
	}
}

type resource struct {
	status   int
	mime     string
	body     []byte
	location string
	policies []string
}

// Server redirects and client-initiated main-frame navigations consume
// the same small budget, including hops made while obtaining the icon.
func (r *originReader) redirect() error {
	if r.redirects >= maxRedirects {
		return errLimit
	}
	r.redirects++
	return nil
}

// Always construct a fresh GET. No cookie jar, ambient proxy, authentication,
// browser headers, redirects or fallback dialer. The ingress and this reader
// use the same public guest mapping and forwarded scheme.
func (r *originReader) get(ctx context.Context, address string, limit int) (resource, error) {
	var out resource
	if len(address) > maxURL {
		return out, errBlocked
	}
	u, err := url.Parse(address)
	if err != nil || !r.allowed(u) {
		return out, errBlocked
	}
	if r.requests >= maxRequests || r.remaining.Load() <= 0 {
		return out, errLimit
	}
	r.requests++
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	tr := &http.Transport{
		DisableKeepAlives: true, DisableCompression: true,
		MaxResponseHeaderBytes: 16 << 10,
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			conn, err := r.dial(ctx)
			if err != nil {
				return nil, errBlocked
			}
			return budgetConn{conn, &r.remaining}, nil
		},
	}
	// The tunnel terminates inside the guest, where the public app speaks
	// HTTP. Chromium still sees its canonical HTTPS origin.
	guest := *u
	guest.Scheme = "http"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, guest.String(), nil)
	if err != nil {
		return out, errBlocked
	}
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("User-Agent", "Everstack-Preview/1")
	resp, err := tr.RoundTrip(req)
	if err != nil {
		return out, errCapture
	}
	defer resp.Body.Close()
	out.status = resp.StatusCode
	if limit == 0 { // Readiness: require a success without following any redirect.
		if out.status < 200 || out.status >= 300 {
			return out, errCapture
		}
		return out, nil
	}
	switch out.status {
	case 301, 302, 303, 307, 308:
		if err := r.redirect(); err != nil {
			return out, err
		}
		raw := resp.Header.Get("Location")
		next, err := u.Parse(raw)
		if raw == "" || err != nil || !r.allowed(next) {
			return out, errBlocked
		}
		out.location = next.String()
		return out, nil
	}
	if out.status < 200 || out.status >= 300 {
		return out, errCapture
	}
	if enc := resp.Header.Get("Content-Encoding"); enc != "" && !strings.EqualFold(enc, "identity") {
		return out, errBlocked
	}
	if disposition := resp.Header.Get("Content-Disposition"); disposition != "" {
		kind, _, err := mime.ParseMediaType(disposition)
		if err != nil || kind != "inline" {
			return out, errBlocked
		}
	}
	if resp.ContentLength > int64(limit) {
		return out, errLimit
	}
	out.body, err = io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil || len(out.body) > limit {
		return resource{}, errLimit
	}
	out.mime = resp.Header.Get("Content-Type")
	if out.mime == "" {
		out.mime = http.DetectContentType(out.body)
	}
	out.policies = resp.Header.Values("Content-Security-Policy")
	return out, nil
}

func (r resource) response(id proto.FetchRequestID) proto.FetchFulfillRequest {
	result := proto.FetchFulfillRequest{RequestID: id, ResponseCode: r.status, Body: r.body}
	add := func(name, value string) {
		result.ResponseHeaders = append(result.ResponseHeaders, &proto.FetchHeaderEntry{Name: name, Value: value})
	}
	if r.location != "" {
		add("Location", r.location)
		result.Body = []byte{} // CDP expects empty base64, not JSON null.
		return result
	}
	add("Content-Type", r.mime)
	add("X-Content-Type-Options", "nosniff")
	add("Content-Security-Policy", capturePolicy)
	for _, p := range r.policies {
		add("Content-Security-Policy", p)
	}
	return result
}
