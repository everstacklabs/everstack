package v1

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/lib/apikey"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	sandboxlc "github.com/everstacklabs/everstack/internal/orchestrator/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

type accessGuest struct {
	namedCatalogBackend
	plans   int
	calls   []string
	frame   string
	observe func(string, string)
}

func (g *accessGuest) Exec(_ context.Context, id string, req sandbox.ExecRequest) (*sandbox.ExecResult, error) {
	op := req.Command[4]
	g.calls = append(g.calls, id+"/"+op)
	if g.observe != nil {
		g.observe(id, op)
	}
	switch op {
	case "capture":
		return &sandbox.ExecResult{Stdout: g.frame}, nil
	case "status":
		return &sandbox.ExecResult{Stdout: "ready"}, nil
	case "tailscale/leave":
		return &sandbox.ExecResult{Stdout: "disconnected"}, nil
	case "tailscale/ssh/enable":
		return &sandbox.ExecResult{Stdout: "connected 100.64.0.1 ssh"}, nil
	case "tailscale/ssh/disable", "tailscale/join", "tailscale/status":
		return &sandbox.ExecResult{Stdout: "connected 100.64.0.1 private"}, nil
	}
	return &sandbox.ExecResult{ExitCode: 1}, nil
}

func productionAccessFixture(t *testing.T) (machineRPCServer, string, []machineTarget, *accessGuest) {
	t.Helper()
	s, tenant, targets := productionRPCFixture(t)
	guest := &accessGuest{namedCatalogBackend: namedCatalogBackend{name: "firecracker-agent"}, frame: desktopImage(t, "jpeg")}
	mgr := sandbox.NewManager(guest, sandbox.GlobalSandboxConfig{})
	mgr.ConfigureCloudNetwork(func(_ context.Context, id string) (bool, error) {
		guest.plans++
		return id == tenant, nil
	}, nil)
	live := map[string]*sandbox.Instance{}
	for _, target := range targets {
		inst, ok := s.sandboxMgr.GetBySandboxID(target.id)
		require.True(t, ok)
		live[target.id] = inst
	}
	mgr.SeedLiveInstancesForTest(live)
	t.Cleanup(func() { mgr.SeedSessionsForTest(nil); _ = mgr.DestroyAll(context.Background()) })
	s.db = s.sandboxApps.Projects.DB
	mgr.SetProductionPolicy(s.sandboxApps.Projects)
	s.SetSandboxManager(mgr)
	s.SetLifecycleRepo(sandboxlc.NewRepository(s.db))
	s.SetSandboxOwnershipEnforce(true)
	pgscratch.MustExec(t, s.db, `UPDATE sandbox_instances SET lifecycle_state='running',desired_state='running',
        status='running',workspace_run_id='run',config='{"network_mode":"allow","computer_use":true}'`)
	return machineTransports(t, s), tenant, targets, guest
}

func accessRequest(id, op string) *pb.UpdateSandboxAccessRequest {
	m := &pb.UpdateSandboxAccessRequest{SandboxId: id, Op: op}
	if op == "tailscale/join" {
		m.TailscaleAuthKey = "tskey-auth-" + "fixtureOnly"
	}
	return m
}

// Exercise the actual service plus the three registrations. Count both
// preflight plan reads and guest calls so an eventual denial is insufficient.
func (r machineRPCServer) access(t *testing.T, ctx context.Context, m *pb.UpdateSandboxAccessRequest, want codes.Code) {
	t.Helper()
	op := machineMethod{name: "UpdateSandboxAccess", method: "POST"}
	path := "/v1/sandbox/instances/" + m.SandboxId + "/access"
	require.Equal(t, op.blocked(want), r.callRequest(t, ctx, op, m, path))
	_, err := r.server.UpdateSandboxAccess(ctx, connect.NewRequest(proto.Clone(m).(*pb.UpdateSandboxAccessRequest)))
	if want == codes.OK {
		require.NoError(t, err)
	} else {
		require.Equal(t, connect.Code(want), connect.CodeOf(err))
	}
}

func TestProductionAccessOperations(t *testing.T) {
	rpc, tenant, targets, guest := productionAccessFixture(t)
	owner := machineCallers[0].context(t.Context(), tenant)
	restricted, err := apikey.PermissionCapabilities("restricted", []string{"sandboxes.read"})
	require.NoError(t, err)
	readKey := contextkeys.WithAPIKeySurfaces(machineCallers[4].context(t.Context(), tenant), restricted)
	for _, target := range targets {
		for _, op := range []string{"desktop/enable", "desktop/disable", "tailscale/join", "tailscale/leave", "tailscale/ssh/enable", "tailscale/ssh/disable", "tailscale/status"} {
			t.Run(target.id+"/"+op, func(t *testing.T) {
				read := op == "tailscale/status"
				req := accessRequest("alias-"+target.id, op)
				check := func(t *testing.T, ctx context.Context, allowed bool) {
					t.Helper()
					guest.plans, guest.calls = 0, nil
					if !allowed {
						var before, after string
						const query = `SELECT config::text FROM sandbox_instances WHERE id=$1`
						require.NoError(t, rpc.server.db.Get(&before, query, target.id))
						rpc.access(t, ctx, req, codes.PermissionDenied)
						require.Empty(t, guest.calls)
						require.Zero(t, guest.plans)
						require.NoError(t, rpc.server.db.Get(&after, query, target.id))
						require.Equal(t, before, after)
						return
					}
					rpc.access(t, ctx, req, codes.OK)
					var plans int
					if op == "tailscale/join" || op == "tailscale/ssh/enable" {
						plans = 4
					}
					require.Equal(t, plans, guest.plans)
					if op == "desktop/disable" {
						require.Empty(t, guest.calls)
						return
					}
					action := target.id + "/" + strings.Replace(op, "desktop/enable", "status", 1)
					require.Equal(t, []string{action, action, action, action}, guest.calls)
				}
				for _, actor := range machineCallers {
					t.Run(actor.name, func(t *testing.T) {
						check(t, actor.context(t.Context(), tenant), actor.production || read)
					})
				}
				check(t, readKey, read)
				check(t, sandbox.WithAgentSandbox(owner), read)
				check(t, contextkeys.WithAgentHop(owner, 1), read)
				check(t, contextkeys.WithAPIKeyID(owner, "key"), read)
			})
		}
	}
	guest.plans, guest.calls = 0, nil
	foreign := machineCallers[0].context(t.Context(), uuid.NewString())
	for _, op := range []string{"tailscale/join", "tailscale/status"} {
		missing := rpc.missingAccess(t, foreign, accessRequest("missing", op))
		for _, id := range []string{"main", "alias-peer"} {
			require.Equal(t, missing, rpc.missingAccess(t, foreign, accessRequest(id, op)))
		}
	}
	require.Empty(t, guest.calls)
	require.Zero(t, guest.plans)
}

func TestStatusReleasesMachineBeforeGuest(t *testing.T) {
	rpc, tenant, _, guest := productionAccessFixture(t)
	ctx := machineCallers[0].context(t.Context(), tenant)
	guest.observe = func(id, op string) {
		var locked string
		err := rpc.server.db.GetContext(ctx, &locked, `SELECT id FROM sandbox_instances WHERE id=$1 AND tenant_id=$2 FOR UPDATE NOWAIT`, id, tenant)
		if op == "tailscale/status" {
			require.NoError(t, err, "status must release the row before guest I/O")
			require.Equal(t, id, locked)
			return
		}
		var pg *pgconn.PgError
		require.ErrorAs(t, err, &pg)
		require.Equal(t, "55P03", pg.Code)
	}
	for _, op := range []string{"tailscale/status", "tailscale/ssh/disable"} {
		rpc.access(t, ctx, accessRequest("peer", op), codes.OK)
	}
	require.Len(t, guest.calls, 8)
}

func TestProductionAccessAvailability(t *testing.T) {
	rpc, tenant, _, guest := productionAccessFixture(t)
	member := machineCallers[2].context(t.Context(), tenant)
	viewer := machineCallers[3].context(t.Context(), tenant)
	key := machineCallers[4].context(t.Context(), tenant)
	read, err := apikey.PermissionCapabilities("restricted", []string{"sandboxes.read"})
	require.NoError(t, err)
	restricted := contextkeys.WithAPIKeySurfaces(key, read)
	join := accessRequest("alias-peer", "tailscale/join")
	pgscratch.MustExec(t, rpc.server.db, `ALTER TABLE hosting_placements RENAME TO unavailable_placements`)
	rpc.access(t, member, join, codes.Unavailable)
	require.Zero(t, guest.plans)
	require.Empty(t, guest.calls)
	rpc.access(t, viewer, accessRequest("peer", "tailscale/status"), codes.OK)
	require.Len(t, guest.calls, 4)
	store := rpc.server.sandboxApps.Projects
	rpc.server.sandboxApps.Projects = nil
	rpc.server.sandboxMgr.SetProductionPolicy(nil)
	rpc.access(t, member, join, codes.OK)
	rpc.access(t, key, join, codes.OK)
	rpc.access(t, restricted, join, codes.PermissionDenied)
	rpc.access(t, viewer, join, codes.PermissionDenied)
	require.Equal(t, 8, guest.plans)
	require.Len(t, guest.calls, 12)
	rpc.server.sandboxApps.Projects = store
	rpc.server.sandboxMgr.SetProductionPolicy(store)
	pgscratch.MustExec(t, rpc.server.db, `ALTER TABLE unavailable_placements RENAME TO hosting_placements; DELETE FROM hosting_placements`)
	rpc.access(t, member, join, codes.OK)
	rpc.access(t, key, join, codes.OK)
	rpc.access(t, restricted, join, codes.PermissionDenied)
	rpc.access(t, viewer, join, codes.PermissionDenied)
	require.Equal(t, 16, guest.plans)
	require.Len(t, guest.calls, 20)
}

func (r machineRPCServer) missingAccess(t *testing.T, ctx context.Context, m *pb.UpdateSandboxAccessRequest) []string {
	t.Helper()
	r.access(t, ctx, m, codes.NotFound)
	body, err := protojson.Marshal(m)
	require.NoError(t, err)
	response := func(h http.Handler, path string) string {
		req := httptest.NewRequestWithContext(ctx, "POST", path, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Connect-Protocol-Version", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		require.Equal(t, http.StatusNotFound, w.Code)
		require.Contains(t, w.Body.String(), "sandbox not found")
		return w.Body.String()
	}
	return []string{response(r.connect, "/"+r.server.AppName()+"/UpdateSandboxAccess"), response(r.gateway, "/v1/sandbox/instances/"+m.SandboxId+"/access")}
}
