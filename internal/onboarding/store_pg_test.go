package onboarding

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
)

// Exercise conflict timestamps and real backfill SQL using the shared PG harness.
func TestPostgresMilestones(t *testing.T) {
	db := pgscratch.New(t, "onboarding")
	migration, err := os.ReadFile(filepath.Join("..", "database", "migrations", "sql", "postgres", "onboarding_milestones_20261207033701", "up.sql"))
	if err != nil {
		t.Fatal(err)
	}
	pgscratch.MustExec(t, db, string(migration),
		`CREATE TABLE provider_configurations (organization_id UUID, is_trial BOOLEAN NOT NULL)`,
		`CREATE TABLE sandbox_instances (tenant_id TEXT, agent_id VARCHAR(255), config JSONB DEFAULT '{}')`,
		`CREATE TABLE agent_definitions (tenant_id UUID)`,
		`CREATE TABLE agent_sessions (tenant_id UUID, turn_count INTEGER)`,
		`CREATE TABLE api_key_activity_daily (tenant_id TEXT, surface TEXT)`,
	)
	const a = "11111111-1111-1111-1111-111111111111"
	const b = "22222222-2222-2222-2222-222222222222"
	const c = "33333333-3333-3333-3333-333333333333"
	s := NewStore(db, nil)
	ctx := context.Background()
	s.Mark(ctx, b, R2, nil)
	waitWrites(t, s)
	p, err := s.Progress(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Milestones) != 0 {
		t.Fatalf("foreign milestone: %+v", p)
	}
	s.Mark(ctx, a, R1, nil)
	waitWrites(t, s)
	p, err = s.Progress(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	first := p.Milestones[0].FirstAt
	// A fresh process has no dedupe cache and must still preserve first_at.
	s = NewStore(db, nil)
	time.Sleep(time.Millisecond)
	s.Mark(ctx, a, R1, map[string]any{"backfilled": true})
	waitWrites(t, s)
	p, err = s.Progress(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Milestones[0].FirstAt.Equal(first) || p.Milestones[0].Backfilled {
		t.Fatalf("timestamp/detail moved: %+v", p)
	}
	pgscratch.MustExec(t, db, `DELETE FROM onboarding_milestones WHERE tenant_id='`+a+`'`,
		`INSERT INTO provider_configurations VALUES ('`+a+`',false),('`+b+`',true),(NULL,false)`,
		`INSERT INTO sandbox_instances VALUES ('`+a+`',NULL,'{}'),('`+b+`','agent','{}')`,
		`INSERT INTO agent_definitions VALUES ('`+a+`')`,
		`INSERT INTO agent_sessions VALUES ('`+a+`',1)`,
		`INSERT INTO api_key_activity_daily VALUES ('`+a+`','mcp'),('`+a+`','telemetry'),('`+a+`','inference'),('`+c+`','inference'),('`+c+`','telemetry')`,
		`INSERT INTO onboarding_milestones (tenant_id,milestone) VALUES ('`+a+`','r2')`)
	s = NewStore(db, nil)
	p, err = s.Progress(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Milestones) != 6 {
		t.Fatalf("backfill: %+v", p)
	}
	for _, m := range p.Milestones {
		if m.ID != R2 && !m.Backfilled {
			t.Fatalf("not backfilled: %+v", m)
		}
	}
	activity, err := NewStore(db, nil).Progress(ctx, c)
	if err != nil || len(activity.Milestones) != 0 {
		t.Fatalf("admission backfilled: %+v err=%v", activity, err)
	}
	pgscratch.MustExec(t, db, `DELETE FROM provider_configurations`, `DELETE FROM sandbox_instances`, `DELETE FROM agent_definitions`, `DELETE FROM agent_sessions`, `DELETE FROM api_key_activity_daily`)
	again, err := NewStore(db, nil).Progress(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Milestones) != 6 {
		t.Fatalf("backfill regressed: %+v", again)
	}
}
