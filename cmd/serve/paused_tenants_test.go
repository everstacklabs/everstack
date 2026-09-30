package serve

import (
	"context"
	"net/http"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/lib/tenantstatus"
	"github.com/jmoiron/sqlx"
)

type fakePausedWorkloads struct{ stopped, suspended, resumed []string }

func (f *fakePausedWorkloads) ResumeTenantAgents(_ context.Context, id string) (int, error) {
	f.resumed = append(f.resumed, id)
	return 1, nil
}

func (f *fakePausedWorkloads) StopTenantSandboxes(_ context.Context, id string) (int, error) {
	f.stopped = append(f.stopped, id)
	return 1, nil
}

func (f *fakePausedWorkloads) SuspendTenantAgents(_ context.Context, id string) (int, error) {
	f.suspended = append(f.suspended, id)
	return 1, nil
}

type fakePausedConnectors struct{ stopped, started []string }

func (f *fakePausedConnectors) StartTenantConnectors(_ context.Context, id string) int {
	f.started = append(f.started, id)
	return 1
}

func (f *fakePausedConnectors) StopTenantConnectors(_ context.Context, id string) int {
	f.stopped = append(f.stopped, id)
	return 1
}

func TestSweepPausedTenantsStopsEveryWorkloadOfEachPausedTenant(t *testing.T) {
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	mock.ExpectQuery(`status = 'paused'`).
		WillReturnRows(sqlmock.NewRows([]string{"instance_id"}).AddRow("inst-a").AddRow("inst-b"))
	checker := tenantstatus.New(sqlx.NewDb(raw, "sqlmock"), 0)
	w := &fakePausedWorkloads{}
	c := &fakePausedConnectors{}

	sw := newPausedTenantSweeper(checker, w, c)
	sw.sweep(context.Background())

	for name, got := range map[string][]string{"sandboxes": w.stopped, "agents": w.suspended, "channels": c.stopped} {
		if len(got) != 2 || got[0] != "inst-a" || got[1] != "inst-b" {
			t.Fatalf("%s stopped for %v, want both paused tenants", name, got)
		}
	}
	if len(w.resumed) != 0 || len(c.started) != 0 {
		t.Fatal("nothing is resumed while paused")
	}

	// inst-a is resumed: its agents and channels come back, inst-b stays down.
	mock.ExpectQuery(`status = 'paused'`).
		WillReturnRows(sqlmock.NewRows([]string{"instance_id"}).AddRow("inst-b"))
	sw.sweep(context.Background())
	if len(w.resumed) != 1 || w.resumed[0] != "inst-a" || len(c.started) != 1 || c.started[0] != "inst-a" {
		t.Fatalf("resumed=%v started=%v, want inst-a only", w.resumed, c.started)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestPausedTenantHostGuardIsANoOpOutsideManagedCloud(t *testing.T) {
	prev := pausedTenants
	pausedTenants = nil
	defer func() { pausedTenants = prev }()
	called := false
	h := pausedTenantHostGuard(httpHandlerFunc(func() { called = true }))
	h.ServeHTTP(nil, nil)
	if !called {
		t.Fatal("guard must pass straight through without a checker")
	}
}

type httpHandlerFunc func()

func (f httpHandlerFunc) ServeHTTP(_ http.ResponseWriter, _ *http.Request) { f() }
