package v1

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	sandboxlc "github.com/everstacklabs/everstack/internal/orchestrator/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/stretchr/testify/require"
)

func TestMachineTerminateRecreate(t *testing.T) {
	s, owner, _ := productionRPCFixture(t)
	db := s.sandboxApps.Projects.DB
	s.SetLifecycleRepo(sandboxlc.NewRepository(db))
	s.sandboxMgr.SetDBForTest(db)
	s.sandboxMgr.SetReleaseAccess(nil)
	s.SetSandboxOwnershipEnforce(false)
	server := machineTransports(t, s)
	member := machineCallers[2].context(t.Context(), owner)
	admin := machineCallers[1].context(t.Context(), owner)
	projectOwner := machineCallers[0].context(t.Context(), owner)
	call := func(ctx context.Context, method, path, body string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(ctx, method, "/v1/sandbox/"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		server.gateway.ServeHTTP(w, req)
		require.Equal(t, want, w.Code, w.Body.String())
	}
	state := func(id, want string) {
		t.Helper()
		var actual string
		require.NoError(t, db.Get(&actual, `SELECT desired_state FROM sandbox_instances WHERE id=$1`, id))
		require.Equal(t, want, actual)
	}
	call(member, "POST", "alias-peer/terminate", "{}", 403)
	call(member, "POST", "recreate", `{"sandbox_id":"main"}`, 403)
	call(member, "DELETE", "sid-main", "", 403)
	state("peer", "running")
	state("main", "running")
	call(admin, "POST", "alias-peer/stop", "{}", 200)
	state("peer", "sleeping")
	call(projectOwner, "POST", "main/terminate", "{}", 200)
	state("main", "terminated")
	pgscratch.MustExec(t, db, `UPDATE sandbox_instances SET lifecycle_state='terminated',destroyed_at=now(),
        config=jsonb_build_object('tenant_id',tenant_id,'session_id',session_id) WHERE id='main'`)
	// A cold gateway must check terminated rows too. Destroy purges the
	// persisted record by session ID and Recreate reads the saved config.
	mgr := &sandbox.SandboxManager{}
	mgr.SetDBForTest(db)
	mgr.SetProductionPolicy(s.sandboxApps.Projects)
	s.SetSandboxManager(mgr)
	call(member, "DELETE", "sid-main", "", 403)
	call(member, "POST", "recreate", `{"sandbox_id":"main"}`, 403)
	state("main", "terminated")
	pgscratch.MustExec(t, db, `UPDATE sandbox_instances SET workspace_incarnation='replacement',
        lifecycle_state='running',desired_state='running',destroyed_at=NULL WHERE id='main'`)
	call(member, "POST", "main/stop", "{}", 200)
	state("main", "sleeping")
}
