package buckets

import (
	"context"
	"encoding/base64"
	"io"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/everstacklabs/everstack/internal/storage"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

const maxKeyBytes = 512

var escapedOctet = regexp.MustCompile(`%[a-fA-F0-9]{2}`)

func validKey(key string) bool {
	if len(key) == 0 || len(key) > maxKeyBytes || !utf8.ValidString(key) ||
		strings.Contains(key, `\`) || strings.IndexFunc(key, unicode.IsControl) >= 0 || escapedOctet.MatchString(key) {
		return false
	}
	for segment := range strings.SplitSeq(key, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

// DecodeKey accepts only canonical raw base64url. Call it for a supplied
// X-Bucket-Key header, including an explicitly empty one. No URL decoding.
func DecodeKey(value string) (string, error) {
	enc := base64.RawURLEncoding
	if len(value) > enc.EncodedLen(maxKeyBytes) {
		return "", ErrInvalid
	}
	b, err := enc.Strict().DecodeString(value)
	if err != nil || enc.EncodeToString(b) != value || !validKey(string(b)) {
		return "", ErrInvalid
	}
	return string(b), nil
}

type File struct {
	ID        string    `db:"id" json:"id"`
	Key       string    `db:"logical_key" json:"key"`
	SizeBytes int64     `db:"size_bytes" json:"size_bytes"`
	SHA256    string    `db:"sha256" json:"sha256"`
	ChangedAt time.Time `db:"changed_at" json:"changed_at"`
}

func (f File) checksum() storage.Checksum {
	return storage.Checksum{Algorithm: storage.ChecksumSHA256, Value: f.SHA256}
}

type ListOptions struct {
	After, Key string
	Limit      int
}

type Page struct {
	Files []File `json:"files"`
	Next  string `json:"next,omitempty"`
}

const readyFiles = `SELECT id::text, logical_key, size_bytes, encode(sha256,'hex') AS sha256, changed_at
 FROM hosting_bucket_objects WHERE tenant_id=$1 AND project_id=$2 AND environment_id=$3 AND bucket_id=$4
 AND state='ready'`

func (s *Store) List(ctx context.Context, p Scope, opt ListOptions) (Page, error) {
	if _, err := s.check(ctx, p, read); err != nil {
		return Page{}, err
	}
	if opt.Limit == 0 {
		opt.Limit = 50
	}
	if opt.Limit < 1 || opt.Limit > 100 || (opt.After != "" && !canonicalID(opt.After)) ||
		(opt.Key != "" && !validKey(opt.Key)) {
		return Page{}, ErrInvalid
	}
	if _, err := s.admit(p.Tenant, false); err != nil {
		return Page{}, err
	}
	page := Page{Files: []File{}}
	err := s.transaction(ctx, p.Tenant, func(tx *sqlx.Tx) error {
		if _, err := s.bucket(ctx, tx, p, false); err != nil {
			return err
		}
		if _, err := s.authorize(ctx, tx, p, read); err != nil {
			return err
		}
		afterKey, afterID := "", uuid.Nil.String()
		if opt.After != "" {
			var cursor File
			if err := tx.GetContext(ctx, &cursor, readyFiles+` AND id=$5`,
				p.Tenant, p.Project, p.Environment, p.Bucket, opt.After); err != nil {
				return err
			}
			if opt.Key != "" && cursor.Key != opt.Key {
				return ErrNotFound
			}
			afterKey, afterID = cursor.Key, cursor.ID
		}
		return tx.SelectContext(ctx, &page.Files, readyFiles+`
 AND ($5::text='' OR logical_key=$5) AND (logical_key,id)>($6,$7::uuid)
 ORDER BY logical_key,id LIMIT $8`,
			p.Tenant, p.Project, p.Environment, p.Bucket, opt.Key, afterKey, afterID, opt.Limit+1)
	})
	if err != nil {
		return Page{}, err
	}
	if len(page.Files) > opt.Limit {
		page.Files = page.Files[:opt.Limit]
		page.Next = page.Files[opt.Limit-1].ID
	}
	return page, nil
}

func (s *Store) ready(ctx context.Context, p Scope, id string) (File, error) {
	var f File
	err := s.transaction(ctx, p.Tenant, func(tx *sqlx.Tx) error {
		if _, err := s.bucket(ctx, tx, p, false); err != nil {
			return err
		}
		if _, err := s.authorize(ctx, tx, p, read); err != nil {
			return err
		}
		return tx.GetContext(ctx, &f, readyFiles+` AND id=$5`, p.Tenant, p.Project, p.Environment, p.Bucket, id)
	})
	if err != nil {
		return File{}, err
	}
	return f, nil
}

var downloads = make(chan struct{}, 8)

// Download verifies before starting the response. An unlinked, size-bounded
// temporary file keeps corrupt bytes out of the response without holding the
// file in memory. The caller sets fixed attachment headers inside start.
func (s *Store) Download(ctx context.Context, p Scope, id string, start func(File) (io.Writer, error)) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	if _, err := s.check(ctx, p, read); err != nil {
		return err
	}
	if start == nil || !canonicalID(id) {
		return ErrInvalid
	}
	if _, err := s.admit(p.Tenant, false); err != nil {
		return err
	}
	select {
	case downloads <- struct{}{}:
		defer func() { <-downloads }()
	default:
		return ErrThrottled
	}
	f, err := s.ready(ctx, p, id)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp("", "everstack-bucket-*")
	if err != nil {
		return ErrUnavailable
	}
	defer tmp.Close()
	if err = os.Remove(tmp.Name()); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return ErrUnavailable
	}
	readCtx, stop := context.WithTimeout(ctx, blobTimeout)
	err = s.blobs.read(readCtx, ref{p, s.blobs.id, id}, f, tmp)
	stop()
	if err != nil {
		return ErrUnavailable
	}
	if _, err = tmp.Seek(0, io.SeekStart); err != nil {
		return ErrUnavailable
	}
	// A delete, switch-off or membership change while reading wins.
	current, err := s.ready(ctx, p, id)
	if err != nil {
		return err
	}
	if current != f {
		return ErrUnavailable
	}
	w, err := start(f)
	if err != nil || w == nil {
		return ErrUnavailable
	}
	n, err := io.Copy(w, checkedReader{ctx, tmp})
	if err != nil || n != f.SizeBytes {
		return ErrUnavailable
	}
	s.emit(p, id, Reading{At: time.Now().UTC(), DownloadBytes: n})
	return nil
}
