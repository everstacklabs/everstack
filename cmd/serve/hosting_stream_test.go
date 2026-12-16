package serve

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"

	"github.com/everstacklabs/everstack/internal/agents/openaiapi"
	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
	sshproxy "github.com/everstacklabs/everstack/internal/ssh"
)

type streamGuest struct {
	sandbox.Backend
	port int
}

func (*streamGuest) Name() string                                      { return "test" }
func (*streamGuest) List(context.Context) ([]*sandbox.Instance, error) { return nil, nil }
func (g *streamGuest) ExposePort(context.Context, string, int, string) (int, error) {
	return g.port, nil
}
func (*streamGuest) UnexposePort(context.Context, string, int) error { return nil }
func (*streamGuest) Shell(context.Context, string, []string) (*sandbox.ShellSession, error) {
	client, guest := net.Pipe()
	go func() { defer guest.Close(); _, _ = io.Copy(guest, guest) }()
	return &sandbox.ShellSession{Conn: client}, nil
}

func TestOpenProductionWebSockets(t *testing.T) {
	policy, org, tokens := hostingPolicy(t)
	h := hostingFixtureWithTokens(t, tokens, policy)
	h.productionPool(t)
	pgscratch.MustExec(t, h.store.DB, `DELETE FROM hosting_placements WHERE sandbox_id='one-main';
 DELETE FROM sandbox_crons; DELETE FROM sandbox_webhooks;
 CREATE TABLE IF NOT EXISTS everstack.users (LIKE users)`)
	keys := sshproxy.NewKeyStore(h.store.DB)
	h.server.SetSSHKeyStore(keys)
	h.server.SetEntryAuthorizationDB(policy)
	h.server.ProductionRecheckInterval = 40 * time.Millisecond
	sidecar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			w.WriteHeader(200)
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		for {
			kind, data, err := conn.Read(r.Context())
			if err != nil || conn.Write(r.Context(), kind, data) != nil {
				return
			}
		}
	}))
	t.Cleanup(sidecar.Close)
	mgr := sandbox.NewManager(&streamGuest{port: sidecar.Listener.Addr().(*net.TCPAddr).Port}, sandbox.DefaultGlobalSandboxConfig())
	mgr.SetProductionPolicy(h.store)
	live := map[string]*sandbox.Instance{}
	for _, id := range []string{"one-main", "one-peer", "one-spare"} {
		inst, ok := h.manager.GetBySandboxID(id)
		require.True(t, ok)
		inst.Config.BrowserSidecar = &sandbox.BrowserSidecarConfig{}
		live[id] = inst
	}
	mgr.SeedLiveInstancesForTest(live)
	t.Cleanup(func() { mgr.SeedSessionsForTest(nil); _ = mgr.DestroyAll(context.Background()) })
	h.server.SetSandboxManager(mgr)
	router := mux.NewRouter()
	bind, _ := machineRoutes(t, router)
	bind(h.server, func(fn http.HandlerFunc) http.Handler { return h.server.RequireSandboxOwnership(fn) })
	server := httptest.NewServer(openaiapi.WithDeviceTokenAuth(router, tokens, policy, policy))
	t.Cleanup(server.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	echo := func(ws *websocket.Conn) {
		t.Helper()
		require.NoError(t, ws.Write(ctx, websocket.MessageBinary, []byte("hello")))
		_, msg, err := ws.Read(ctx)
		require.NoError(t, err)
		require.Equal(t, "hello", string(msg))
	}
	dial := func(role, id, path string, signed bool) *websocket.Conn {
		t.Helper()
		user := uuid.NewString()
		_, err := policy.Exec(`INSERT INTO everstack.organization_members VALUES($1,$2,$3)`, user, org, role)
		require.NoError(t, err)
		opts := websocket.DialOptions{HTTPHeader: make(http.Header)}
		if signed {
			_, priv, err := ed25519.GenerateKey(rand.Reader)
			require.NoError(t, err)
			signer, err := ssh.NewSignerFromKey(priv)
			require.NoError(t, err)
			_, err = keys.AddKey(ctx, user, "one", role, string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
			require.NoError(t, err)
			stamp := strconv.FormatInt(time.Now().Unix(), 10)
			sig, err := signer.Sign(rand.Reader, []byte(stamp+":"+id))
			require.NoError(t, err)
			params := url.Values{"ts": {stamp}, "fp": {ssh.FingerprintSHA256(signer.PublicKey())}, "sig": {base64.StdEncoding.EncodeToString(ssh.Marshal(sig))}}
			path += "?" + params.Encode()
		} else {
			token, err := tokens.Issue(deviceauth.Identity{UserID: user, OrganizationID: org, InstanceID: "one", ClientID: "evs-cli"})
			require.NoError(t, err)
			opts.HTTPHeader.Set("Authorization", "Bearer "+token)
		}
		ws, _, err := websocket.Dial(ctx, server.URL+"/v1/sandbox/"+path, &opts)
		require.NoError(t, err)
		t.Cleanup(func() { ws.CloseNow() })
		echo(ws)
		return ws
	}
	member := dial("member", "one-peer", "instances/alias-one-peer/shell", true)
	browser := dial("member", "one-main", "session-one-main/browser/stream", false)
	owner := dial("owner", "one-main", "session-one-main/shell", true)
	admin := dial("admin", "one-peer", "instances/one-peer/browser/stream", false)
	dev := dial("member", "one-spare", "session-one-spare/shell", false)
	// Simulate the verified context from cookie or API key middleware.
	// A role change must win over the original dashboard decision.
	dashboard := func(role string) *websocket.Conn {
		user := uuid.NewString()
		_, err := policy.Exec(`INSERT INTO everstack.organization_members VALUES($1,$2,$3)`, user, org, role)
		require.NoError(t, err)
		login := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			identity := contextkeys.WithTenantAuthenticated(contextkeys.WithCloudUserID(contextkeys.WithTenantID(r.Context(), "one"), user))
			d, _ := entryaccess.RequestDecision(hostingCallers[0].context(r.Context(), "one"))
			d.UserID, d.PlatformUserID, d.OrgID = user, user, org
			identity = entryaccess.WithDecision(identity, d)
			if role == "key" {
				identity = hostingCallers[4].context(r.Context(), "one")
			}
			router.ServeHTTP(w, r.WithContext(identity))
		}))
		t.Cleanup(login.Close)
		ws, _, err := websocket.Dial(ctx, login.URL+"/v1/sandbox/session-one-main/browser/stream", nil)
		require.NoError(t, err)
		t.Cleanup(func() { ws.CloseNow() })
		echo(ws)
		return ws
	}
	cookieOwner, demoted, key := dashboard("owner"), dashboard("member"), dashboard("key")
	p, err := h.store.Create(ctx, "one", "user", "open", "Open")
	require.NoError(t, err)
	_, err = h.store.Place(ctx, "one", p.ID, p.ProductionID, projects.Placement{Revision: 1, Slug: "web", Name: "Web", SandboxID: "one-main"})
	require.NoError(t, err)
	for _, ws := range []*websocket.Conn{member, browser, demoted, key} {
		read, stop := context.WithTimeout(ctx, 2*time.Second)
		_, _, err = ws.Read(read)
		stop()
		require.Equal(t, websocket.StatusPolicyViolation, websocket.CloseStatus(err), "%v", err)
		require.Contains(t, err.Error(), "Production access")
	}
	for _, ws := range []*websocket.Conn{owner, admin, dev, cookieOwner} {
		echo(ws)
	}
	pgscratch.MustExec(t, h.store.DB, `ALTER TABLE hosting_placements RENAME TO unavailable_placements`)
	for _, ws := range []*websocket.Conn{owner, admin, cookieOwner} {
		read, stop := context.WithTimeout(ctx, 2*time.Second)
		_, _, err = ws.Read(read)
		stop()
		require.Equal(t, websocket.StatusInternalError, websocket.CloseStatus(err), "%v", err)
	}
}
