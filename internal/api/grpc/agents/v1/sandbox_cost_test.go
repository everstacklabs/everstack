package v1

import (
	"bytes"
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	sandboxlc "github.com/everstacklabs/everstack/internal/orchestrator/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"google.golang.org/protobuf/encoding/protojson"
)

func TestPGSandboxRunCosts(t *testing.T) {
	db := newSandboxRuntimeDB(t, "sandbox_cost")
	pgscratch.MustExec(t, db,
		`INSERT INTO sandbox_instances(id, tenant_id, session_id, backend, image, status, lifecycle_state, desired_state, config)
		 SELECT id, 'a', id, 'docker', 'image', 'stopped', state, state, '{"cpu_limit":1}'
		 FROM (VALUES ('box','sleeping'),('archive','archived'),('free','stopped'),('none','stopped')) v(id,state)`,
		// The older run was inserted later. A different tenant has a more
		// recent run under each of two identical sandbox IDs.
		`INSERT INTO sandbox_usage_records(sandbox_id, session_id, tenant_id, backend, lifecycle_event,
			period_start, period_end, duration_seconds, cost_total_usd)
		 SELECT id, id, tenant, 'docker', 'stop', started::timestamptz, started::timestamptz + interval '1 hour', 3600, cost
		 FROM (VALUES
		  ('box','a','2026-01-04',0.015604935), ('box','a','2026-01-01',3),
		  ('box','b','2026-02-01',9), ('none','b','2026-02-01',7),
		  ('archive','a','2026-01-02',0.00777), ('free','a','2026-01-03',0)
		 ) v(id,tenant,started,cost)`)

	ctx := contextkeys.WithTenantID(context.Background(), "a")
	mgr := sandbox.NewManager(namedCatalogBackend{name: "docker"}, sandbox.GlobalSandboxConfig{
		Pricing: sandbox.SandboxPricingConfig{Enabled: true, CPUPerHourUSD: 1},
	})
	t.Cleanup(func() { _ = mgr.DestroyAll(context.Background()) })
	s := &Server{db: db, sandboxMgr: mgr, lifecycleRepo: sandboxlc.NewRepository(db)}
	cached := make(map[string]*sandbox.Instance)
	for _, id := range []string{"box", "archive", "free", "none"} {
		cached[id] = &sandbox.Instance{ID: id, Status: sandbox.StatusRunning, BillingStartedAt: time.Now().Add(-time.Hour),
			Config: sandbox.InstanceConfig{TenantID: "a", SessionID: id}}
	}
	mgr.SeedInstancesForTest(cached)
	read := func() map[string]*agentspb.SandboxInstance {
		t.Helper()
		list, err := s.ListSandboxInstances(ctx, connect.NewRequest(&agentspb.ListSandboxInstancesRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		result := make(map[string]*agentspb.SandboxInstance)
		for _, row := range list.Msg.Instances {
			result[row.Id] = row
			res, err := s.GetSandboxInstance(ctx, connect.NewRequest(&agentspb.GetSandboxInstanceRequest{SandboxId: row.Id}))
			if err != nil {
				t.Fatal(err)
			}
			detail := res.Msg.Instance
			if (detail.LastComputeCostUsd == nil) != (row.LastComputeCostUsd == nil) ||
				detail.GetLastComputeCostUsd() != row.GetLastComputeCostUsd() ||
				(detail.BillingStartedAt == nil) != (row.BillingStartedAt == nil) ||
				(detail.BillingEndedAt == nil) != (row.BillingEndedAt == nil) ||
				detail.CurrentComputeUnavailable != row.CurrentComputeUnavailable || (row.BillingEndedAt != nil && detail.CurrentComputeCostUsd != row.CurrentComputeCostUsd) {
				t.Fatalf("list/detail billing mismatch for %s", row.Id)
			}
		}
		if len(result) != 4 {
			t.Fatalf("got %d instances", len(result))
		}
		return result
	}
	rows := read()
	for id, want := range map[string]float64{"box": 0.015604935, "archive": 0.00777, "free": 0} {
		item := rows[id]
		if item.LastComputeCostUsd == nil || *item.LastComputeCostUsd != want || item.BillingStartedAt != nil || item.CurrentComputeCostUsd != 0 {
			t.Errorf("%s: want only last run cost %v, got %v", id, want, item)
		}
	}
	for _, id := range []string{"free", "none"} {
		wire, err := protojson.Marshal(rows[id])
		if err != nil || bytes.Contains(wire, []byte(`"lastComputeCostUsd"`)) != (id == "free") {
			t.Fatalf("zero must survive JSON, missing must be absent: %s %v", wire, err)
		}
	}

	// A wake starts a new period. The old cost must not be carried over,
	// including while the new allocation has yet to be priced.
	pgscratch.MustExec(t, db, `UPDATE sandbox_instances SET status='running', lifecycle_state='running', desired_state='running' WHERE id='box'`)
	if box := read()["box"]; box.LastComputeCostUsd != nil || box.CurrentComputeCostUsd != 0 {
		t.Fatalf("stale charge on wake: %v", box)
	}
	pgscratch.MustExec(t, db, `UPDATE sandbox_instances SET billing_started_at=now()-interval '1 minute' WHERE id='box'`)
	if box := read()["box"]; box.LastComputeCostUsd != nil || box.CurrentComputeSeconds <= 0 || box.CurrentComputeCostUsd != float64(box.CurrentComputeSeconds)/3600 {
		t.Fatalf("expected only the live charge: %v", box)
	}
	pgscratch.MustExec(t, db, `UPDATE sandbox_instances SET lifecycle_state='stopping', billing_ended_at=billing_started_at+interval '30 seconds' WHERE id='box'`)
	if box := read()["box"]; box.LastComputeCostUsd != nil || box.CurrentComputeCostUsd != 30.0/3600 || box.CurrentComputeSeconds != 30 {
		t.Fatalf("expected frozen window, got %v", box)
	}
	pgscratch.MustExec(t, db, `UPDATE sandbox_instances SET billing_terms='{"version":1,"tier":"pro","pricing":{"enabled":true,"currency":"USD","cpu_per_hour_usd":0.4}}' WHERE id='box'`)
	if box := read()["box"]; box.CurrentComputeCostUsd != (float64(box.CurrentComputeSeconds)/3600)*0.4 {
		t.Errorf("opening price ignored: %v", box)
	}
	pgscratch.MustExec(t, db, `UPDATE sandbox_instances SET billing_terms='{}' WHERE id='box'`)
	if box := read()["box"]; !box.CurrentComputeUnavailable || box.CurrentComputeCostUsd != 0 {
		t.Errorf("missing price was replaced by a current price: %v", box)
	}
	pgscratch.MustExec(t, db, `INSERT INTO sandbox_usage_records(sandbox_id, session_id, tenant_id, backend, lifecycle_event,
		period_start, period_end, duration_seconds, cost_total_usd)
		SELECT id, session_id, tenant_id, backend, 'stop', billing_started_at, billing_ended_at, 30, 30.0/3600 FROM sandbox_instances WHERE id='box'`,
		`UPDATE sandbox_instances SET status='stopped', lifecycle_state='sleeping', billing_started_at=NULL, billing_ended_at=NULL WHERE id='box'`)
	if box := read()["box"]; box.GetLastComputeCostUsd() != 30.0/3600 || box.CurrentComputeCostUsd != 0 {
		t.Fatalf("ledger handoff changed the amount: %v", box)
	}
	pgscratch.MustExec(t, db, `DROP TABLE sandbox_usage_records`)
	if box := read()["box"]; box.LastComputeCostUsd != nil {
		t.Fatal("failed ledger read produced a charge")
	}
}

func TestSandboxManagerRunCostMatchesDetail(t *testing.T) {
	mgr := sandbox.NewManager(namedCatalogBackend{name: "docker"}, sandbox.GlobalSandboxConfig{
		Pricing: sandbox.SandboxPricingConfig{Enabled: true, CPUPerHourUSD: 1},
	})
	t.Cleanup(func() {
		mgr.SeedSessionsForTest(nil)
		_ = mgr.DestroyAll(context.Background())
	})
	s := &Server{sandboxMgr: mgr}
	start := time.Now().Add(-2 * time.Hour)
	mgr.SeedLiveInstancesForTest(map[string]*sandbox.Instance{
		"box": {ID: "box", Status: sandbox.StatusRunning, LifecycleState: sandbox.LifecycleStopping,
			BillingStartedAt: start, BillingEndedAt: start.Add(time.Hour),
			Config: sandbox.InstanceConfig{TenantID: "a", SessionID: "test", CPULimit: 1}},
	})
	ctx := contextkeys.WithTenantID(context.Background(), "a")
	list, err := s.ListSandboxInstances(ctx, connect.NewRequest(&agentspb.ListSandboxInstancesRequest{}))
	if err != nil || len(list.Msg.Instances) != 1 {
		t.Fatalf("list failed: %v", err)
	}
	detail, err := s.GetSandboxInstance(ctx, connect.NewRequest(&agentspb.GetSandboxInstanceRequest{SandboxId: "box"}))
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []*agentspb.SandboxInstance{list.Msg.Instances[0], detail.Msg.Instance} {
		if item.CurrentComputeCostUsd != 1 || item.CurrentComputeSeconds != 3600 || item.LastComputeCostUsd != nil {
			t.Errorf("incorrect window: %v", item)
		}
	}
}

func TestPGSandboxOverviewSeparatesGrossActiveAndMissingCompute(t *testing.T) {
	db := newSandboxRuntimeDB(t, "overview_cost")
	pgscratch.MustExec(t, db,
		`INSERT INTO sandbox_usage_records(sandbox_id,session_id,tenant_id,backend,lifecycle_event,period_start,period_end,duration_seconds,cost_total_usd)
 VALUES ('a-1','1','a','docker','stop','2026-01-01 00:00Z','2026-01-01 01:00Z',3600,1.25),
        ('b-1','2','b','docker','stop','2026-01-01 00:00Z','2026-01-01 01:00Z',3600,10)`,
		`INSERT INTO sandbox_instances(id,tenant_id,session_id,backend,image,status,lifecycle_state,desired_state,config,billing_started_at,billing_ended_at)
 VALUES('a-2','a','3','docker','img','running','stopping','stopped','{"cpu_limit":1}','2026-01-01 02:00Z','2026-01-01 02:30Z')`)
	mgr := sandbox.NewManager(namedCatalogBackend{name: "docker"}, sandbox.GlobalSandboxConfig{Pricing: sandbox.SandboxPricingConfig{Enabled: true, CPUPerHourUSD: 1}})
	t.Cleanup(func() { _ = mgr.DestroyAll(context.Background()) })
	s := &Server{db: db, sandboxMgr: mgr}
	read := func() *agentspb.SandboxOverview {
		t.Helper()
		res, err := s.GetSandboxOverview(contextkeys.WithTenantID(t.Context(), "a"), connect.NewRequest(&agentspb.GetSandboxOverviewRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.Overview
	}
	if o := read(); o.ComputeUnavailable || o.LifetimeCostUsd != 1.75 || o.ActiveCostUsd != 0.5 || o.LifetimeComputeSeconds != 5400 || o.ActiveComputeSeconds != 1800 {
		t.Errorf("inconsistent total and active usage: %v", o)
	}
	pgscratch.MustExec(t, db, "DROP TABLE sandbox_usage_records")
	if o := read(); !o.Healthy || !o.ComputeUnavailable || o.LifetimeCostUsd != 0 || o.ActiveCostUsd != 0 {
		t.Errorf("missing ledger should leave health intact without publishing partial totals: %v", o)
	}
}
