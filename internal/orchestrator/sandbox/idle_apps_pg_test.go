package lifecycle

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
)

func TestPGAppKeepsOnlyPublishedRunAwake(t *testing.T) {
	db := pgscratch.New(t, "app_idle")
	ddl, err := os.ReadFile("../../database/migrations/sql/postgres/sandbox_apps_20261212000200/up.sql")
	if err != nil {
		t.Fatal(err)
	}
	releases, err := os.ReadFile("../../database/migrations/sql/postgres/sandbox_app_releases_20261212000300/up.sql")
	if err != nil {
		t.Fatal(err)
	}
	pgscratch.MustExec(t, db, sandboxInstancesDDL, idleCheckerSideTables, string(ddl), string(releases),
		`INSERT INTO sandbox_instances(id,session_id,tenant_id,backend,image,last_used_at,persistent)
 SELECT id,id,'tenant','fcagent','img',now()-interval '2 hours',id='persistent'
 FROM unnest(ARRAY['regular','persistent','stale','unpublished','sleepable','building']) id`,
		`INSERT INTO sandbox_apps(sandbox_id,tenant_id,incarnation,run_id,label,port,health_path,keep_running,published,revision)
 SELECT id,tenant_id,workspace_incarnation,workspace_run_id,id,3000,'/',id<>'sleepable',id<>'unpublished',1 FROM sandbox_instances`,
		`UPDATE sandbox_instances SET workspace_run_id='another' WHERE id='stale'`,
		`UPDATE sandbox_apps SET published=false,keep_running=false,pending_release='build' WHERE sandbox_id='building'`)
	checker := NewIdleChecker(db)
	checker.AppsEnabled = true
	checker.SpecialCandidates = func() []sandbox.IdleSleepCandidate {
		return []sandbox.IdleSleepCandidate{{ID: "persistent", IdleBefore: time.Now()}}
	}
	checker.AppCanaryTenant = "tenant"
	checker.tick(context.Background())
	for _, id := range []string{"regular", "persistent", "stale", "unpublished", "sleepable", "building"} {
		want := DesireSleeping
		if id == "regular" || id == "persistent" || id == "building" {
			want = DesireRunning
		}
		if got := loadCommitted(t, NewRepository(db), id).Desired; got != want {
			t.Errorf("%s got %s want %s", id, got, want)
		}
	}
	checker.AppCanaryTenant = "another"
	checker.tick(context.Background())
	for _, id := range []string{"regular", "persistent", "building"} {
		if got := loadCommitted(t, NewRepository(db), id).Desired; got != DesireSleeping {
			t.Errorf("excluded tenant kept %s awake", id)
		}
	}
}
