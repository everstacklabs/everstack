//go:build !ui_embed

package ui

import (
	"io/fs"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

var (
	uiDist = "apps/web/out"
)

// NewSPAHandler serves a built single-page app (SPA) from disk with a
// fallback to index.html for client-side routes.
//
// It serves from MF_UI_DIST if set; otherwise tries apps/web/out then apps/web/dist.
func NewSPAHandler() http.Handler {
	// Prefer dev proxy for hot-reload if configured
	if proxy := strings.TrimSpace(os.Getenv("MF_UI_PROXY_URL")); proxy != "" {
		if u, err := url.Parse(proxy); err == nil {
			rp := httputil.NewSingleHostReverseProxy(u)
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				rp.ServeHTTP(w, r)
			})
		}
	}

	// Select root directory
	var root string
	{
		candidates := []string{
			strings.TrimSpace(os.Getenv("MF_UI_DIST")),
			uiDist,
		}
		for _, c := range candidates {
			if c == "" {
				continue
			}
			if info, err := os.Stat(c); err == nil && info.IsDir() {
				root = filepath.Clean(c)
				break
			}
		}
		if root == "" {
			root = filepath.Clean(uiDist)
		}
	}

	// Optionally load Next.js routes-manifest.json for redirects/rewrites/headers
	// MF_UI_ROUTES_MANIFEST can override the lookup directory (defaults to root)
	var nextRules *compiledNext
	if nextDir := strings.TrimSpace(os.Getenv("MF_UI_ROUTES_MANIFEST")); nextDir != "" {
		nextRules = loadNextManifest(nextDir)
	} else {
		nextRules = loadNextManifest(root)
	}

	// Use a disk-backed file server
	fsys := os.DirFS(root)
	fileServer := http.FileServer(http.Dir(root))

	// Helper to check if a path exists in the FS and is a file
	exists := func(name string) bool {
		info, err := fs.Stat(fsys, name)
		return err == nil && !info.IsDir()
	}

	// Trailing slash behavior: "add" | "remove" | other = no redirect
	trailing := strings.ToLower(strings.TrimSpace(os.Getenv("MF_UI_TRAILING_SLASH")))

	// Optionally disable HTTP caching for rapid local iteration
	noCache := strings.EqualFold(strings.TrimSpace(os.Getenv("MF_UI_NO_CACHE")), "1") ||
		strings.EqualFold(strings.TrimSpace(os.Getenv("MF_UI_NO_CACHE")), "true")

	setNoCache := func(h http.Header) {
		if noCache {
			h.Set("Cache-Control", "no-cache, no-store, must-revalidate")
			h.Set("Pragma", "no-cache")
			h.Set("Expires", "0")
		}
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Next.js redirects/headers/rewrites via routes-manifest.json (best-effort)
		if nextRules != nil {
			// Redirects
			for _, rd := range nextRules.Redirects {
				if m := rd.re.FindStringSubmatch(r.URL.Path); m != nil {
					dest := replaceWithGroups(rd.dest, m)
					if strings.HasPrefix(dest, "/") {
						http.Redirect(w, r, dest, rd.code)
						return
					}
				}
			}
			// Headers
			for _, hh := range nextRules.Headers {
				if hh.re.MatchString(r.URL.Path) {
					for _, kv := range hh.set {
						w.Header().Set(kv[0], kv[1])
					}
					break
				}
			}
			// Rewrites (only change URL.Path if matches)
			rewriteOnce := func(list []compiledRewrite) bool {
				for _, rw := range list {
					if m := rw.re.FindStringSubmatch(r.URL.Path); m != nil {
						dest := replaceWithGroups(rw.dest, m)
						if strings.HasPrefix(dest, "/") {
							r.URL.Path = dest
							return true
						}
					}
				}
				return false
			}
			_ = rewriteOnce(nextRules.Rewrites.BeforeFiles)
		}

		// Attempt to serve the exact file first
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p == "" {
			p = "index.html"
		}

		// Trailing slash redirects to match Next.js expectations when exporting
		switch trailing {
		case "add":
			// If requesting "/path" and there is a directory page at /path/index.html, redirect to "/path/"
			if !strings.HasSuffix(r.URL.Path, "/") && exists(filepath.Join(p, "index.html")) {
				http.Redirect(w, r, r.URL.Path+"/", http.StatusPermanentRedirect)
				return
			}
		case "remove":
			// If requesting "/path/" and there is a standalone file /path.html, redirect to "/path"
			if strings.HasSuffix(r.URL.Path, "/") {
				pp := strings.TrimSuffix(p, "/")
				if pp != "" && exists(pp+".html") {
					http.Redirect(w, r, "/"+pp, http.StatusPermanentRedirect)
					return
				}
			}
		}

		// 1) Exact file (e.g., app.js, styles.css, index.html)
		if exists(p) {
			setNoCache(w.Header())
			fileServer.ServeHTTP(w, r)
			return
		}

		// 2) Nested route directories from static exports (e.g., keys/index.html)
		if exists(filepath.Join(p, "index.html")) {
			setNoCache(w.Header())
			r2 := r.Clone(r.Context())
			r2.URL.Path = "/" + filepath.ToSlash(filepath.Join(p, "index.html"))
			fileServer.ServeHTTP(w, r2)
			return
		}

		// 3) Extensionless html files (e.g., about.html)
		if !strings.Contains(p, ".") && exists(p+".html") {
			setNoCache(w.Header())
			r2 := r.Clone(r.Context())
			r2.URL.Path = "/" + p + ".html"
			fileServer.ServeHTTP(w, r2)
			return
		}

		// 4) SPA fallback to root index.html
		if exists("index.html") {
			setNoCache(w.Header())
			r2 := r.Clone(r.Context())
			r2.URL.Path = "/index.html"
			fileServer.ServeHTTP(w, r2)
			return
		}

		// 5) Serve exported 404 page if present
		if exists("404.html") {
			setNoCache(w.Header())
			w.WriteHeader(http.StatusNotFound)
			r2 := r.Clone(r.Context())
			r2.URL.Path = "/404.html"
			fileServer.ServeHTTP(w, r2)
			return
		}

		// Nothing to serve
		http.NotFound(w, r)
	})
}
