package lifecycle

import (
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
)

// Exercise the settings write followed by the same scan the gateway runs.
// Simulate a stale in-memory candidate even when the owner has disabled sleep.
func TestPGIdleCheckerHonorsSavedIntervals(t *testing.T) {
	db := pgscratch.New(t, "idle_settings")
	pgscratch.MustExec(t, db, sandboxInstancesDDL,
		"CREATE TABLE agent_sessions(trooper_id uuid, agent_id uuid, tenant_id text, status text)",
		"CREATE TABLE sandbox_crons(sandbox_id text, enabled boolean, auto_recreate boolean)",
		"CREATE TABLE sandbox_webhooks(LIKE sandbox_crons)",
		`INSERT INTO sandbox_instances (id, tenant_id, session_id, backend, image, persistent, last_used_at, status)
		 SELECT id,'tenant',id,'docker','img',true,NOW()-interval '5 minutes','running'
		 FROM unnest(ARRAY['disabled','longer','shorter','busy','trigger','fallback','revived']) id`,
		`UPDATE sandbox_instances SET last_used_at=NOW() WHERE id='revived'`,
		`UPDATE sandbox_instances SET agent_id='10000000-0000-4000-8000-000000000001' WHERE id='busy'`,
		`INSERT INTO agent_sessions VALUES ('10000000-0000-4000-8000-000000000001',NULL,'tenant','running')`,
		`UPDATE sandbox_instances SET persistent=false, keep_warm=true WHERE id='trigger'`,
		`INSERT INTO sandbox_crons VALUES ('trigger',true,true)`)
	repo := NewRepository(db)
	for id, minutes := range map[string]int32{"disabled": 0, "longer": 15, "shorter": 1, "busy": 1, "trigger": 1} {
		if err := repo.UpdateAutoIntervals(t.Context(), id, &minutes, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	checker := NewIdleChecker(db)
	checker.SpecialCandidates = func() []sandbox.IdleSleepCandidate {
		cutoff := time.Now().Add(-time.Minute)
		return []sandbox.IdleSleepCandidate{{ID: "disabled", IdleBefore: cutoff}, {ID: "longer", IdleBefore: cutoff}, {ID: "fallback", IdleBefore: cutoff}, {ID: "revived", IdleBefore: cutoff}}
	}
	checker.tick(t.Context())
	for id, want := range map[string]string{"disabled": "running", "longer": "running", "shorter": "sleeping", "busy": "running", "trigger": "running", "fallback": "sleeping", "revived": "running"} {
		var got string
		if err := db.Get(&got, "SELECT desired_state FROM sandbox_instances WHERE id=$1", id); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s desired state = %s, want %s", id, got, want)
		}
	}
}
