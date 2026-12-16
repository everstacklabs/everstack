package serve

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/appservices"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type tunnelDriver struct{ appservices.Driver }

func (tunnelDriver) Dial(context.Context, appservices.Resource) (net.Conn, error) {
	client, server := net.Pipe()
	go func() {
		defer server.Close()
		r := bufio.NewReader(server)
		for range 7 { // AUTH, username and password as a RESP array.
			if _, err := r.ReadString('\n'); err != nil {
				return
			}
		}
		if _, err := io.WriteString(server, "+OK\r\n"); err != nil {
			return
		}
		cmd, err := r.ReadString('\n')
		if err != nil {
			return
		}
		count, reply := 2, "+PONG\r\n"
		if cmd == "*4\r\n" {
			count, reply = 8, "*2\r\n$1\r\n0\r\n*0\r\n"
		}
		for range count {
			if _, err := r.ReadString('\n'); err != nil {
				return
			}
		}
		_, _ = io.WriteString(server, reply)
	}()
	return client, nil
}

func TestHostingDatabaseTunnel(t *testing.T) {
	policy, org, tokens := hostingPolicy(t)
	h := hostingFixtureWithTokens(t, tokens, policy)
	m := h.apps.Databases
	m.Driver = tunnelDriver{}
	m.ProductionRecheckInterval = 40 * time.Millisecond
	admission := &serviceAdmission{db: policy, projects: h.store}
	observed := uuid.NewString()
	var calls atomic.Int32
	m.CheckLogin = func(ctx context.Context, tenant, id string) error {
		if login, ok := deviceauth.VerifiedLogin(ctx, tenant); ok && login.UserID == observed {
			// Two setup calls, two failed refreshes, one success, then
			// three consecutive failures while the tunnel stays open.
			n := calls.Add(1)
			if n > 2 && n != 5 {
				return appservices.ErrUnavailable
			}
		}
		return admission.checkLogin(ctx, tenant, id)
	}
	info, err := m.Create(hostingCallers[0].context(t.Context(), "one"), "one", "cache", "redis")
	require.NoError(t, err)
	_, err = m.DB.Exec("UPDATE sandbox_app_services SET status='ready',volume_uid='mock' WHERE tenant_id='one' AND id=$1", info.ID)
	require.NoError(t, err)
	server := httptest.NewServer(h)
	defer server.Close()
	path := "/v1/sandbox/app-services/" + info.ID
	login := func(role string) string {
		user := uuid.NewString()
		if role == "observed" {
			user = observed
			role = "owner"
		}
		_, err := policy.Exec("INSERT INTO everstack.organization_members VALUES($1,$2,$3)", user, org, role)
		require.NoError(t, err)
		token, err := tokens.Issue(deviceauth.Identity{UserID: user, OrganizationID: org, InstanceID: "one", ClientID: "evs-cli"})
		require.NoError(t, err)
		return "Bearer " + token
	}
	dial := func(auth string, status int) *websocket.Conn {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
		defer cancel()
		ws, res, err := websocket.Dial(ctx, server.URL+path+"/connect", &websocket.DialOptions{
			HTTPHeader: http.Header{"Authorization": []string{auth}}, Subprotocols: []string{"evs.database.v1.redis"},
		})
		require.NotNil(t, res)
		require.Equal(t, status, res.StatusCode)
		if status != 101 {
			require.Error(t, err)
			return nil
		}
		require.NoError(t, err)
		t.Cleanup(func() { ws.CloseNow() })
		_, greeting, err := ws.Read(ctx)
		require.NoError(t, err)
		require.Equal(t, "+OK\r\n", string(greeting))
		return ws
	}
	member := login("member")
	ws := dial(member, 101)
	p := h.create(t, "one")
	_, err = h.store.Place(t.Context(), "one", p.ID, p.ProductionID, projects.Placement{Revision: 1, Name: "Cache", Slug: "cache", ServiceID: info.ID})
	require.NoError(t, err)
	// A browser or API key cannot substitute for a device login, even
	// if the browser's own role could otherwise change production.
	for _, caller := range hostingCallers {
		if caller.name == "cli-admin" || caller.name == "cli-member" {
			continue
		}
		h.call(t, caller.context(t.Context(), "one"), "GET", path+"/connect", "", 403,
			"Authorization", "Bearer test", "Upgrade", "websocket", "Sec-WebSocket-Protocol", "evs.database.v1.redis")
	}
	var foreign string
	require.NoError(t, h.store.DB.Get(&foreign, `SELECT id FROM sandbox_app_services WHERE tenant_id='two'`))
	absent := func(id string) string {
		return h.call(t, t.Context(), "GET", "/v1/sandbox/app-services/"+id+"/connect", "", 404,
			"Authorization", member, "Upgrade", "websocket", "Sec-WebSocket-Protocol", "evs.database.v1.postgres")
	}
	require.Equal(t, absent(uuid.NewString()), absent(foreign))
	dial(member, 403)
	dial(login("viewer"), 403)
	dial(login("owner"), 101).CloseNow()
	admin := dial(login("admin"), 101)
	_, err = policy.Exec("UPDATE everstack.organization_members SET role='member' WHERE role='admin'")
	require.NoError(t, err)
	revoked, stopAdmin := context.WithTimeout(t.Context(), 3*time.Second)
	defer stopAdmin()
	_, _, err = admin.Read(revoked)
	require.NoError(t, revoked.Err(), "demoted admin retained a cached tunnel decision")
	require.Equal(t, websocket.StatusPolicyViolation, websocket.CloseStatus(err))
	h.call(t, t.Context(), "POST", path+"/inspect", `{"action":"keys"}`, 403, "Authorization", member)
	h.call(t, t.Context(), "POST", path+"/probe", "", 403, "Authorization", member)
	h.call(t, t.Context(), "POST", path+"/inspect", `{"action":"keys"}`, 200, "Authorization", login("owner"))
	// A tunnel established before placement must lose access on refresh.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	_, _, err = ws.Read(ctx)
	require.Error(t, err)
	require.NoError(t, ctx.Err())
	require.Equal(t, websocket.StatusPolicyViolation, websocket.CloseStatus(err))
	tracked := dial(login("observed"), 101)
	wait, stop := context.WithTimeout(t.Context(), 8*time.Second)
	defer stop()
	_, _, err = tracked.Read(wait)
	require.NoError(t, wait.Err())
	require.Equal(t, int32(8), calls.Load())
	require.Equal(t, websocket.StatusInternalError, websocket.CloseStatus(err))
	_, err = m.DB.Exec("ALTER TABLE hosting_placements RENAME TO unavailable_placements")
	require.NoError(t, err)
	dial(member, 503)
	admission.projects = nil
	dial(member, 403)
	h.apps.Projects = nil
	dial(member, 404)
}

type inspectDriver struct {
	tunnelDriver
	dials atomic.Int32
}

func (d *inspectDriver) Dial(ctx context.Context, resource appservices.Resource) (net.Conn, error) {
	d.dials.Add(1)
	return d.tunnelDriver.Dial(ctx, resource)
}

func TestProductionDatabaseInspection(t *testing.T) {
	h := hostingFixture(t)
	driver := &inspectDriver{}
	h.apps.Databases.Driver = driver
	owner, member := hostingCallers[0].context(t.Context(), "one"), hostingCallers[2].context(t.Context(), "one")
	info, err := h.apps.Databases.Create(owner, "one", "cache", "redis")
	require.NoError(t, err)
	_, err = h.store.DB.Exec("UPDATE sandbox_app_services SET status='ready',volume_uid='mock' WHERE tenant_id='one' AND id=$1", info.ID)
	require.NoError(t, err)
	const root = "/v1/sandbox/app-services"
	check := func(t *testing.T, ctx context.Context, want int, headers ...string) {
		t.Helper()
		before := driver.dials.Load()
		h.call(t, ctx, "POST", root+"/"+info.ID+"/inspect", `{"action":"keys"}`, want, headers...)
		h.call(t, ctx, "POST", root+"/"+info.ID+"/probe", "", want, headers...)
		if want == 200 {
			before += 2
		}
		require.Equal(t, before, driver.dials.Load())
	}
	check(t, member, 200)
	p := h.create(t, "one")
	_, err = h.store.Place(owner, "one", p.ID, p.ProductionID, projects.Placement{Revision: 1, Name: "Cache", Slug: "cache", ServiceID: info.ID})
	require.NoError(t, err)
	for _, actor := range hostingCallers {
		t.Run(actor.name, func(t *testing.T) {
			check(t, actor.context(t.Context(), "one"), wantAccess(actor.production, 200))
		})
	}
	check(t, sandbox.WithAgentSandbox(owner), 403)
	check(t, owner, 403, "Cookie", "evs_session=test", "Sec-Fetch-Site", "cross-site", "Origin", "https://other.test")
	h.call(t, member, "GET", root, "", 200)
	var foreign string
	require.NoError(t, h.store.DB.Get(&foreign, `SELECT id FROM sandbox_app_services WHERE tenant_id='two'`))
	absent := func(id string) string {
		return h.call(t, member, "POST", root+"/"+id+"/inspect", `{"action":"keys"}`, 404)
	}
	require.Equal(t, absent(uuid.NewString()), absent(foreign))
	_, err = h.store.DB.Exec("ALTER TABLE hosting_placements RENAME TO unavailable_placements")
	require.NoError(t, err)
	check(t, owner, 503)
	h.apps.Projects = nil
	check(t, member, 404)
}

func TestDatabaseShadowPolicyOutage(t *testing.T) {
	policy, org, _ := hostingPolicy(t)
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "shadow")
	admission := serviceAdmission{db: policy, projects: &projects.Store{Instances: projects.Instances{"one": {}}, DB: policy}}
	check := func() error {
		user := uuid.NewString()
		ctx := contextkeys.WithTenantAuthenticated(contextkeys.WithUserID(contextkeys.WithTenantID(t.Context(), "one"), user))
		ctx = deviceauth.WithVerifiedLogin(ctx, deviceauth.Login{
			UserID: user, InstanceID: "one", OrganizationID: org, IssuedAt: time.Now().Add(-time.Hour), ExpiresAt: time.Now().Add(time.Hour),
		})
		return admission.checkLogin(ctx, "one", "db")
	}
	// A definitive non-member refusal ends an open tunnel immediately.
	require.ErrorIs(t, check(), appservices.ErrForbidden)
	_, err := policy.Exec("ALTER TABLE everstack.organization_members RENAME COLUMN role TO unavailable")
	require.NoError(t, err)
	require.ErrorIs(t, check(), appservices.ErrUnavailable)
}
