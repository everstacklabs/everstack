package v1

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/buckets"
	"github.com/gorilla/mux"
)

func (s *Server) HandleHostingBuckets(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	instance, ok := s.requireVerifiedTenantHTTP(w, r)
	if !ok {
		return
	}
	d := s.hostingBucketDashboard(instance)
	route := mux.CurrentRoute(r)
	if d == nil || route == nil {
		http.NotFound(w, r)
		return
	}
	template, err := route.GetPathTemplate()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	op := r.Method + " " + template
	timeout := 8 * time.Second
	switch op {
	case "PUT " + bucketFilesPath, "GET " + bucketFilePath, "DELETE " + bucketFilePath:
		timeout = 60 * time.Second
	case "POST " + bucketsPath, "GET " + bucketPath, "DELETE " + bucketPath, "GET " + bucketFilesPath:
	default:
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	ctx = bucketCredentialContext(ctx, r, instance)
	if ctx.Value(rejectedBucketCredential{}) != nil {
		writeBucketError(w, buckets.ErrForbidden)
		return
	}
	if err = validateBucketRequest(r, template); err != nil {
		writeBucketError(w, err)
		return
	}
	// A context timeout alone cannot interrupt a stalled socket. Downloads
	// must never start without a bounded response writer. Keep read bounds in
	// force through any server-side drain of an unread replay body.
	deadline, _ := ctx.Deadline()
	controller := http.NewResponseController(w)
	if op == "GET "+bucketFilePath && controller.SetWriteDeadline(deadline) != nil {
		writeBucketError(w, buckets.ErrUnavailable)
		return
	}
	if r.Method != http.MethodGet && controller.SetReadDeadline(deadline) != nil {
		writeBucketError(w, buckets.ErrUnavailable)
		return
	}
	ctx, g, err := d.Authorize(ctx, instance)
	if err != nil {
		writeBucketError(w, err)
		return
	}
	vars := mux.Vars(r)
	p := g.Scope
	p.Project, p.Environment, p.Bucket = vars["project_id"], vars["environment_id"], vars["bucket_id"]
	if err := dispatchBucket(ctx, d, g, p, op, vars["object_id"], w, r); err != nil {
		writeBucketError(w, err)
	}
}

func dispatchBucket(ctx context.Context, d *buckets.Dashboard, g buckets.Grant, p buckets.Scope, op, object string, w http.ResponseWriter, r *http.Request) error {
	switch op {
	case "GET " + bucketPath:
		if !g.Read {
			return buckets.ErrForbidden
		}
		b, err := d.Get(ctx, p)
		if err != nil {
			return err
		}
		writeHostingJSON(w, struct {
			buckets.Bucket
			Links []struct{} `json:"links"`
		}{b, []struct{}{}})
	case "POST " + bucketsPath:
		if !g.Write {
			return buckets.ErrForbidden
		}
		var in buckets.Create
		if err := decodeBucketJSON(w, r, map[string]any{
			"request_id": &in.RequestID, "revision": &in.Revision, "slug": &in.Slug, "name": &in.Name,
		}); err != nil {
			return err
		}
		out, err := d.Create(ctx, p, in)
		if err != nil {
			return err
		}
		bucketJSON(w, http.StatusCreated, out)
	case "DELETE " + bucketPath:
		if !g.DeleteBuckets {
			return buckets.ErrForbidden
		}
		var in buckets.Removal
		if err := decodeBucketJSON(w, r, map[string]any{"confirm": &in.Confirm, "revision": &in.Revision}); err != nil {
			return err
		}
		project, closing, err := d.Remove(ctx, p, in)
		if err != nil {
			return err
		}
		if closing {
			bucketJSON(w, http.StatusAccepted, map[string]string{"state": "closing"})
		} else {
			writeHostingJSON(w, project)
		}
	case "GET " + bucketFilesPath:
		if !g.Read {
			return buckets.ErrForbidden
		}
		opt, err := bucketListOptions(r)
		if err != nil {
			return err
		}
		page, err := d.List(ctx, p, opt)
		if err != nil {
			return err
		}
		writeHostingJSON(w, page)
	case "PUT " + bucketFilesPath:
		if !g.Write {
			return buckets.ErrForbidden
		}
		return uploadBucketFile(ctx, d, p, w, r)
	case "GET " + bucketFilePath:
		if !g.Read {
			return buckets.ErrForbidden
		}
		return downloadBucketFile(ctx, d, p, object, w)
	case "DELETE " + bucketFilePath:
		if !g.DeleteFiles {
			return buckets.ErrForbidden
		}
		var confirm string
		if err := decodeBucketJSON(w, r, map[string]any{"confirm": &confirm}); err != nil {
			return err
		}
		pending, err := d.Delete(ctx, p, object, confirm)
		if err != nil {
			return err
		}
		if pending {
			bucketJSON(w, http.StatusAccepted, map[string]string{"id": object, "state": "deleting"})
		} else {
			w.WriteHeader(http.StatusNoContent)
		}
	default:
		return buckets.ErrNotFound
	}
	return nil
}

func uploadBucketFile(ctx context.Context, d *buckets.Dashboard, p buckets.Scope, w http.ResponseWriter, r *http.Request) error {
	key, err := buckets.DecodeKey(r.Header.Get(bucketKeyHeader))
	if err != nil {
		return err
	}
	out, err := d.Put(ctx, p, buckets.Upload{
		RequestID: r.Header.Get(bucketRequestHeader), Key: key, SHA256: r.Header.Get(bucketDigestHeader),
		SizeBytes: r.ContentLength, Body: http.MaxBytesReader(w, r.Body, r.ContentLength),
	})
	if err != nil {
		return err
	}
	switch {
	case out.Pending:
		bucketJSON(w, http.StatusAccepted, map[string]string{"id": out.File.ID, "state": "verifying"})
	case out.Replay:
		writeHostingJSON(w, out.File)
	default:
		bucketJSON(w, http.StatusCreated, out.File)
	}
	return nil
}

func downloadBucketFile(ctx context.Context, d *buckets.Dashboard, p buckets.Scope, id string, w http.ResponseWriter) error {
	started := false
	err := d.Download(ctx, p, id, func(f buckets.File) (io.Writer, error) {
		// Always use the last logical segment. QueryEscape escapes quotes,
		// percent, and all non-ASCII bytes. RFC 5987 requires %20 for space.
		name := f.Key[strings.LastIndexByte(f.Key, '/')+1:]
		name = strings.ReplaceAll(url.QueryEscape(name), "+", "%20")
		h := w.Header()
		h.Set("Content-Type", "application/octet-stream")
		h.Set("Content-Disposition", "attachment; filename*=UTF-8''"+name)
		h.Set("Content-Length", strconv.FormatInt(f.SizeBytes, 10))
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Cache-Control", "no-store")
		started = true
		w.WriteHeader(http.StatusOK)
		return w, nil
	})
	if started {
		// A failed stream is short against Content-Length. Never append a
		// JSON error to the attachment or report a second status.
		return nil
	}
	return err
}

func bucketJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeBucketError(w http.ResponseWriter, err error) {
	for _, item := range []struct {
		cause  error
		status int
		code   string
	}{
		{buckets.ErrInvalid, 400, "invalid"}, {buckets.ErrForbidden, 403, "forbidden"}, {buckets.ErrNotFound, 404, "not_found"},
		{buckets.ErrConflict, 409, "conflict"}, {buckets.ErrRequestUsed, 409, "request_used"}, {buckets.ErrChanged, 409, "changed"},
		{buckets.ErrNotEmpty, 409, "not_empty"}, {buckets.ErrPending, 409, "pending"}, {buckets.ErrQuota, 409, "quota"}, {buckets.ErrBusy, 409, "busy"},
		{buckets.ErrTooLarge, 413, "too_large"}, {errBucketMedia, 415, "unsupported_media_type"},
		{buckets.ErrChecksum, 422, "checksum"}, {buckets.ErrThrottled, 429, "throttled"},
	} {
		if errors.Is(err, item.cause) {
			bucketJSON(w, item.status, map[string]string{"code": item.code, "error": item.cause.Error()})
			return
		}
	}
	bucketJSON(w, http.StatusServiceUnavailable, map[string]string{"code": "unavailable", "error": buckets.ErrUnavailable.Error()})
}
