package prompts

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
	schemaguard.Check(t, schema, schemaguard.Case{Name: "prompt_versions", Columns: promptVersionColumns, Model: PromptVersionReadModel{}, Tables: map[string]string{"": "prompt_versions"}})
}
