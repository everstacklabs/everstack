package ui

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestStaticFileServerCachesHashedAssetsAndGzips(t *testing.T) {
	js := strings.Repeat("console.log('everstack');\n", 200)
	s := newStaticFileServer(fstest.MapFS{
		"assets/index-abc123.js": {Data: []byte(js)},
		"manifest.json":          {Data: []byte(`{"name":"x"}`)},
		"logo.png":               {Data: bytes.Repeat([]byte{1}, 4096)},
	})

	t.Run("hashed asset, gzip accepted", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/assets/index-abc123.js", nil)
		req.Header.Set("Accept-Encoding", "gzip, deflate, br")
		rec := httptest.NewRecorder()
		s.serve(rec, req, "assets/index-abc123.js")

		if got := rec.Header().Get("Cache-Control"); got != immutableAssetCacheControl {
			t.Fatalf("Cache-Control = %q", got)
		}
		if rec.Header().Get("Content-Encoding") != "gzip" {
			t.Fatalf("expected gzip, got %q", rec.Header().Get("Content-Encoding"))
		}
		if rec.Header().Get("Vary") != "Accept-Encoding" {
			t.Fatalf("Vary = %q", rec.Header().Get("Vary"))
		}
		if rec.Header().Get("Content-Type") != "application/javascript" {
			t.Fatalf("Content-Type = %q", rec.Header().Get("Content-Type"))
		}
		zr, err := gzip.NewReader(rec.Body)
		if err != nil {
			t.Fatal(err)
		}
		plain, _ := io.ReadAll(zr)
		if string(plain) != js {
			t.Fatal("gzip body does not round-trip")
		}
	})

	t.Run("no gzip when refused", func(t *testing.T) {
		for _, ae := range []string{"", "br", "gzip;q=0"} {
			req := httptest.NewRequest(http.MethodGet, "/assets/index-abc123.js", nil)
			req.Header.Set("Accept-Encoding", ae)
			rec := httptest.NewRecorder()
			s.serve(rec, req, "assets/index-abc123.js")
			if rec.Header().Get("Content-Encoding") != "" || rec.Body.String() != js {
				t.Fatalf("Accept-Encoding %q: got encoded or wrong body", ae)
			}
		}
	})

	t.Run("unhashed file stays uncached", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/manifest.json", nil)
		rec := httptest.NewRecorder()
		s.serve(rec, req, "manifest.json")
		if !strings.Contains(rec.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
		}
	})

	t.Run("binary is not gzipped", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/logo.png", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		s.serve(rec, req, "logo.png")
		if rec.Header().Get("Content-Encoding") != "" || rec.Body.Len() != 4096 {
			t.Fatal("png should be sent as is")
		}
	})
}
