package serve

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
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

	"github.com/everstacklabs/everstack/internal/api/http/middleware"
	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
	sshproxy "github.com/everstacklabs/everstack/internal/ssh"
)

func TestProductionStreamNeedsLocalProof(t *testing.T) {
	h := hostingFixture(t)
	h.productionPool(t)
	h.server.SetEntryAuthorizationDB(nil)
	router := mux.NewRouter()
	bind, _ := machineRoutes(t, router)
	bind(h.server, func(fn http.HandlerFunc) http.Handler { return h.server.RequireSandboxOwnership(fn) })
	owner := hostingCallers[0].context(t.Context(), "one")
	const path = "/v1/sandbox/instances/{sandbox_id}/shell"
	for _, endpoint := range []string{path, "/v1/sandbox/{session_id}/browser/stream"} {
		for _, id := range []string{"one-main", "one-peer"} {
			op := machineRoute{method: "GET", path: endpoint}
			res := op.request(owner, router, id)
			require.Equal(t, 403, res.Code)
			require.Contains(t, res.Body.String(), "verify your session")
			require.Equal(t, 503, op.request(entryaccess.WithAuthorizationDB(owner, nil), router, id).Code)
		}
	}
	op := machineRoute{method: "GET", path: path}
	require.Equal(t, 426, op.request(owner, router, "one-spare").Code)
	h.apps.Projects = nil
	require.Equal(t, 426, op.request(owner, router, "one-main").Code)
}

func localStreamFixture(t *testing.T) (*hostingHTTP, string) {
	t.Helper()
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
	t.Setenv("EVS_PLATFORM_DSN", "")
	h := hostingFixture(t)
	h.productionPool(t)
	db := h.store.DB
	pgscratch.MustExec(t, db, `CREATE TABLE IF NOT EXISTS everstack.organizations(id uuid PRIMARY KEY,slug text);
 CREATE TABLE IF NOT EXISTS everstack.tenant_config(instance_id text,organization_id uuid,status text);
 CREATE TABLE IF NOT EXISTS everstack.organization_members(user_id uuid,organization_id uuid,role text,joined_at timestamptz DEFAULT now());
 CREATE TABLE IF NOT EXISTS everstack.sessions(id uuid PRIMARY KEY,user_id uuid,token text,expires_at timestamptz);
 INSERT INTO everstack.organizations(id,slug) VALUES(gen_random_uuid(),'shop');
 INSERT INTO everstack.tenant_config(instance_id,organization_id,status) SELECT 'one',id,'active' FROM everstack.organizations WHERE slug='shop'`)
	user := uuid.NewString()
	_, err := db.Exec(`INSERT INTO everstack.organization_members(user_id,organization_id,role) SELECT $1,id,'owner' FROM everstack.organizations WHERE slug='shop'`, user)
	require.NoError(t, err)
	h.server.SetEntryAuthorizationDB(nil)
	return h, user
}

func TestProductionLocalSessionRevocation(t *testing.T) {
	h, user := localStreamFixture(t)
	db := h.store.DB
	var err error
	h.server.ProductionRecheckInterval = 35 * time.Millisecond
	sidecar := streamSidecar(t)
	mgr := sandbox.NewManager(&streamGuest{port: sidecar.Listener.Addr().(*net.TCPAddr).Port}, sandbox.DefaultGlobalSandboxConfig())
	mgr.SetProductionPolicy(h.store)
	inst, ok := h.manager.GetBySandboxID("one-peer")
	require.True(t, ok)
	inst.Config.BrowserSidecar = &sandbox.BrowserSidecarConfig{}
	mgr.SeedLiveInstancesForTest(map[string]*sandbox.Instance{inst.ID: inst})
	t.Cleanup(func() { mgr.SeedSessionsForTest(nil); _ = mgr.DestroyAll(context.Background()) })
	h.server.SetSandboxManager(mgr)
	router := mux.NewRouter()
	bind, _ := machineRoutes(t, router)
	bind(h.server, func(fn http.HandlerFunc) http.Handler { return h.server.RequireSandboxOwnership(fn) })
	auth := middleware.NewAPIKeyInterceptorWithSessionDB(false, db)
	handler := auth.WithAPIKeyValidation(router)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	var org string
	require.NoError(t, db.Get(&org, `SELECT organization_id FROM everstack.organization_members WHERE user_id=$1`, user))
	scoped := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scope := contextkeys.RequestInstanceScope{InstanceID: "one", OrganizationID: org}
		handler.ServeHTTP(w, r.WithContext(contextkeys.WithRequestInstanceScope(r.Context(), scope)))
	}))
	t.Cleanup(scoped.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	dial := func(server *httptest.Server, id string) *websocket.Conn {
		t.Helper()
		token := uuid.NewString()
		_, err := db.Exec(`INSERT INTO everstack.sessions(id,user_id,token,expires_at) VALUES($1,$2,$3,now()+interval '10 minutes')`, id, user, token)
		require.NoError(t, err)
		headers := make(http.Header)
		headers.Set("Cookie", "es_everstack_session="+token)
		headers.Set("Origin", server.URL)
		ws, res, err := websocket.Dial(ctx, server.URL+"/v1/sandbox/instances/one-peer/browser/stream", &websocket.DialOptions{HTTPHeader: headers})
		if err != nil && res != nil {
			t.Fatalf("local stream status %d", res.StatusCode)
		}
		require.NoError(t, err)
		t.Cleanup(func() { ws.CloseNow() })
		return ws
	}
	revokedID := uuid.NewString()
	revoked, live := dial(server, revokedID), dial(scoped, uuid.NewString())
	_, err = db.Exec(`DELETE FROM everstack.sessions WHERE id=$1`, revokedID)
	require.NoError(t, err)
	read, stop := context.WithTimeout(ctx, 2*time.Second)
	defer stop()
	_, _, err = revoked.Read(read)
	require.Equal(t, websocket.StatusPolicyViolation, websocket.CloseStatus(err))
	require.NoError(t, live.Write(ctx, websocket.MessageText, []byte("still authorized")))
	_, data, err := live.Read(ctx)
	require.NoError(t, err)
	require.Equal(t, "still authorized", string(data))
	_, err = db.Exec(`UPDATE everstack.organization_members SET role='member' WHERE user_id=$1`, user)
	require.NoError(t, err)
	read, stop = context.WithTimeout(ctx, 2*time.Second)
	defer stop()
	_, _, err = live.Read(read)
	require.Equal(t, websocket.StatusPolicyViolation, websocket.CloseStatus(err), "a live session must also lose access on demotion")
}

func TestProductionLocalLoginAndSignature(t *testing.T) {
	h, user := localStreamFixture(t)
	db := h.store.DB
	pgscratch.MustExec(t, db, `CREATE TABLE IF NOT EXISTS everstack.users (LIKE users);
 CREATE TABLE IF NOT EXISTS everstack.user_credential_revocations(user_id uuid,revoked_at timestamptz);
 CREATE TABLE IF NOT EXISTS everstack.user_bans(user_id uuid,email_lower text,lifted_at timestamptz)`)
	var org string
	require.NoError(t, db.Get(&org, `SELECT organization_id FROM everstack.organization_members WHERE user_id=$1`, user))
	keys := sshproxy.NewKeyStore(db)
	h.server.SetSSHKeyStore(keys)
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	signer, err := ssh.NewSignerFromKey(priv)
	require.NoError(t, err)
	_, err = keys.AddKey(t.Context(), user, "one", "local", string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
	require.NoError(t, err)
	router := mux.NewRouter()
	bind, _ := machineRoutes(t, router)
	bind(h.server, func(fn http.HandlerFunc) http.Handler { return h.server.RequireSandboxOwnership(fn) })
	target := entryaccess.Target{InstanceID: "one", OrganizationID: org}
	cli := contextkeys.WithTenantAuthenticated(contextkeys.WithUserID(contextkeys.WithTenantID(t.Context(), "one"), user))
	cli = deviceauth.WithVerifiedLogin(cli, deviceauth.Login{UserID: user, InstanceID: "one", OrganizationID: org, IssuedAt: time.Now().Add(-time.Minute), ExpiresAt: time.Now().Add(time.Hour)})
	cli = entryaccess.WithDecision(cli, entryaccess.Decide(cli, db, user, target, "openai_bearer"))
	request := func(wantKey, wantCLI int) {
		t.Helper()
		stamp := strconv.FormatInt(time.Now().Unix(), 10)
		sig, err := signer.Sign(rand.Reader, []byte(stamp+":one-peer"))
		require.NoError(t, err)
		q := url.Values{"ts": {stamp}, "fp": {ssh.FingerprintSHA256(signer.PublicKey())}, "sig": {base64.StdEncoding.EncodeToString(ssh.Marshal(sig))}}
		const path = "/v1/sandbox/instances/one-peer/shell"
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", path+"?"+q.Encode(), nil))
		require.Equal(t, wantKey, w.Code, w.Body.String())
		w = httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequestWithContext(cli, "GET", path, nil))
		require.Equal(t, wantCLI, w.Code, w.Body.String())
	}
	request(426, 426)
	_, err = db.Exec(`INSERT INTO everstack.user_credential_revocations(user_id,revoked_at) VALUES($1,now())`, user)
	require.NoError(t, err)
	request(426, 403)
	_, err = db.Exec(`UPDATE everstack.organization_members SET role='member' WHERE user_id=$1`, user)
	require.NoError(t, err)
	request(403, 403)
}
