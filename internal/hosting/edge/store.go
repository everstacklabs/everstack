// Package edge connects the Sites control plane to a Worker bound to one
// private R2 bucket and moderation namespace. Only the gateway has a signing
// key. The Worker never sees Cloudflare API credentials or a gateway token.
package edge

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting"
	"github.com/everstacklabs/everstack/internal/hosting/moderation"
	"github.com/everstacklabs/everstack/internal/storage"
)

type Store struct {
	host   string
	bucket string
	signer ed25519.PrivateKey
	client *http.Client
}

var _ storage.ObjectStore = (*Store)(nil)
var _ moderation.EdgeEnforcer = (*Store)(nil)

const (
	maxObjectBytes = 100 << 20
	maxUploadTTL   = 15 * time.Minute
	controlTTL     = time.Minute
)

var (
	assetKey = regexp.MustCompile(`^v[1-9][0-9]*/.+$`)
	invalid  = errors.New("invalid Sites storage request")
)

// New requires a dedicated Ed25519 seed encoded as unpadded base64url.
// Reject credential-bearing URLs and redirects, including same-origin ones.
func New(origin, bucket, seed string) (*Store, error) {
	u, err := url.Parse(origin)
	raw, decodeErr := base64.RawURLEncoding.Strict().DecodeString(seed)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.Hostname() != u.Host ||
		u.Host != strings.ToLower(u.Host) || origin != "https://"+u.Host || bucket == "" ||
		decodeErr != nil || len(raw) != ed25519.SeedSize {
		return nil, errors.New("invalid Sites Worker origin, bucket or signing seed")
	}
	return &Store{
		host: u.Host, bucket: bucket, signer: ed25519.NewKeyFromSeed(raw),
		client: &http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
	}, nil
}

// A signature grants exactly one operation. Never use the upload operation
// for the mutable manifest, KV, reads, listing, or deletion.
type grant struct {
	Host   string `json:"host"`
	Op     string `json:"op"`
	Key    string `json:"key"`
	Exp    int64  `json:"exp"`
	Size   int64  `json:"size,omitempty"`
	Type   string `json:"type,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
	Cursor string `json:"cursor,omitempty"`
}

func (s *Store) sign(g grant, ttl time.Duration) string {
	g.Host = s.host
	g.Exp = time.Now().Add(ttl).Unix()
	data, _ := json.Marshal(g)
	encoded := base64.RawURLEncoding.EncodeToString(data)
	sig := ed25519.Sign(s.signer, []byte("evs-sites-v1."+encoded))
	return "Bearer " + encoded + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func (s *Store) endpoint() string { return "https://" + s.host + "/v1/sites" }

func (s *Store) valid(bucket, key, op string) bool {
	if bucket != s.bucket || len(key) > 1024 || strings.ContainsAny(key, "\r\n\x00\\") {
		return false
	}
	rest, ok := strings.CutPrefix(key, "sites/")
	slug, tail, found := strings.Cut(rest, "/")
	if !ok || !found || !hosting.ValidSlug(slug) {
		return false
	}
	if op == "list" {
		return tail == ""
	}
	if tail == "manifest.json" {
		return op != "upload"
	}
	return assetKey.MatchString(tail) && path.Clean(key) == key
}

func (s *Store) PutPresignedURL(_ context.Context, bucket, key, mime string, size int64, ttl time.Duration) (string, map[string]string, error) {
	if !s.valid(bucket, key, "upload") || size < 1 || size > maxObjectBytes || ttl <= 0 || ttl > maxUploadTTL ||
		mime == "" || strings.ContainsAny(mime, "\r\n\x00") || strings.TrimSpace(mime) != mime {
		return "", nil, invalid
	}
	return s.endpoint(), map[string]string{
		"Authorization": s.sign(grant{Op: "upload", Key: key, Size: size, Type: mime}, ttl),
		"Content-Type":  mime, "If-None-Match": "*",
	}, nil
}

func (s *Store) GetPresignedURL(context.Context, string, string, time.Duration) (string, error) {
	return "", errors.New("Sites reads require a server request")
}

func (s *Store) do(ctx context.Context, method string, g grant, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, s.endpoint(), body)
	if err != nil {
		return nil, invalid
	}
	req.Header.Set("Authorization", s.sign(g, controlTTL))
	req.Header.Set("Accept-Encoding", "identity")
	if g.Type != "" {
		req.Header.Set("Content-Type", g.Type)
		req.ContentLength = g.Size
	}
	resp, err := s.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("Sites Worker unreachable")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		resp.Body.Close()
		return nil, fmt.Errorf("Sites Worker %s returned HTTP %d", g.Op, resp.StatusCode)
	}
	return resp, nil
}

func (s *Store) write(ctx context.Context, g grant, body io.Reader) (string, error) {
	// The gateway passes seekable readers for both agent uploads and
	// manifest writes. Hash those without copying a build into memory again.
	reader, ok := body.(io.ReadSeeker)
	if !ok {
		data, err := io.ReadAll(io.LimitReader(body, maxObjectBytes+1))
		if err != nil || len(data) > maxObjectBytes {
			return "", invalid
		}
		reader = bytes.NewReader(data)
	}
	pos, err := reader.Seek(0, io.SeekCurrent)
	if err != nil {
		return "", err
	}
	digest := sha256.New()
	n, err := io.Copy(digest, io.LimitReader(reader, maxObjectBytes+1))
	if err != nil || n == 0 || n > maxObjectBytes {
		return "", invalid
	}
	if _, err = reader.Seek(pos, io.SeekStart); err != nil {
		return "", err
	}
	g.Size, g.SHA256 = n, hex.EncodeToString(digest.Sum(nil))
	res, err := s.do(ctx, http.MethodPut, g, io.LimitReader(reader, n))
	if err != nil {
		return "", err
	}
	res.Body.Close()
	return res.Header.Get("ETag"), nil
}

func (s *Store) Put(ctx context.Context, bucket, key, mime string, body io.Reader) (string, error) {
	if !s.valid(bucket, key, "put") || mime == "" || body == nil {
		return "", invalid
	}
	return s.write(ctx, grant{Op: "put", Key: key, Type: mime}, body)
}

func (s *Store) Get(ctx context.Context, bucket, key string) (*storage.ObjectReader, error) {
	if !s.valid(bucket, key, "get") {
		return nil, invalid
	}
	r, err := s.do(ctx, http.MethodGet, grant{Op: "get", Key: key}, nil)
	if err != nil {
		return nil, err
	}
	return &storage.ObjectReader{ObjectInfo: storage.ObjectInfo{
		Key: key, SizeBytes: r.ContentLength, ContentType: r.Header.Get("Content-Type"), ETag: r.Header.Get("ETag"),
	}, Body: r.Body}, nil
}

func (s *Store) Head(ctx context.Context, bucket, key string) (int64, string, error) {
	if !s.valid(bucket, key, "head") {
		return 0, "", invalid
	}
	r, err := s.do(ctx, http.MethodHead, grant{Op: "head", Key: key}, nil)
	if err != nil {
		return 0, "", err
	}
	r.Body.Close()
	return r.ContentLength, r.Header.Get("Content-Type"), nil
}

func (s *Store) Delete(ctx context.Context, bucket, key string) error {
	if !s.valid(bucket, key, "delete") {
		return invalid
	}
	r, err := s.do(ctx, http.MethodDelete, grant{Op: "delete", Key: key}, nil)
	if err != nil {
		return err
	}
	return r.Body.Close()
}

func (s *Store) List(ctx context.Context, bucket, prefix string) ([]storage.BucketObject, error) {
	if !s.valid(bucket, prefix, "list") {
		return nil, invalid
	}
	var result []storage.BucketObject
	seen := make(map[string]bool)
	g := grant{Op: "list", Key: prefix}
	for {
		r, err := s.do(ctx, http.MethodGet, g, nil)
		if err != nil {
			return nil, err
		}
		var page struct {
			Objects []struct {
				Key  string
				Size int64
			} `json:"objects"`
			Cursor string `json:"cursor"`
		}
		data, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
		r.Body.Close()
		if err != nil || json.Unmarshal(data, &page) != nil || page.Objects == nil || len(page.Objects) > 1000 ||
			len(page.Cursor) > 4096 || seen[page.Cursor] {
			return nil, errors.New("invalid Sites listing")
		}
		for _, obj := range page.Objects {
			if !strings.HasPrefix(obj.Key, prefix) || !s.valid(bucket, obj.Key, "get") || obj.Size < 0 {
				return nil, errors.New("unexpected Sites listing entry")
			}
			result = append(result, storage.BucketObject{Key: obj.Key, SizeBytes: obj.Size})
		}
		if page.Cursor == "" {
			return result, nil
		}
		seen[page.Cursor] = true
		g.Cursor = page.Cursor
	}
}

func (s *Store) Apply(ctx context.Context, a moderation.Action) error {
	if !hosting.ValidSlug(a.Slug) || a.SiteID == "" || a.Generation <= 0 ||
		(a.Kind != moderation.ActionKindTakedown && a.Kind != moderation.ActionKindRestore) {
		return moderation.ErrInvalidAction
	}
	data, err := json.Marshal(struct {
		SiteID     string `json:"site_id"`
		Generation int64  `json:"generation"`
		Disabled   bool   `json:"disabled"`
	}{a.SiteID, a.Generation, a.Kind == moderation.ActionKindTakedown})
	if err != nil {
		return err
	}
	_, err = s.write(ctx, grant{Op: "moderate", Key: a.Slug, Type: "application/json"}, bytes.NewReader(data))
	return err
}
