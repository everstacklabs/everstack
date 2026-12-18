package v1

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/everstacklabs/everstack/internal/hosting/buckets"
	"github.com/everstacklabs/everstack/internal/lib/httpcors"
)

const (
	bucketKeyHeader     = "X-Bucket-Key"
	bucketDigestHeader  = "X-Content-SHA256"
	bucketRequestHeader = "Idempotency-Key"
	bucketJSONLimit     = 4096
)

var errBucketMedia = errors.New("unsupported content type")

// The sole binary exception is an exact method and registered mux template.
// Origin checks still apply. Reject duplicate guard headers before Get can
// select only the first value, including an empty Cookie hiding a later one.
func validateBucketRequest(r *http.Request, template string) error {
	upload := r.Method == http.MethodPut && template == bucketFilesPath
	list := r.Method == http.MethodGet && template == bucketFilesPath
	if len(r.URL.Path) > 2048 || r.URL.RawPath != "" || len(r.URL.RawQuery) > 1024 ||
		r.URL.ForceQuery || (!list && r.URL.RawQuery != "") || len(r.Trailer) > 0 ||
		len(r.Header.Values("Range")) != 0 || len(r.Header.Values("Content-Range")) != 0 {
		return buckets.ErrInvalid
	}
	for _, name := range []string{"Origin", "Sec-Fetch-Site", "Cookie"} {
		if len(r.Header.Values(name)) > 1 {
			return buckets.ErrForbidden
		}
	}
	if status, _ := hostingOrigins.CookieWriteRejection(r, httpcors.WriteGuardOptions{RequireJSON: !upload}); status != 0 {
		if status == http.StatusUnsupportedMediaType {
			return errBucketMedia
		}
		return buckets.ErrForbidden
	}
	if len(r.Header.Values("Content-Encoding")) != 0 || len(r.Header.Values("Content-Type")) > 1 {
		return errBucketMedia
	}
	if !upload && (len(r.Header.Values(bucketDigestHeader)) != 0 || len(r.Header.Values(bucketRequestHeader)) != 0 ||
		(!list && len(r.Header.Values(bucketKeyHeader)) != 0)) {
		return buckets.ErrInvalid
	}
	if r.Method == http.MethodGet {
		if r.ContentLength != 0 || len(r.TransferEncoding) > 0 {
			return buckets.ErrInvalid
		}
		return nil
	}
	if upload {
		if !strings.EqualFold(r.Header.Get("Content-Type"), "application/octet-stream") {
			return errBucketMedia
		}
		if r.ContentLength > buckets.MaxFileBytes {
			return buckets.ErrTooLarge
		}
		lengths := r.Header.Values("Content-Length")
		if r.ContentLength < 0 || len(r.TransferEncoding) != 0 || len(lengths) != 1 ||
			lengths[0] != strconv.FormatInt(r.ContentLength, 10) {
			return buckets.ErrInvalid
		}
		for _, name := range []string{bucketKeyHeader, bucketDigestHeader, bucketRequestHeader} {
			if len(r.Header.Values(name)) != 1 || r.Header.Get(name) == "" {
				return buckets.ErrInvalid
			}
		}
		return nil
	}
	media, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || len(params) > 1 ||
		(len(params) == 1 && !strings.EqualFold(params["charset"], "utf-8")) {
		return errBucketMedia
	}
	if r.ContentLength > bucketJSONLimit {
		return buckets.ErrTooLarge
	}
	return nil
}

// These small confirmations have a fixed set of required scalar fields.
// Decoding into a struct directly would accept case aliases, duplicates and
// null values, including a second confirmation replacing the first.
func decodeBucketJSON(w http.ResponseWriter, r *http.Request, fields map[string]any) error {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, bucketJSONLimit))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return buckets.ErrTooLarge
	}
	if err != nil || !utf8.Valid(body) {
		return buckets.ErrInvalid
	}
	d := json.NewDecoder(bytes.NewReader(body))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return buckets.ErrInvalid
	}
	for d.More() {
		tok, err := d.Token()
		key, ok := tok.(string)
		var raw json.RawMessage
		if err != nil || !ok || fields[key] == nil || d.Decode(&raw) != nil || string(raw) == "null" ||
			json.Unmarshal(raw, fields[key]) != nil {
			return buckets.ErrInvalid
		}
		delete(fields, key)
	}
	if end, err := d.Token(); err != nil || end != json.Delim('}') || len(fields) != 0 || d.Decode(new(any)) != io.EOF {
		return buckets.ErrInvalid
	}
	return nil
}

func bucketListOptions(r *http.Request) (buckets.ListOptions, error) {
	var opt buckets.ListOptions
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return opt, buckets.ErrInvalid
	}
	for k, values := range q {
		if len(values) != 1 || values[0] == "" {
			return opt, buckets.ErrInvalid
		}
		switch k {
		case "after":
			opt.After = values[0]
		case "limit":
			opt.Limit, err = strconv.Atoi(values[0])
			if err != nil || opt.Limit < 1 || opt.Limit > 100 || strconv.Itoa(opt.Limit) != values[0] {
				return opt, buckets.ErrInvalid
			}
		default:
			return opt, buckets.ErrInvalid
		}
	}
	if keys := r.Header.Values(bucketKeyHeader); len(keys) > 0 {
		if len(keys) != 1 {
			return opt, buckets.ErrInvalid
		}
		opt.Key, err = buckets.DecodeKey(keys[0])
	}
	return opt, err
}
