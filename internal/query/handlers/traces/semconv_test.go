package traces

import "testing"

func TestAttrFromMapPrecedence(t *testing.T) {
	attrs := map[string]string{"a": "", "b": "second", "c": "third"}
	if got := AttrFromMap(attrs, "a", "b", "c"); got != "second" {
		t.Errorf("AttrFromMap = %q, want 'second' (skips empty, first non-empty wins)", got)
	}
	if got := AttrFromMap(attrs, "missing"); got != "" {
		t.Errorf("AttrFromMap(missing) = %q, want empty", got)
	}
}

func TestModelAndProviderAcrossSemconvs(t *testing.T) {
	cases := []struct {
		name         string
		attrs        map[string]string
		wantModel    string
		wantProvider string
	}{
		{
			"everstack-native",
			map[string]string{"llm.model": "gpt-4o", "llm.provider": "openai"},
			"gpt-4o", "openai",
		},
		{
			"otel-genai",
			map[string]string{"gen_ai.response.model": "claude-3", "gen_ai.system": "anthropic"},
			"claude-3", "anthropic",
		},
		{
			"openinference",
			map[string]string{"llm.model_name": "mistral-large", "provider": "mistral"},
			"mistral-large", "mistral",
		},
	}
	for _, c := range cases {
		if got := ModelFromAttrs(c.attrs); got != c.wantModel {
			t.Errorf("%s: ModelFromAttrs = %q, want %q", c.name, got, c.wantModel)
		}
		if got := ProviderFromAttrs(c.attrs); got != c.wantProvider {
			t.Errorf("%s: ProviderFromAttrs = %q, want %q", c.name, got, c.wantProvider)
		}
	}
}

func TestSessionAndUserAcrossSemconvs(t *testing.T) {
	// OTel GenAI conversation id must group as a session.
	if got := SessionFromAttrs(map[string]string{"gen_ai.conversation.id": "conv-1"}); got != "conv-1" {
		t.Errorf("gen_ai.conversation.id session = %q, want conv-1", got)
	}
	// OpenInference session.id.
	if got := SessionFromAttrs(map[string]string{"session.id": "sess-2"}); got != "sess-2" {
		t.Errorf("session.id session = %q, want sess-2", got)
	}
	// Native takes precedence when multiple are present.
	if got := SessionFromAttrs(map[string]string{
		"trace.session_id": "native", "gen_ai.conversation.id": "conv",
	}); got != "native" {
		t.Errorf("precedence: session = %q, want native", got)
	}
	if got := UserFromAttrs(map[string]string{"user.id": "u-1"}); got != "u-1" {
		t.Errorf("user.id user = %q, want u-1", got)
	}
}

func TestSpanIOAcrossSemconvs(t *testing.T) {
	// OTel-GenAI generation span input/output.
	if got := SpanInputFromAttrs(map[string]string{"gen_ai.input.messages": "[in]"}); got != "[in]" {
		t.Errorf("gen_ai input = %q, want [in]", got)
	}
	if got := SpanOutputFromAttrs(map[string]string{"gen_ai.output.messages": "[out]"}); got != "[out]" {
		t.Errorf("gen_ai output = %q, want [out]", got)
	}
	// OpenInference.
	if got := SpanInputFromAttrs(map[string]string{"input.value": "oi-in"}); got != "oi-in" {
		t.Errorf("openinference input = %q, want oi-in", got)
	}
	// Native precedence.
	if got := SpanInputFromAttrs(map[string]string{
		"llm.request.messages": "native", "gen_ai.input.messages": "otel",
	}); got != "native" {
		t.Errorf("precedence input = %q, want native", got)
	}
	// Span-level I/O must NOT pull the trace-level payload key.
	if got := SpanInputFromAttrs(map[string]string{"trace.input": "trace-payload"}); got != "" {
		t.Errorf("span input wrongly read trace.input: %q", got)
	}
}
