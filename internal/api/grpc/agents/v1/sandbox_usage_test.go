package v1

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestPGSandboxUsageRangeSortExportAndSettlement(t *testing.T) {
	db := newSandboxRuntimeDB(t, "usage_meter")
	pgscratch.MustExec(t, db, `
		INSERT INTO sandbox_instances(id,session_id,tenant_id,backend,image,status,lifecycle_state,name,config,billing_started_at,billing_ended_at)
		SELECT id,id,tenant,'docker','image',state,state,name,
			'{"cpu_limit":2,"metered":{"cpu_limit":1},"env_vars":{"PRIVATE":"must not appear"}}'::jsonb,
			started::timestamptz,ended::timestamptz
		FROM (VALUES
		('one','a','sleeping','Zed',NULL,NULL),
		('deleted','a','terminated','Deleted',NULL,NULL),
		('active','a','running','Alpha','2024-02-01T00:00:02Z',NULL),
		('frozen','a','stopping','Beta','2024-01-31T23:59:58.5Z','2024-02-01T00:00:03.5Z'),
		('elsewhere','b','running','Foreign','2024-02-01T00:00:01Z',NULL)
		) v(id,tenant,state,name,started,ended)`, `
		INSERT INTO sandbox_usage_records(sandbox_id, session_id, tenant_id, backend, lifecycle_event,period_start,period_end,duration_seconds,cost_total_usd)
		SELECT id,id,tenant,'docker','stop',started::timestamptz,started::timestamptz+seconds*interval '1 second',seconds,cost
		FROM (VALUES
			('one','a','2024-01-31T23:59:57.5Z',5,10.0),
			('one','a','2024-02-01T00:00:04Z',3,0.25),
			('gone','a','2024-02-01T00:00:04Z',2,1.0),
			('deleted','a','2024-02-01T00:00:05Z',2,0),
			('one','b','2024-02-01T00:00:02Z',2,999.0),
			('future','a','2024-02-01T00:00:12Z',1,999.0)
		) v(id,tenant,started,seconds,cost)`)
	mgr := sandbox.NewManager(namedCatalogBackend{name: "docker"}, sandbox.GlobalSandboxConfig{Pricing: sandbox.SandboxPricingConfig{
		Enabled: true, CPUPerHourUSD: 3600, TierMultipliers: map[string]float64{"pro": 0.5}}})
	mgr.SetTenantTierResolver(func(string) string { return "pro" })
	t.Cleanup(func() { _ = mgr.DestroyAll(context.Background()) })
	s := &Server{db: db, sandboxMgr: mgr}
	ctx := contextkeys.WithTenantID(t.Context(), "a")
	at := timestamppb.New(time.Date(2024, 2, 1, 0, 0, 12, 0, time.UTC))
	req := &agentspb.ListSandboxUsageRequest{Month: "2024-02", AsOf: at, Limit: 2}
	read := func() *agentspb.ListSandboxUsageResponse {
		t.Helper()
		res, err := s.ListSandboxUsage(ctx, connect.NewRequest(req))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}
	feb := read()
	if feb.Total != 5 || len(feb.Rows) != 2 || feb.Runs != 6 || feb.ComputeSeconds != 22 || feb.SettledUsd != 5.25 ||
		feb.EstimatedUsd != 6.5 || feb.TotalUsd != 11.75 || feb.DeletedUsd != 1 || feb.DeletedCount != 2 || feb.EstimatedCount != 2 ||
		feb.Rows[0].SandboxId != "active" || feb.Rows[0].TotalUsd != 5 || feb.Rows[1].SandboxId != "one" || feb.Rows[1].TotalUsd != 4.25 {
		t.Fatalf("February costs do not reconcile: %v", feb)
	}
	req.Offset = 2
	req.Revision = feb.Revision
	page := read()
	if page.TotalUsd != feb.TotalUsd || page.Rows[0].SandboxId != "frozen" || page.Rows[0].ComputeSeconds != 3 ||
		!page.Rows[1].Deleted || page.Rows[1].SandboxId != "gone" || page.Rows[1].Name != "" {
		t.Fatalf("second page: %v", page)
	}
	req.Offset = 4
	if p := read(); len(p.Rows) != 1 || !p.Rows[0].Deleted || p.Rows[0].TotalUsd != 0 {
		t.Fatalf("waived run: %v", p)
	}
	req.Offset, req.Revision, req.Sort, req.Limit = 0, "", "seconds_asc", 250
	if p := read(); len(p.Rows) != 5 || p.Rows[0].SandboxId != "deleted" || p.Rows[1].SandboxId != "gone" {
		t.Fatalf("stable ties and sort: %v", p)
	}
	req.Month = "2024-01"
	jan := read()
	if jan.TotalUsd != 7 || jan.ComputeSeconds != 5 || jan.EstimatedUsd != 1 || jan.SettledUsd != 6 {
		t.Fatalf("partial month: %v", jan)
	}
	req.Month = "all"
	all := read()
	if all.TotalUsd != jan.TotalUsd+feb.TotalUsd || all.ComputeSeconds != jan.ComputeSeconds+feb.ComputeSeconds {
		t.Fatalf("adjacent reports: %v", all)
	}
	req.Month, req.Sort, req.Revision = "2024-02", "", feb.Revision
	pgscratch.MustExec(t, db, `INSERT INTO sandbox_usage_records(sandbox_id,session_id,tenant_id,backend,lifecycle_event,period_start,period_end,duration_seconds,cost_total_usd)
		 SELECT id,session_id,tenant_id,backend,'stop',billing_started_at,billing_ended_at,5,2.5 FROM sandbox_instances WHERE id='frozen'`)
	if _, err := s.ListSandboxUsage(ctx, connect.NewRequest(req)); connect.CodeOf(err) != connect.CodeAborted {
		t.Fatalf("mixed revisions in export: %v", err)
	}
	req.Revision = ""
	late := read()
	if late.TotalUsd != feb.TotalUsd || late.EstimatedCount != 1 || late.EstimatedUsd != 5 || late.SettledUsd != 6.75 {
		t.Fatalf("counted settled run twice: %v", late)
	}
	pgscratch.MustExec(t, db, `UPDATE sandbox_instances SET billing_started_at=NULL,billing_ended_at=NULL WHERE id='frozen'`)
	if closed := read(); closed.Revision != late.Revision {
		t.Fatal("settlement changed the same report")
	}
	req.Month = "2021-06"
	if empty := read(); empty.Total != 0 || empty.TotalUsd != 0 || len(empty.Rows) != 0 {
		t.Fatalf("empty usage: %v", empty)
	}
	pgscratch.MustExec(t, db, `DROP TABLE sandbox_usage_records`)
	if _, err := s.ListSandboxUsage(ctx, connect.NewRequest(req)); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatal("ledger error must not report zero")
	}
}

func TestSandboxUsageRejectsInvalidScopeAndPeriods(t *testing.T) {
	now := time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC)
	before := timestamppb.New(now.Add(-time.Hour))
	after := timestamppb.New(now.Add(time.Hour))
	for _, req := range []*agentspb.ListSandboxUsageRequest{
		{Month: "2024-13"}, {Month: "2024-04"}, {Month: "yesterday"}, {Limit: 251}, {Offset: -1}, {Sort: "total; drop"},
		{AsOf: after}, {StartTime: before}, {EndTime: before}, {Month: "all", StartTime: before, EndTime: after},
		{StartTime: after, EndTime: before}, {StartTime: before, EndTime: before},
	} {
		if _, _, err := usagePeriod(req, now); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("accepted invalid request: %v, %v", req, err)
		}
	}
	current, _, err := usagePeriod(&agentspb.ListSandboxUsageRequest{}, now)
	if err != nil || current.Start.Day() != 1 || current.Start.Hour() != 0 || !current.End.Equal(now) {
		t.Fatalf("current month: %v, %v", current, err)
	}
	custom, _, err := usagePeriod(&agentspb.ListSandboxUsageRequest{StartTime: before, EndTime: after}, now)
	if err != nil || !custom.Start.Equal(before.AsTime()) || !custom.End.Equal(now) {
		t.Fatalf("custom range: %v, %v", custom, err)
	}
	if _, err := (&Server{}).ListSandboxUsage(context.Background(), connect.NewRequest(&agentspb.ListSandboxUsageRequest{})); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("missing tenant: %v", err)
	}
}
