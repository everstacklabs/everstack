package issues

import (
	"strings"
	"testing"
	"time"
)

func TestIssueSourceExcludesExplainSpans(t *testing.T) {
	for _, dedupe := range []bool{false, true} {
		sql, args := issueSourceOpts("tenant-a", time.Now().Add(-time.Hour), time.Now(), sourceOpts{dedupe: dedupe})
		want := 1
		if dedupe {
			want = 2
		}
		exclusion := "SpanAttributes['everstack.feature'] != 'issues.explain'"
		if got := strings.Count(sql, exclusion); got != want {
			t.Fatalf("dedupe=%v exclusions=%d want=%d SQL=%s", dedupe, got, want, sql)
		}
		if len(args) == 0 || !strings.Contains(sql, "UNION ALL") {
			t.Fatal("lost tenant/window/SDK branches")
		}
	}
}
