package eval_runner

import "testing"

func TestRenderPromptTemplate(t *testing.T) {
	tmpl := []interface{}{
		map[string]interface{}{"role": "system", "content": "Be terse."},
		map[string]interface{}{"role": "user", "content": "Echo {{input}} (want {{ expected }})"},
	}
	out := renderPromptTemplate(tmpl, map[string]interface{}{"input": "green"}, "GREEN", "mustache")
	if len(out) != 2 {
		t.Fatalf("want 2 messages, got %d", len(out))
	}
	if out[1]["content"] != "Echo green (want GREEN)" {
		t.Fatalf("bad substitution: %q", out[1]["content"])
	}
	// engine "none" leaves vars untouched
	none := renderPromptTemplate(tmpl, "x", "y", "none")
	if none[1]["content"] != "Echo {{input}} (want {{ expected }})" {
		t.Fatalf("none engine should not substitute: %q", none[1]["content"])
	}
}

func TestTemplateText(t *testing.T) {
	cases := []struct {
		in   interface{}
		want string
	}{
		{"hi", "hi"},
		{map[string]interface{}{"input": "green"}, "green"},
		{map[string]interface{}{"only": "v"}, "v"},
		{float64(3), "3"},
		{true, "true"},
	}
	for _, c := range cases {
		if got := templateText(c.in); got != c.want {
			t.Errorf("templateText(%v)=%q want %q", c.in, got, c.want)
		}
	}
}

func TestTemplateContextAndInputFields(t *testing.T) {
	value := map[string]any{"content": "Question", "context": "Policy {{expected}}", "ticket": map[string]any{"id": float64(2)}}
	out := renderPromptTemplate([]any{map[string]any{"role": "user", "content": "{{ input }} {{context}} (#{{ input.ticket.id }}) {{input.missing}}{{untouched}}"}}, value, "Reference", "mustache")
	if got := out[0]["content"]; got != "Question Policy {{expected}} (#2) {{untouched}}" {
		t.Fatalf("rendered: %q", got)
	}
}

func TestJudgePromptPreservesEvidence(t *testing.T) {
	input := map[string]any{"content": "Ask {{output}}", "context": "Policy {{metadata}}"}
	got := buildJudgePrompt("{{input}}|{{output}}|{{context}}|{{expected}}|{{expected_output}}|{{metadata}}", input,
		"Answer {{expected}}", "Reference {{context}}", "Notes", "")
	want := `{"content":"Ask {{output}}","context":"Policy {{metadata}}"}|"Answer {{expected}}"|Policy {{metadata}}|"Reference {{context}}"|"Reference {{context}}"|"Notes"`
	if got != want {
		t.Errorf("judge received modified evidence: %q, want %q", got, want)
	}
	if got := buildJudgePrompt("{{context}}", input, nil, nil, "Notes", "Retrieved {{metadata}}"); got != "Retrieved {{metadata}}" {
		t.Errorf("retrieved context must take precedence verbatim: %q", got)
	}
	if got := buildJudgePrompt("{{context}}", map[string]any{"query": "legacy"}, nil, nil, nil, ""); got != `{"query":"legacy"}` {
		t.Errorf("legacy fallback lost: %q", got)
	}
}
