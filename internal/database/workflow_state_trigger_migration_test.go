package database

import (
	"os"
	"strings"
	"testing"
)

func TestWorkflowTriggerConstraintSwapUsesBoundedSchemaScopedLocks(t *testing.T) {
	for _, direction := range []string{"up.sql", "down.sql"} {
		path := "migrations/sql/postgres/workflow_state_and_trigger_cascade_20261202160000/" + direction
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		sql := string(data)
		if !strings.Contains(sql, "SET LOCAL lock_timeout = '5s'") {
			t.Fatalf("%s has no bounded lock timeout", direction)
		}
		if !strings.Contains(sql, "JOIN pg_namespace") || !strings.Contains(sql, "current_schema()") {
			t.Fatalf("%s does not scope constraint lookup to the current schema", direction)
		}
	}
}
