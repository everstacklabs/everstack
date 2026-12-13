package eval_runner

import (
	"testing"

	"github.com/everstacklabs/everstack/internal/database/migrations/schemaguard"
)

func TestReadModelColumnsMatchStructsAndSchema(t *testing.T) {
	dir, err := schemaguard.RepoPostgresDir()
	if err != nil {
		t.Fatal(err)
	}
	schema, err := schemaguard.LoadPostgres(dir)
	if err != nil {
		t.Fatal(err)
	}
	schemaguard.Check(t, schema, schemaguard.Case{Name: "eval_schedules", Columns: evalScheduleColumns, Model: EvalScheduleRecord{}, Tables: map[string]string{"": "eval_schedules"}})
	schemaguard.Check(t, schema, schemaguard.Case{Name: "sampling_eval_rules", Columns: samplingEvalRuleColumns, Model: SamplingEvalRuleRecord{}, Tables: map[string]string{"": "sampling_eval_rules"}})
}
