package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/lib/access"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox/apps"
	"github.com/stretchr/testify/require"
)

// Panics if serving an image or reading status ever starts a capture.
type readOnlyPreviews struct{ apps.PreviewBrowser }

func TestHostingPreviewReads(t *testing.T) {
	h := hostingFixture(t)
	h.place(t, "one", h.create(t, "one"))
	owner := hostingCallers[0].context(t.Context(), "one")
	viewer := hostingCallers[3].context(t.Context(), "one")
	h.apps.Previews = readOnlyPreviews{}
	publish := func() string {
		t.Helper()
		d, err := h.apps.Deploy(owner, "one", "one-main", apps.Request{Public: true, Port: 3000})
		require.NoError(t, err)
		require.NotEmpty(t, d.Active)
		return d.Active
	}
	release := publish()
	base := hostingApp + "/releases/" + release
	info := func() *apps.Preview {
		t.Helper()
		var d apps.Deployment
		require.NoError(t, json.Unmarshal([]byte(h.call(t, viewer, "GET", hostingApp+"?limit=1", "", 200)), &d))
		return d.Preview
	}
	require.Equal(t, &apps.Preview{ReleaseID: release}, info())
	get := func(ctx context.Context, path string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil)
		req.Header.Set("X-Tenant-ID", "one")
		req.Header.Set("X-User-Role", "owner")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	missing := get(viewer, base+"/preview")
	require.Equal(t, 404, missing.Code)
	absent := func(ctx context.Context, path string) {
		t.Helper()
		got := get(ctx, path)
		require.Equal(t, missing.Code, got.Code)
		require.Equal(t, missing.Body.String(), got.Body.String())
		require.Equal(t, missing.Header(), got.Header())
	}
	var shot, icon bytes.Buffer
	require.NoError(t, png.Encode(&shot, image.NewRGBA(image.Rect(0, 0, 680, 400))))
	require.NoError(t, png.Encode(&icon, image.NewRGBA(image.Rect(0, 0, 96, 96))))
	_, err := h.store.DB.Exec(`INSERT INTO sandbox_app_previews (tenant_id,sandbox_id,incarnation,release_id,attempts,retry_at,screenshot,icon)
 VALUES ('one','one-main','inc-one-main',$1,1,now(),$2,$3)`, release, shot.Bytes(), icon.Bytes())
	require.NoError(t, err)
	require.Equal(t, &apps.Preview{ReleaseID: release, Ready: true, Icon: true}, info())
	delete(h.store.Instances, "one")
	require.Nil(t, info())
	for _, part := range []string{"/preview", "/icon"} {
		require.Equal(t, http.StatusNotFound, get(viewer, base+part).Code)
	}
	h.store.Instances["one"] = struct{}{}
	denied := entryaccess.WithDecision(viewer, entryaccess.Decision{
		UserID: "user", InstanceID: "one", OrgID: "org", Role: "viewer", Mode: entryaccess.Enforce,
		Known: true, Allowed: true, Perms: access.Set{"sandboxes.view": {}},
	})
	for suffix, want := range map[string][]byte{"/preview": shot.Bytes(), "/icon": icon.Bytes()} {
		path := base + suffix
		w := get(viewer, path+"?url=https%3A%2F%2Fother.test&tenant=two&name=bad")
		require.Equal(t, 200, w.Code)
		require.Equal(t, want, w.Body.Bytes())
		require.Equal(t, "image/png", w.Header().Get("Content-Type"))
		require.Equal(t, "nosniff", w.Header().Get("X-Content-Type-Options"))
		require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
		require.Empty(t, w.Header().Get("Content-Disposition"))
		require.Empty(t, w.Header().Get("Location"))
		require.Equal(t, 401, get(t.Context(), path).Code)
		require.Equal(t, 403, get(denied, path).Code)
		absent(hostingCallers[0].context(t.Context(), "two"), path)
		absent(viewer, hostingApp+"/releases/unknown"+suffix)
		absent(viewer, "/v1/sandbox/instances/one-peer/app/releases/"+release+suffix)
		absent(viewer, "/v1/sandbox/instances/absent/app/releases/"+release+suffix)
		h.apps.Previews = nil
		absent(viewer, path)
		require.Nil(t, info())
		h.apps.Previews = readOnlyPreviews{}
		h.apps.CanaryTenant = "two"
		absent(viewer, path)
		h.apps.CanaryTenant = ""
		h.server.SetSandboxApps(nil)
		absent(viewer, path)
		h.server.SetSandboxApps(h.apps)
	}
	pgscratch.MustExec(t, h.store.DB, "UPDATE sandbox_app_previews SET icon=NULL")
	absent(viewer, base+"/icon")
	require.Equal(t, &apps.Preview{ReleaseID: release, Ready: true}, info())
	h.manager.SetTenantActiveFn(func(context.Context, string) bool { return false })
	absent(viewer, base+"/preview")
	require.Nil(t, info())
	h.manager.SetTenantActiveFn(func(context.Context, string) bool { return true })
	next := publish()
	require.NotEqual(t, release, next)
	absent(viewer, base+"/preview")
	require.Equal(t, &apps.Preview{ReleaseID: next}, info())
	require.NoError(t, h.apps.Unpublish(owner, "one", "one-main"))
	require.Nil(t, info())
	absent(viewer, base+"/preview")
}
