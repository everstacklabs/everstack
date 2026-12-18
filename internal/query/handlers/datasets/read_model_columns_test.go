package datasets

import (
	"testing"

	"github.com/everstacklabs/everstack/internal/database/migrations/schemaguard"
)

// Every SELECT list must name exactly the struct's db tags (or sqlx fails the
// scan with "missing destination name") and only columns the migrations
// create (or Postgres fails the query).
func TestReadModelColumnsMatchStructsAndSchema(t *testing.T) {
	dir, err := schemaguard.RepoPostgresDir()
	if err != nil {
		t.Fatal(err)
	}
	schema, err := schemaguard.LoadPostgres(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []schemaguard.Case{
		{Name: "datasets", Columns: datasetColumns, Model: DatasetReadModel{}, Tables: map[string]string{"": "datasets"}},
		{Name: "dataset_items", Columns: datasetItemColumns, Model: DatasetItemReadModel{}, Tables: map[string]string{"": "dataset_items"}},
		{Name: "score_configs", Columns: scoreConfigColumns, Model: ScoreConfigReadModel{}, Tables: map[string]string{"": "score_configs"}},
		{Name: "eval_runs", Columns: evalRunColumns, Model: EvalRunReadModel{}, Tables: map[string]string{"": "eval_runs"}},
		{Name: "eval_run_items", Columns: evalRunItemColumns, Model: EvalRunItemReadModel{}, Tables: map[string]string{"eri": "eval_run_items", "di": "dataset_items"}},
	} {
		schemaguard.Check(t, schema, c)
	}
}
