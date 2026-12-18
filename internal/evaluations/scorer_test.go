package evaluations

import "testing"

func TestOutputType(t *testing.T) {
	for _, tc := range []struct {
		data, declared  string
		choices, manual bool
		want            string
	}{
		{"BUILTIN_EXACT_MATCH", "numeric", false, false, "boolean"},
		{"builtin_length_budget", "", false, false, "boolean"},
		{"builtin_tool_correctness_ordered", "", false, false, "numeric"},
		{"builtin_levenshtein", "", false, false, "numeric"},
		{"CATEGORICAL", "", false, true, "categorical"},
		{"CATEGORICAL", "", false, false, "numeric"},
		{"LLM_JUDGE", "", true, false, "choice"},
		{"LLM_JUDGE", "boolean", true, false, "boolean"},
		{"BOOLEAN", "", false, false, "boolean"},
		{"CODE_SCORER", "", false, false, "numeric"},
	} {
		if got := OutputType(tc.data, tc.declared, tc.choices, tc.manual); got != tc.want {
			t.Errorf("%+v got %s", tc, got)
		}
	}
}
