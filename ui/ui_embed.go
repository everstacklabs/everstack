//go:build ui_embed

package ui

import (
	"embed"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"strings"
	"time"
)

//go:embed all:dist
var embeddedUI embed.FS

// NewSPAHandler serves the embedded single-page app with fallback to index.html for client-side routes.
func NewSPAHandler() http.Handler {
	// Strip the "dist" prefix from the embedded filesystem
	uiFS, err := fs.Sub(embeddedUI, "dist")
	if err != nil {
		panic("failed to create sub-filesystem from embedded UI: " + err.Error())
	}

	// Helper to check if a path exists in the FS and is a file
	exists := func(name string) bool {
		info, err := fs.Stat(uiFS, name)
		return err == nil && !info.IsDir()
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Clean the path
		path := strings.TrimPrefix(r.URL.Path, "/")
		if path == "" {
			path = "index.html"
		}

		// 1) Try to serve the exact file
		if exists(path) {
			w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
			w.Header().Set("Pragma", "no-cache")
			w.Header().Set("Expires", "0")

			file, err := uiFS.Open(path)
			if err != nil {
				http.Error(w, "File not found", http.StatusNotFound)
				return
			}
			defer file.Close()

			// Set content type
			if strings.HasSuffix(path, ".js") {
				w.Header().Set("Content-Type", "application/javascript")
			} else if strings.HasSuffix(path, ".css") {
				w.Header().Set("Content-Type", "text/css")
			} else if strings.HasSuffix(path, ".html") {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
			}

			if stat, err := file.Stat(); err == nil {
				w.Header().Set("Content-Length", fmt.Sprintf("%d", stat.Size()))
			}

			if seeker, ok := file.(io.ReadSeeker); ok {
				http.ServeContent(w, r, path, time.Time{}, seeker)
			} else {
				io.Copy(w, file)
			}
			return
		}

		// 2) SPA fallback: serve index.html for client-side routes with runtime env injection
		if exists("index.html") {
			w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
			w.Header().Set("Pragma", "no-cache")
			w.Header().Set("Expires", "0")
			w.Header().Set("Content-Type", "text/html; charset=utf-8")

			file, err := uiFS.Open("index.html")
			if err != nil {
				http.Error(w, "Index file not found", http.StatusNotFound)
				return
			}
			defer file.Close()

			b, _ := io.ReadAll(file)
			scheme := "http"
			if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
				scheme = "https"
			}
			host := r.Header.Get("X-Forwarded-Host")
			if host == "" {
				host = r.Host
			}
			cloudURL := os.Getenv("EVS_CLOUD_URL")
			posthogKey := os.Getenv("EVS_POSTHOG_KEY")
			posthogHost := os.Getenv("EVS_POSTHOG_HOST")
			envObj := fmt.Sprintf("{VITE_API_BASE_URL: '%s://%s'", scheme, host)
			if cloudURL != "" {
				envObj += fmt.Sprintf(", CLOUD_URL: '%s'", cloudURL)
			}
			if posthogKey != "" {
				envObj += fmt.Sprintf(", POSTHOG_KEY: '%s'", posthogKey)
			}
			if posthogHost != "" {
				envObj += fmt.Sprintf(", POSTHOG_HOST: '%s'", posthogHost)
			}
			envObj += "}"
			inject := fmt.Sprintf("<script>window.__env=Object.assign(window.__env||{}, %s);</script>", envObj)
			html := string(b)
			if idx := strings.Index(strings.ToLower(html), "</head>"); idx != -1 {
				html = html[:idx] + inject + html[idx:]
			} else {
				html = inject + html
			}
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(html)))
			io.WriteString(w, html)
			return
		}

		// 3) Nothing found
		http.NotFound(w, r)
	})
}
