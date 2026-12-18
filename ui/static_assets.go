package ui

import (
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// Vite writes content-hashed bundles under assets/. A changed file gets a new
// name, so these can be cached forever; index.html (which names them) stays
// uncached so a deploy is picked up on the next load.
const immutableAssetCacheControl = "public, max-age=31536000, immutable"

// gzipMinBytes skips compressing files too small to benefit.
const gzipMinBytes = 1024

func isHashedAssetPath(path string) bool {
	return strings.HasPrefix(path, "assets/")
}

func staticContentType(path string) string {
	switch {
	case strings.HasSuffix(path, ".js"), strings.HasSuffix(path, ".mjs"):
		return "application/javascript"
	case strings.HasSuffix(path, ".css"):
		return "text/css"
	case strings.HasSuffix(path, ".html"):
		return "text/html; charset=utf-8"
	case strings.HasSuffix(path, ".svg"):
		return "image/svg+xml"
	case strings.HasSuffix(path, ".json"), strings.HasSuffix(path, ".map"):
		return "application/json"
	case strings.HasSuffix(path, ".webmanifest"):
		return "application/manifest+json"
	case strings.HasSuffix(path, ".wasm"):
		return "application/wasm"
	}
	return ""
}

func isCompressibleStatic(path string) bool {
	switch {
	case strings.HasSuffix(path, ".js"), strings.HasSuffix(path, ".mjs"),
		strings.HasSuffix(path, ".css"), strings.HasSuffix(path, ".svg"),
		strings.HasSuffix(path, ".json"), strings.HasSuffix(path, ".map"),
		strings.HasSuffix(path, ".webmanifest"), strings.HasSuffix(path, ".wasm"),
		strings.HasSuffix(path, ".txt"), strings.HasSuffix(path, ".xml"):
		return true
	}
	return false
}

func acceptsGzip(r *http.Request) bool {
	for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		token := strings.TrimSpace(part)
		name, params, _ := strings.Cut(token, ";")
		if !strings.EqualFold(strings.TrimSpace(name), "gzip") {
			continue
		}
		// "gzip;q=0" explicitly refuses gzip.
		if q, ok := strings.CutPrefix(strings.ReplaceAll(params, " ", ""), "q="); ok {
			if v, err := strconv.ParseFloat(q, 64); err == nil && v == 0 {
				return false
			}
		}
		return true
	}
	return false
}

// staticFileServer serves files from an immutable fs.FS (the embedded UI).
// Hashed assets get a long-lived cache header; compressible files are gzipped
// once and the compressed bytes kept for the life of the process.
type staticFileServer struct {
	fsys fs.FS
	gz   sync.Map // path -> []byte (gzip body), or nil entry when not worth it
}

func newStaticFileServer(fsys fs.FS) *staticFileServer {
	return &staticFileServer{fsys: fsys}
}

func (s *staticFileServer) gzipped(path string, raw []byte) []byte {
	if v, ok := s.gz.Load(path); ok {
		b, _ := v.([]byte)
		return b
	}
	var out []byte
	if len(raw) >= gzipMinBytes {
		var buf bytes.Buffer
		zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
		if err == nil {
			if _, err = zw.Write(raw); err == nil && zw.Close() == nil && buf.Len() < len(raw) {
				out = buf.Bytes()
			}
		}
	}
	actual, _ := s.gz.LoadOrStore(path, out)
	b, _ := actual.([]byte)
	return b
}

// serve writes the file at path (already known to exist and not be HTML).
func (s *staticFileServer) serve(w http.ResponseWriter, r *http.Request, path string) {
	raw, err := fs.ReadFile(s.fsys, path)
	if err != nil {
		http.Error(w, "File not found", http.StatusNotFound)
		return
	}

	h := w.Header()
	if isHashedAssetPath(path) {
		h.Set("Cache-Control", immutableAssetCacheControl)
	} else {
		h.Set("Cache-Control", "no-cache, no-store, must-revalidate")
		h.Set("Pragma", "no-cache")
		h.Set("Expires", "0")
	}
	if ct := staticContentType(path); ct != "" {
		h.Set("Content-Type", ct)
	}

	body := raw
	if isCompressibleStatic(path) {
		h.Add("Vary", "Accept-Encoding")
		if acceptsGzip(r) {
			if gz := s.gzipped(path, raw); gz != nil {
				h.Set("Content-Encoding", "gzip")
				body = gz
			}
		}
	}
	// ServeContent would honour Range against the compressed bytes; these
	// files are small enough that a plain full response is the safe choice.
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = io.Copy(w, bytes.NewReader(body))
}
