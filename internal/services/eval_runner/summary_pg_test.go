package eval_runner

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/everstacklabs/everstack/internal/database/migrations/migratedpg"
)

func TestPGRunSummaryAndLease(t *testing.T) {
	db := migratedpg.New(t, "eval_summary")
	db.SetMaxOpenConns(1)
	ctx := context.Background()
	// Shadow only the tables needed by the aggregator so we can exercise
	// stale writers and mixed legacy values independently of a model call.
	if _, err := db.ExecContext(ctx, `
        CREATE TEMP TABLE eval_runs (id text, tenant_id text,status text,lease_epoch bigint,
            total_items int,completed_items int,failed_items int,score_summary jsonb,updated_at timestamptz);
        CREATE TEMP TABLE eval_run_items (eval_run_id text,tenant_id text,status text,scores jsonb);
        INSERT INTO eval_runs VALUES ('r','a','running',2,0,0,0,'{}',NOW());
        INSERT INTO eval_run_items VALUES
            ('r','a','completed','{"Accuracy":false,"Quality":0,"Tone":"Formal","Tone_reason":"Legacy label","Mixed":"OK","Other_error":"failure"}'),
            ('r','a','completed','{"Accuracy":true,"Quality":1,"Tone":"Informal","Mixed":0.9}'),
            ('r','a','completed','{"Accuracy":true,"Quality":0.5,"Tone":"Formal","Mixed":0.8}'),
            ('r','b','completed','{"Tone":"Other tenant","Accuracy":false}'),
            ('r','a','failed','{"Tone":"Incomplete","Accuracy":false}');
        `); err != nil {
		t.Fatal(err)
	}
	r := &Runner{db: db}
	if err := r.updateRunStats(ctx, "r", "a", 1); !errors.Is(err, errEvalRunLeaseLost) {
		t.Fatalf("stale lease: %v", err)
	}
	if err := r.updateRunStats(ctx, "r", "a", 2); err != nil {
		t.Fatal(err)
	}
	var raw []byte
	if err := db.GetContext(ctx, &raw, `SELECT score_summary FROM eval_runs WHERE total_items=4 AND completed_items=3 AND failed_items=1`); err != nil {
		t.Fatal(err)
	}
	var out struct {
		Scores []struct {
			Name     string
			Count    int
			AvgScore *float64
			Labels   []struct {
				Label string
				Count int
			}
		}
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Scores) != 4 {
		t.Fatalf("unexpected measures %s", raw)
	}
	a, m, q, tone := out.Scores[0], out.Scores[1], out.Scores[2], out.Scores[3]
	if a.Name != "Accuracy" || a.AvgScore == nil || *a.AvgScore != 2.0/3 || q.AvgScore == nil || *q.AvgScore != .5 || m.AvgScore != nil || tone.AvgScore != nil ||
		tone.Count != 3 || len(tone.Labels) != 2 || tone.Labels[0].Label != "Formal" || tone.Labels[0].Count != 2 {
		t.Fatalf("bad summary %s", raw)
	}
	gates := GateResults([]byte(`[{"scorer_name":"Mixed","minimum":0},{"scorer_name":"Tone","minimum":0}]`), raw, 3, "completed")
	if len(gates) != 2 || gates[0].Actual != nil || gates[1].Actual != nil {
		t.Fatal("nonnumeric or mixed scores satisfied a minimum")
	}
	if _, err := db.ExecContext(ctx, `UPDATE eval_runs SET status='cancelled'`); err != nil {
		t.Fatal(err)
	}
	if err := r.updateRunStats(ctx, "r", "a", 2); !errors.Is(err, errEvalRunLeaseLost) {
		t.Fatalf("cancelled: %v", err)
	}
}
