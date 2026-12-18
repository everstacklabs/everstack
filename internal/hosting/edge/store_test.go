package edge

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/moderation"
)

const (
	testBucket = "private-sites"
	fileKey    = "sites/demo/v1/guide/hello world.html"
)

func testStore(t *testing.T, handler func(*http.Request, grant, http.ResponseWriter)) *Store {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		parts := strings.Split(strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer "), ".")
		var g grant
		if len(parts) != 2 || req.URL.RequestURI() != "/v1/sites" {
			t.Error("invalid authorization or URL")
			w.WriteHeader(403)
			return
		}
		data, err := base64.RawURLEncoding.DecodeString(parts[0])
		sig, errSig := base64.RawURLEncoding.DecodeString(parts[1])
		if err != nil || errSig != nil || !ed25519.Verify(pub, []byte("evs-sites-v1."+parts[0]), sig) ||
			json.Unmarshal(data, &g) != nil || g.Host != req.Host || g.Exp <= time.Now().Unix() {
			t.Error("invalid Sites permission")
			w.WriteHeader(403)
			return
		}
		if g.Op != "upload" && g.Exp > time.Now().Add(61*time.Second).Unix() {
			t.Error("long-lived control permission")
		}
		if g.Size > 0 && (req.ContentLength != g.Size || req.Header.Get("Content-Type") != g.Type) {
			t.Error("body metadata differs from signed metadata")
		}
		if g.SHA256 != "" {
			data, _ := io.ReadAll(req.Body)
			sum := sha256.Sum256(data)
			if g.SHA256 != hex.EncodeToString(sum[:]) {
				t.Error("body digest mismatch")
			}
			req.Body = io.NopCloser(bytes.NewReader(data))
		}
		handler(req, g, w)
	}))
	t.Cleanup(server.Close)
	s, err := New("https://control.example", testBucket, base64.RawURLEncoding.EncodeToString(priv.Seed()))
	if err != nil {
		t.Fatal(err)
	}
	s.host = strings.TrimPrefix(server.URL, "https://")
	s.client.Transport = server.Client().Transport
	return s
}

func TestSignedWorkerOperations(t *testing.T) {
	ctx := context.Background()
	s := testStore(t, func(req *http.Request, g grant, w http.ResponseWriter) {
		if g.Key != fileKey && g.Op != "list" && g.Op != "moderate" {
			t.Error("unexpected object key")
		}
		switch g.Op {
		case "upload":
			if req.Method != "PUT" || g.Size != 5 || g.Type != "text/plain" || g.SHA256 != "" || req.Header.Get("If-None-Match") != "*" || g.Exp < time.Now().Add(14*time.Minute).Unix() {
				t.Error("invalid create-only upload")
			}
		case "put":
			if req.Method != "PUT" || g.SHA256 == "" {
				t.Error("missing signed body")
			}
			w.Header().Set("ETag", "ok")
		case "head", "get":
			if strings.ToLower(req.Method) != g.Op {
				t.Error("wrong read verb")
			}
			w.Header().Set("Content-Length", "5")
			w.Header().Set("Content-Type", "text/plain")
			if g.Op == "get" {
				fmt.Fprint(w, "hello")
			}
		case "list":
			if req.Method != "GET" || g.Key != "sites/demo/" {
				t.Error("unexpected list scope")
			}
			if g.Cursor == "" {
				fmt.Fprint(w, `{"objects":[{"key":"sites/demo/manifest.json","size":37}],"cursor":"page2"}`)
				return
			}
			if g.Cursor != "page2" {
				t.Error("unexpected cursor")
			}
			fmt.Fprint(w, `{"objects":[{"key":"sites/demo/v1/guide/hello world.html","size":5}]}`)
		case "delete":
			if req.Method != "DELETE" {
				t.Error("unexpected verb")
			}
			w.WriteHeader(204)
		case "moderate":
			data, _ := io.ReadAll(req.Body)
			if g.Key != "demo" || g.SHA256 == "" || g.Type != "application/json" || string(data) != `{"site_id":"site-id","generation":7,"disabled":true}` {
				t.Error("unexpected moderation projection")
			}
		default:
			t.Error("unexpected operation")
		}
	})
	location, headers, err := s.PutPresignedURL(ctx, testBucket, fileKey, "text/plain", 5, 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest("PUT", location, strings.NewReader("hello"))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if tag, err := s.Put(ctx, testBucket, fileKey, "text/plain", strings.NewReader("hello")); err != nil || tag != "ok" {
		t.Fatal(tag, err)
	}
	if size, kind, err := s.Head(ctx, testBucket, fileKey); err != nil || size != 5 || kind != "text/plain" {
		t.Fatal(size, kind, err)
	}
	obj, err := s.Get(ctx, testBucket, fileKey)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(obj.Body)
	obj.Body.Close()
	if err != nil || string(data) != "hello" {
		t.Fatal(err)
	}
	items, err := s.List(ctx, testBucket, "sites/demo/")
	if err != nil || len(items) != 2 || items[1].Key != fileKey || items[1].SizeBytes != 5 {
		t.Fatal(items, err)
	}
	if err = s.Delete(ctx, testBucket, fileKey); err != nil {
		t.Fatal(err)
	}
	if err = s.Apply(ctx, moderation.Action{Slug: "demo", Kind: moderation.ActionKindTakedown, SiteID: "site-id", Generation: 7}); err != nil {
		t.Fatal(err)
	}
}

func TestWorkerRejectsCrossScopeAndMalformedOperations(t *testing.T) {
	ctx := context.Background()
	s := testStore(t, func(*http.Request, grant, http.ResponseWriter) { t.Error("reached Worker") })
	seed := base64.RawURLEncoding.EncodeToString(s.signer.Seed())
	for _, origin := range []string{"http://demo.test", "https://x@demo.test", "https://demo.test?bad", "https://demo.test/upload", "https://demo.test:8443", ""} {
		if _, err := New(origin, testBucket, seed); err == nil {
			t.Errorf("accepted origin %q", origin)
		}
	}
	for _, key := range []string{"sites/demo/manifest.json", "sites/ssh/v1/file", "sites/demo/v0/file", "sites/demo/v1/../manifest.json", "sites/demo/v1/a//b", "sites/demo/v1/", strings.Repeat("a", 1025)} {
		if _, _, err := s.PutPresignedURL(ctx, testBucket, key, "text/plain", 5, maxUploadTTL); err == nil {
			t.Error("signed invalid upload")
		}
	}
	if _, _, err := s.PutPresignedURL(ctx, testBucket, fileKey, "text/plain", 5, maxUploadTTL+1); err == nil {
		t.Error("accepted excessive TTL")
	}
	if _, err := s.Get(ctx, "elsewhere", fileKey); err == nil {
		t.Error("read different bucket")
	}
	if _, err := s.List(ctx, testBucket, "sites/"); err == nil {
		t.Error("listed all tenants")
	}
	if _, err := s.GetPresignedURL(ctx, testBucket, fileKey, time.Minute); err == nil {
		t.Error("created public read URL")
	}
	if err := s.Apply(ctx, moderation.Action{Slug: "demo"}); err == nil {
		t.Error("accepted invalid decision")
	}
}

func TestWorkerFailureDoesNotReleaseReservationsOrFollowRedirects(t *testing.T) {
	ctx := context.Background()
	for _, payload := range []string{`{}`, `{"objects":[{"key":"sites/other/v1/file"}]}`, `{"objects":[],"cursor":"repeat"}`, `bad`, `redirect`} {
		s := testStore(t, func(req *http.Request, g grant, w http.ResponseWriter) {
			if payload == "redirect" {
				http.Redirect(w, req, "/must-not-follow", 307)
				return
			}
			fmt.Fprint(w, payload)
		})
		if _, err := s.List(ctx, testBucket, "sites/demo/"); err == nil || strings.Contains(err.Error(), payload) {
			t.Error("unsafe list failure")
		}
	}
}
