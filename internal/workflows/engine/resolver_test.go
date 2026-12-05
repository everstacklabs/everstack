package engine

import (
	"testing"
	"time"
)

// interpolate runs InterpolateTemplate with a deadline so a regression to the
// old non-terminating rescan fails the test instead of hanging the suite.
func interpolate(t *testing.T, ec *ExecutionContext, template string) string {
	t.Helper()
	done := make(chan string, 1)
	go func() { done <- ec.Ledger.InterpolateTemplate(template, ec) }()
	select {
	case got := <-done:
		return got
	case <-time.After(2 * time.Second):
		t.Fatalf("InterpolateTemplate(%q) did not terminate", template)
		return ""
	}
}

func TestInterpolateTemplate(t *testing.T) {
	ec := NewExecutionContext()
	ec.SetVariable("name", "Ada")
	ec.SetVariable("nested", "{{name}}")
	ec.SetVariable("self", "{{self}}")
	ec.Metadata["region"] = "eu"

	cases := []struct {
		name, in, want string
	}{
		{"plain text untouched", "no tags here", "no tags here"},
		{"variable", "hi {{name}}", "hi Ada"},
		{"variable with spaces", "hi {{ name }}!", "hi Ada!"},
		{"metadata", "region={{meta.region}}", "region=eu"},
		{"unknown metadata resolves empty", "x={{meta.missing}}", "x="},
		{"unresolved tag kept", "t={{ .input }}", "t={{ .input }}"},
		{"function-call syntax kept", `e={{ env "HOSTNAME" }}`, `e={{ env "HOSTNAME" }}`},
		{"resolution continues past an unresolved tag", "{{ .input }} {{name}} {{ .messages }}", "{{ .input }} Ada {{ .messages }}"},
		{"resolved value is not rescanned", "{{nested}}", "{{name}}"},
		{"self-referencing value terminates", "{{self}}", "{{self}}"},
		{"unterminated tag kept", "a {{name", "a {{name"},
		{"empty tag kept", "a {{}} b", "a {{}} b"},
		{"adjacent tags", "{{name}}{{name}}", "AdaAda"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := interpolate(t, ec, tc.in); got != tc.want {
				t.Fatalf("InterpolateTemplate(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestInterpolateTemplateNilLedger(t *testing.T) {
	var l *ExecutionLedger
	if got := l.InterpolateTemplate("{{name}}", NewExecutionContext()); got != "{{name}}" {
		t.Fatalf("nil ledger: got %q", got)
	}
}
