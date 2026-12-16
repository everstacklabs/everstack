package v1

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
)

func TestProductionAccessCookieOrigin(t *testing.T) {
	rpc, tenant, _, guest := productionAccessFixture(t)
	ctx := machineCallers[0].context(t.Context(), tenant)
	// The REST gateway can decode JSON sent as a simple text/plain POST.
	for _, route := range []struct {
		transport         string
		handler           http.Handler
		path, contentType string
	}{
		{"REST", rpc.gateway, "/v1/sandbox/instances/peer/access", "text/plain"},
		{"Connect", rpc.connect, "/" + rpc.server.AppName() + "/UpdateSandboxAccess", "application/json"},
	} {
		t.Run(route.transport, func(t *testing.T) {
			handler := WithProductionCookiePolicy(route.handler)
			for _, c := range []struct {
				op, origin, site string
				want             int
			}{
				{"tailscale/join", "https://sibling.example.org", "same-site", http.StatusForbidden},
				{"tailscale/ssh/disable", "", "cross-site", http.StatusForbidden},
				{"tailscale/ssh/disable", "https://console.example.org", "same-origin", http.StatusOK},
				{"tailscale/status", "https://sibling.example.org", "same-site", http.StatusOK},
			} {
				guest.plans, guest.calls = 0, nil
				data, err := protojson.Marshal(accessRequest("peer", c.op))
				require.NoError(t, err)
				req := httptest.NewRequestWithContext(ctx, http.MethodPost, "https://console.example.org"+route.path, bytes.NewReader(data))
				req.AddCookie(&http.Cookie{Name: "session", Value: "fixture"})
				req.Header.Set("Content-Type", route.contentType)
				if route.transport == "Connect" {
					req.Header.Set("Connect-Protocol-Version", "1")
				}
				req.Header.Set("Origin", c.origin)
				req.Header.Set("Sec-Fetch-Site", c.site)
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, req)
				require.Equalf(t, c.want, w.Code, "op %s, origin %q, plans %d, guest %v", c.op, c.origin, guest.plans, guest.calls)
				if c.want == http.StatusForbidden {
					require.Zero(t, guest.plans)
					require.Empty(t, guest.calls)
				} else {
					require.Equal(t, []string{"peer/" + c.op}, guest.calls)
				}
			}
		})
	}
}
