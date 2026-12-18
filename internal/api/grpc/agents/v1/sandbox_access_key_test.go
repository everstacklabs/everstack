package v1

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"

	rpcmiddleware "github.com/everstacklabs/everstack/internal/api/grpc/server/middleware"
	httpmiddleware "github.com/everstacklabs/everstack/internal/api/http/middleware"
	"github.com/everstacklabs/everstack/internal/lib/apikey"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
)

// Status is a read at the machine. The shared authenticated procedure
// requires write for every operation, even without Hosting projects.
func TestAccessKeyWithoutWriteWhenHostingOff(t *testing.T) {
	t.Setenv("EVS_HOSTING_PROJECTS_ENABLED", "false")
	rpc, tenant, _, guest := productionAccessFixture(t)
	s := rpc.server
	s.sandboxApps.Projects = nil
	s.sandboxMgr.SetProductionPolicy(nil)
	_, handler := s.RegisterConnectServer(connect.WithInterceptors(rpcmiddleware.NewAPIKeyInterceptor(false)))
	rest := httpmiddleware.NewAPIKeyInterceptor(false).WithAPIKeyValidation(rpc.gateway)
	proc := "/" + s.AppName() + "/UpdateSandboxAccess"
	path := "/v1/sandbox/instances/main/access"
	for _, scopes := range [][]string{{"sandboxes.read"}, {"sandboxes.read", "sandboxes.write"}} {
		caps, err := apikey.PermissionCapabilities("restricted", scopes)
		require.NoError(t, err)
		principal := func(r *http.Request) *http.Request {
			ctx := contextkeys.WithAuthenticatedAPIKeyID(r.Context(), tenant, "verified", "key")
			return r.WithContext(contextkeys.WithAPIKeySurfaces(ctx, caps))
		}
		server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			handler.ServeHTTP(w, principal(r))
		}))
		server.EnableHTTP2 = true
		server.StartTLS()
		t.Cleanup(server.Close)
		grpc := connect.NewClient[pb.UpdateSandboxAccessRequest, pb.UpdateSandboxAccessResponse](server.Client(), server.URL+proc, connect.WithGRPC())
		for _, op := range []string{"desktop/enable", "desktop/disable", "tailscale/join", "tailscale/leave", "tailscale/ssh/enable", "tailscale/ssh/disable", "tailscale/status"} {
			allow := len(scopes) == 2
			if allow && op != "tailscale/status" {
				continue
			}
			t.Run(scopes[len(scopes)-1]+"/"+op, func(t *testing.T) {
				req := accessRequest("main", op)
				payload, err := protojson.Marshal(req)
				require.NoError(t, err)
				check := func(h http.Handler, url string) {
					t.Helper()
					r := principal(httptest.NewRequest("POST", url, bytes.NewReader(payload)))
					r.Header.Set("Content-Type", "application/json")
					r.Header.Set("Connect-Protocol-Version", "1")
					rec := httptest.NewRecorder()
					h.ServeHTTP(rec, r)
					if allow {
						require.Equal(t, 200, rec.Code)
					} else {
						require.Equal(t, 403, rec.Code)
						require.Contains(t, rec.Body.String(), "this API key cannot call this API")
					}
				}
				check(handler, proc)
				check(rest, path)
				_, err = grpc.CallUnary(t.Context(), connect.NewRequest(req))
				if allow {
					require.NoError(t, err)
					require.Len(t, guest.calls, 3)
				} else {
					require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
					require.Empty(t, guest.calls)
					require.Zero(t, guest.plans)
				}
			})
		}
	}
}
