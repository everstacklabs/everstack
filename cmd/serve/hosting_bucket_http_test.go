package serve

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/hosting/buckets"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

const (
	bucketMapPath       = "/v1/hosting/projects/shop/environments/production"
	bucketDirectoryPath = "/v1/hosting/projects?view=services"
	bucketCapsPath      = "/v1/hosting/capabilities"
)

func TestHostingBucketProjectContract(t *testing.T) {
	h := newBucketHTTP(t)
	b, created, in := h.create(t)
	h.do(t, h.upload(t, b+"/files", "not-on-the-map", "data"), 201)
	list := h.call(t, "GET", "/v1/hosting/projects", "", 200)
	var projectsPage projects.Page
	require.NoError(t, json.Unmarshal([]byte(list), &projectsPage))
	require.Len(t, projectsPage.Projects, 1)
	require.Equal(t, h.a.project.ID, projectsPage.Projects[0].ID)
	require.Equal(t, int64(2), projectsPage.Projects[0].Revision)
	for _, path := range []string{bucketMapPath, bucketDirectoryPath, "/v1/hosting/unplaced", "/v1/hosting/unplaced?include=products"} {
		legacy := h.call(t, "GET", path, "", 200)
		require.NotContains(t, legacy, "bucket")
		require.NotContains(t, legacy, "Photos")
		require.NotContains(t, legacy, created.ComponentID)
	}
	expanded := h.call(t, "GET", bucketMapPath+"?include=products", "", 200)
	require.NotContains(t, expanded, "not-on-the-map")
	require.Contains(t, expanded, `"bucket_links":[]`)
	var view projects.Environment
	require.NoError(t, json.Unmarshal([]byte(expanded), &view))
	require.Len(t, view.Components, 1)
	card := view.Components[0]
	require.Equal(t, created.ComponentID, card.ID)
	require.Equal(t, created.PlacementID, card.PlacementID)
	require.Equal(t, created.BucketID, card.BucketID)
	require.Equal(t, "bucket", card.Kind)
	require.Equal(t, "ready", card.State)
	require.Empty(t, card.ServiceID)
	require.Empty(t, card.SandboxID)
	require.NotNil(t, card.Usage)
	require.Equal(t, int64(4), card.Usage.Bytes)
	require.Equal(t, int64(1), card.Usage.Objects)
	require.Len(t, view.Activity, 1)
	require.Equal(t, "resource_added", view.Activity[0].Action)
	require.Equal(t, "bucket", view.Activity[0].ResourceKind)
	require.JSONEq(t, fmt.Sprintf(`{"services":[{"project_id":%q,"project_slug":"shop","name":"Photos","slug":"photos","kind":"bucket","target_id":%q,"component_id":%q}]}`, h.a.project.ID, created.BucketID, created.ComponentID),
		h.call(t, "GET", bucketDirectoryPath+"&include=products", "", 200))
	require.JSONEq(t, `{"services":[]}`, h.call(t, "GET", bucketDirectoryPath+"&include=products&after=shop/photos", "", 200))
	for _, path := range []string{
		bucketMapPath + "?include=products&include=products", bucketMapPath + "?include=products&after=shop",
		bucketMapPath + "?include=buckets", bucketMapPath + "?include=products&admin=1",
		bucketDirectoryPath + "&include=products&view=services", bucketDirectoryPath + "&include=products&after=a&after=b",
		"/v1/hosting/unplaced?include=products&view=services", "/v1/hosting/projects?include=products",
	} {
		h.call(t, "GET", path, "", 400)
	}
	h.call(t, "GET", strings.Replace(bucketMapPath, "production", "staging", 1)+"?include=products", "", 404)
	// An exact parent is required before a revision or a receipt conflict.
	wrongEnv := strings.Replace(b, h.a.project.ProductionID, h.b.project.ProductionID, 1)
	missing := h.call(t, "GET", h.a.env()+"/buckets/"+uuid.NewString(), "", 404)
	require.JSONEq(t, missing, h.call(t, "GET", wrongEnv, "", 404))
	require.JSONEq(t, missing, h.call(t, "DELETE", wrongEnv, `{"confirm":"Photos","revision":1}`, 404))
	wrongProject := strings.Replace(h.a.env(), h.a.project.ID, h.b.project.ID, 1)
	require.JSONEq(t, missing, h.call(t, "POST", wrongProject+"/buckets", strings.Replace(in, "Photos", "Changed", 1), 404))
	for _, path := range []string{b, h.b.env() + "/buckets/" + created.BucketID} {
		req := h.request(t, "GET", path, "")
		req.Host = h.b.host
		req.Header.Set("Origin", "https://"+h.b.host)
		req.Header.Set("X-Tenant-ID", h.a.id)
		got, _ := h.do(t, req, 404)
		require.JSONEq(t, missing, got)
	}
	// Removal protections survive flag-off and cannot be bypassed using the
	// generic component detach path or an old version of the project client.
	for _, disabled := range []bool{false, true} {
		if disabled {
			h.server = h.start(t, nil, false)
		}
		for _, path := range []string{"/v1/hosting/projects/" + h.a.project.ID, h.a.env() + "/placements/" + created.ComponentID} {
			raw := h.call(t, "DELETE", path, `{"revision":2}`, 409)
			require.Contains(t, raw, `"code":"bucket_present"`)
			require.NotContains(t, raw, created.BucketID)
			require.NotContains(t, raw, "Photos")
		}
	}
	h.call(t, "GET", b, "", 404)
	h.call(t, "GET", bucketMapPath+"?include=products", "", 400)
	h.do(t, h.upload(t, b+"/files", "must-not-upload", "blocked"), 404)
	caps := h.call(t, "GET", bucketCapsPath, "", 200)
	require.Contains(t, caps, `"buckets":false`)
	require.Contains(t, caps, `"can_write_buckets":false`)
	require.Contains(t, caps, `"enabled":true`)
	require.Equal(t, int32(1), h.cell.puts.Load())
	require.Zero(t, h.cell.deletes.Load())
}

func TestHostingBucketAuthentication(t *testing.T) {
	h := newBucketHTTP(t)
	b, _, _ := h.create(t)
	files := b + "/files"
	// A real signed CLI login works without a cookie. A token for a sibling
	// must not reuse the host's project, even in the same organization.
	req := h.upload(t, files, "from-cli", "data")
	req.Header.Del("Cookie")
	req.Header.Del("Origin")
	req.Header.Set("Authorization", "Bearer "+h.device)
	h.do(t, req, 201)
	req = h.request(t, "GET", files, "")
	req.Header.Del("Cookie")
	req.Host = h.b.host
	req.Header.Set("Authorization", "Bearer "+h.device)
	h.do(t, req, 403)
	req = h.request(t, "GET", files, "")
	req.Header.Del("Cookie")
	req.Header.Del("Origin")
	h.do(t, req, 401)
	for _, header := range []string{"X-Evs-API-Key", "X-Mf-API-Key", "X-Everstack-API-Key", "X-API-Key", "Authorization"} {
		req = h.upload(t, files, "must-not-upload", "data")
		req.Header.Set(header, "Bearer sk-mf-synthetic")
		h.do(t, req, 403)
		req = h.request(t, "GET", bucketMapPath+"?include=products", "")
		req.Header.Set(header, "Bearer sk-mf-synthetic")
		h.do(t, req, 403)
		req = h.request(t, "GET", bucketCapsPath, "")
		req.Header.Set(header, "Bearer sk-mf-synthetic")
		body, _ := h.do(t, req, 200)
		require.Contains(t, body, `"buckets":false`)
	}
	for _, modify := range []func(*http.Request){
		func(r *http.Request) { r.Header.Set("Origin", "https://"+h.b.host) },
		func(r *http.Request) { r.Header.Set("Origin", "null") },
		func(r *http.Request) { r.Header.Del("Origin"); r.Header.Set("Sec-Fetch-Site", "same-site") },
		func(r *http.Request) { r.Header.Add("Origin", "https://guest.invalid") },
	} {
		for _, r := range []*http.Request{h.upload(t, files, "cross-origin", "no"), h.request(t, "DELETE", b, `{"confirm":"Photos","revision":2}`), h.request(t, "POST", h.a.env()+"/buckets", "{}")} {
			modify(r)
			h.do(t, r, 403)
		}
	}
	require.Equal(t, int32(1), h.cell.puts.Load())
	// A fresh decision after a downgrade wins over the earlier owner's
	// cached request permissions and over a forged role header.
	h.platform.Exec(t, `UPDATE everstack.organization_members SET role='member' WHERE user_id=$1`, h.platform.UserID)
	flags := h.call(t, "GET", bucketCapsPath, "", 200)
	require.Contains(t, flags, `"buckets":true`)
	for _, key := range []string{"can_write_buckets", "can_delete_bucket_files", "can_delete_buckets", "can_link_buckets"} {
		require.Contains(t, flags, `"`+key+`":false`)
	}
	h.call(t, "GET", b, "", 200)
	h.call(t, "GET", bucketMapPath+"?include=products", "", 200)
	h.do(t, h.upload(t, files, "denied", "x"), 403)
	h.call(t, "DELETE", b, `{"revision":2,"confirm":"Photos"}`, 403)
	h.call(t, "DELETE", files+"/"+uuid.NewString(), `{"confirm":"x"}`, 403)
	h.call(t, "POST", h.a.env()+"/buckets", "{}", 403)
	h.platform.Exec(t, `DELETE FROM everstack.org_access_bindings`)
	require.Contains(t, h.call(t, "GET", bucketCapsPath, "", 200), `"buckets":false`)
	h.call(t, "GET", b, "", 403)
	h.call(t, "GET", bucketMapPath+"?include=products", "", 403)
	require.Equal(t, int32(1), h.cell.puts.Load())
}

func TestHostingBucketRequestValidation(t *testing.T) {
	h := newBucketHTTP(t)
	b, _, in := h.create(t)
	files := b + "/files"
	for _, body := range []string{
		"null", "[]", "{}", in + " null", in + "{}",
		strings.Replace(in, `"name":`, `"name":"other","name":`, 1),
		strings.Replace(in, `"name":`, `"Name":`, 1),
		strings.Replace(in, `"Photos"`, "null", 1),
		strings.Replace(in, "Photos", " Photos", 1),
		strings.Replace(in, "Photos", string([]byte{0xff}), 1),
		strings.Replace(in, `"slug":`, `"public":true,"slug":`, 1),
	} {
		require.Contains(t, h.call(t, "POST", h.a.env()+"/buckets", body, 400), `"code":"invalid"`)
	}
	h.call(t, "POST", h.a.env()+"/buckets", strings.Repeat(" ", 4097), 413)
	h.call(t, "POST", h.a.env()+"/buckets?ignored=yes", in, 400)
	h.call(t, "GET", files, "body", 400)
	for _, query := range []string{"limit=0", "limit=101", "limit=+1", "limit=1&limit=1", "limit=", "after=bad", "after=", "key=secret", "foo", "after=1;limit=2"} {
		h.call(t, "GET", files+"?"+query, "", 400)
	}
	for _, method := range []string{"POST", "DELETE"} {
		path := b
		if method == "POST" {
			path = h.a.env() + "/buckets"
		}
		r := h.request(t, method, path, "{}")
		r.Header.Set("Content-Type", "application/octet-stream")
		h.do(t, r, 415)
	}
	for _, name := range []string{"X-Bucket-Key", "X-Content-SHA256", "Idempotency-Key"} {
		r := h.upload(t, files, "test", "content")
		r.Header.Del(name)
		h.do(t, r, 400)
		r = h.upload(t, files, "test", "content")
		r.Header.Add(name, r.Header.Get(name))
		h.do(t, r, 400)
	}
	for _, name := range []string{"../no", "one//two", "key%2Fname", "/absolute", "back\\slash", "bad\x01", "..", "."} {
		h.do(t, h.upload(t, files, name, "x"), 400)
	}
	for _, ct := range []string{"text/plain", "application/octet-stream; charset=utf-8", "application/json", ""} {
		r := h.upload(t, files, "name", "x")
		r.Header.Set("Content-Type", ct)
		h.do(t, r, 415)
	}
	r := h.upload(t, files, "name", "x")
	r.Header.Set("Content-Encoding", "gzip")
	h.do(t, r, 415)
	r = h.upload(t, files, "name", "x")
	r.Header.Set("Content-Range", "bytes 0-0/2")
	h.do(t, r, 400)
	r = h.upload(t, files, "name", "x")
	r.Header.Set("Idempotency-Key", uuid.Nil.String())
	h.do(t, r, 400)
	r = h.upload(t, files, "name", "x")
	r.Header.Set("X-Content-SHA256", strings.Repeat("g", 64))
	h.do(t, r, 400)
	r = h.upload(t, files, "name", "x")
	r.ContentLength = -1
	h.do(t, r, 400)
	r = h.upload(t, files+"?key=never", "name", "x")
	h.do(t, r, 400)
	require.Zero(t, h.cell.puts.Load())
	r = h.upload(t, files, "name", "x")
	r.Header.Set("X-Content-SHA256", strings.Repeat("0", 64))
	got, _ := h.do(t, r, 422)
	require.Contains(t, got, `"code":"checksum"`)
	require.NotContains(t, got, "bad checksum")
}

func TestHostingBucketRecoveryAndClosing(t *testing.T) {
	h := newBucketHTTP(t)
	h.server = h.start(t, h.dashboard, false)
	b, _, _ := h.create(t)
	files := b + "/files"
	const key = "private-name/retry"
	r := h.upload(t, files, key, "data")
	h.cell.losePut.Store(true)
	raw, _ := h.do(t, r, 202)
	var pending struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &pending))
	require.NotEmpty(t, pending.ID)
	require.JSONEq(t, fmt.Sprintf(`{"id":%q,"state":"verifying"}`, pending.ID), raw)
	require.Contains(t, h.call(t, "GET", b, "", 200), `"reserved_bytes":4`)
	require.JSONEq(t, `{"files":[]}`, h.call(t, "GET", files, "", 200))
	retry := h.upload(t, files, key, "data")
	retry.Header = r.Header.Clone()
	raw, _ = h.do(t, retry, 201)
	var f buckets.File
	require.NoError(t, json.Unmarshal([]byte(raw), &f))
	require.Equal(t, pending.ID, f.ID)
	require.Equal(t, int32(1), h.cell.puts.Load())
	h.do(t, h.upload(t, files, key, "replacement"), 409)
	zeroRaw, _ := h.do(t, h.upload(t, files, "empty", ""), 201)
	var empty buckets.File
	require.NoError(t, json.Unmarshal([]byte(zeroRaw), &empty))
	require.NotEmpty(t, empty.ID)
	got, headers := h.do(t, h.request(t, "GET", files+"/"+empty.ID, ""), 200)
	require.Empty(t, got)
	require.Equal(t, "0", headers.Get("Content-Length"))
	page := h.call(t, "GET", files+"?limit=1", "", 200)
	require.JSONEq(t, fmt.Sprintf(`{"files":[%s],"next":%q}`, zeroRaw, empty.ID), page)
	require.JSONEq(t, `{"files":[`+raw+`]}`, h.call(t, "GET", files+"?after="+empty.ID, "", 200))
	exact := h.request(t, "GET", files, "")
	exact.Header.Set("X-Bucket-Key", base64.RawURLEncoding.EncodeToString([]byte(key)))
	filtered, _ := h.do(t, exact, 200)
	require.JSONEq(t, `{"files":[`+raw+`]}`, filtered)
	h.cell.badRead.Store(true)
	_, headers = h.do(t, h.request(t, "GET", files+"/"+f.ID, ""), 503)
	require.Empty(t, headers.Get("Content-Disposition"))
	h.cell.badRead.Store(false)
	h.call(t, "DELETE", files+"/"+f.ID, fmt.Sprintf(`{"confirm":%q}`, empty.ID), 400)
	require.Zero(t, h.cell.deletes.Load())
	h.cell.refuseDelete.Store(true)
	confirm := fmt.Sprintf(`{"confirm":%q}`, f.ID)
	require.JSONEq(t, fmt.Sprintf(`{"id":%q,"state":"deleting"}`, f.ID), h.call(t, "DELETE", files+"/"+f.ID, confirm, 202))
	h.call(t, "GET", files+"/"+f.ID, "", 404)
	require.Contains(t, h.call(t, "GET", b, "", 200), `"pending_removal_bytes":4`)
	h.cell.refuseDelete.Store(false)
	h.call(t, "DELETE", files+"/"+empty.ID, fmt.Sprintf(`{"confirm":%q}`, empty.ID), 204)
	const remove = `{"revision":2,"confirm":"Photos"}`
	require.Contains(t, h.call(t, "DELETE", b, remove, 409), `"code":"pending"`)
	h.db.MustExec(`UPDATE hosting_bucket_objects SET retry_at=now() WHERE state='deleting'`)
	h.call(t, "DELETE", files+"/"+f.ID, confirm, 204)
	require.JSONEq(t, `{"state":"closing"}`, h.call(t, "DELETE", b, remove, 202))
	require.Contains(t, h.call(t, "GET", b, "", 200), `"state":"closing"`)
	h.do(t, h.upload(t, files, "forbidden", "data"), 409)
	h.db.MustExec(`UPDATE hosting_bucket_objects SET retry_at=now() WHERE state='deleted'`)
	report, err := h.engine.Maintain(t.Context(), h.a.id, 10)
	require.NoError(t, err)
	require.Equal(t, 2, report.Completed)
	var p projects.Project
	require.NoError(t, json.Unmarshal([]byte(h.call(t, "DELETE", b, remove, 200)), &p))
	require.Equal(t, int64(3), p.Revision)
	require.Equal(t, h.a.project.ID, p.ID)
	h.call(t, "GET", b, "", 404)
	activity := h.call(t, "GET", bucketMapPath+"?include=products", "", 200)
	require.Contains(t, activity, `"action":"resource_removed"`)
	require.NotContains(t, activity, "private-name")
	require.NotContains(t, h.call(t, "GET", bucketMapPath, "", 200), "bucket")
}
