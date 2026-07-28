package migrations

import (
	"strings"
	"testing"
)

func TestSplitStatementsRespectsQuotedSemicolons(t *testing.T) {
	sql := `
COMMENT ON COLUMN sandbox_instances.billing_started_at IS
    'Start of the currently open billing window; NULL when inactive.';
SELECT 'it''s still one; statement';
SELECT "identifier;with;semicolons";
DO $body$
BEGIN
    PERFORM 'dollar-quoted; body';
END
$body$;
SELECT 1;
`

	parts := splitStatements(sql)
	if len(parts) != 5 {
		t.Fatalf("splitStatements() returned %d statements, want 5:\n%q", len(parts), parts)
	}

	if !strings.Contains(parts[0], "billing window; NULL") {
		t.Fatalf("first statement lost its quoted semicolon: %q", parts[0])
	}
	if !strings.Contains(parts[1], "it''s still one; statement") {
		t.Fatalf("second statement lost its escaped quote or semicolon: %q", parts[1])
	}
	if !strings.Contains(parts[2], `"identifier;with;semicolons"`) {
		t.Fatalf("third statement lost its quoted identifier: %q", parts[2])
	}
}

func TestStripSQLCommentsPreservesQuotedCommentMarkers(t *testing.T) {
	sql := `
SELECT '-- literal', '/* also literal */'; -- remove this comment
SELECT "identifier--literal"; /* remove this block */
SELECT 1;
`

	stripped := stripSQLComments(sql)
	for _, literal := range []string{
		"'-- literal'",
		"'/* also literal */'",
		`"identifier--literal"`,
	} {
		if !strings.Contains(stripped, literal) {
			t.Fatalf("stripSQLComments() removed quoted content %q:\n%s", literal, stripped)
		}
	}
	for _, comment := range []string{"remove this comment", "remove this block"} {
		if strings.Contains(stripped, comment) {
			t.Fatalf("stripSQLComments() retained comment %q:\n%s", comment, stripped)
		}
	}

	if parts := splitStatements(stripped); len(parts) != 3 {
		t.Fatalf("stripped SQL split into %d statements, want 3:\n%q", len(parts), parts)
	}
}
