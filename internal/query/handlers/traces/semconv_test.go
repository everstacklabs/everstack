package traces

import "testing"

func TestModelFromAttrs_codingAgents(t *testing.T) {
	cases := []struct {
		name string
		in   map[string]string
		want string
	}{
		{"everstack llm.model", map[string]string{"llm.model": "gpt-4o"}, "gpt-4o"},
		{"gen_ai response model wins over request", map[string]string{"gen_ai.request.model": "claude-opus-4-6", "gen_ai.response.model": "claude-opus-4-6-20260101"}, "claude-opus-4-6-20260101"},
		{"claude code bare model fallback", map[string]string{"model": "claude-sonnet-4-6"}, "claude-sonnet-4-6"},
		{"none", map[string]string{"foo": "bar"}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ModelFromAttrs(c.in); got != c.want {
				t.Fatalf("ModelFromAttrs = %q, want %q", got, c.want)
			}
		})
	}
}

func TestProviderFromAttrs_explicitWinsOverInference(t *testing.T) {
	// An explicit provider attribute always wins over model-name inference.
	in := map[string]string{"gen_ai.system": "anthropic", "model": "glm-4.7"}
	if got := ProviderFromAttrs(in); got != "anthropic" {
		t.Fatalf("ProviderFromAttrs = %q, want anthropic (explicit attr wins)", got)
	}
}

func TestProviderFromAttrs_inferenceFallback(t *testing.T) {
	// No provider attribute -> infer from the model name. This is the GLM/Kimi
	// case: a coding agent pointed at an alternative endpoint emits only a model.
	cases := []struct {
		model string
		want  string
	}{
		{"glm-4.7", "zhipu"},
		{"kimi-k2.7-code", "moonshot"},
		{"moonshot-v1-128k", "moonshot"},
		{"claude-opus-4-6", "anthropic"},
		{"gpt-4o", "openai"},
		{"o3-mini", "openai"},
		{"gemini-2.5-pro", "google"},
		{"deepseek-chat", "deepseek"},
		{"qwen-2.5-coder", "alibaba"},
		{"grok-3", "xai"},
		{"some-unknown-model", ""},
	}
	for _, c := range cases {
		t.Run(c.model, func(t *testing.T) {
			got := ProviderFromAttrs(map[string]string{"model": c.model})
			if got != c.want {
				t.Fatalf("ProviderFromAttrs(model=%q) = %q, want %q", c.model, got, c.want)
			}
			if direct := InferProviderFromModel(c.model); direct != c.want {
				t.Fatalf("InferProviderFromModel(%q) = %q, want %q", c.model, direct, c.want)
			}
		})
	}
}

func TestToolNameFromAttrs(t *testing.T) {
	cases := []struct {
		name string
		in   map[string]string
		want string
	}{
		{"gen_ai", map[string]string{"gen_ai.tool.name": "read_file"}, "read_file"},
		{"claude code / codex", map[string]string{"tool_name": "Bash"}, "Bash"},
		{"gemini cli", map[string]string{"function_name": "run_shell_command"}, "run_shell_command"},
		{"none", map[string]string{}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ToolNameFromAttrs(c.in); got != c.want {
				t.Fatalf("ToolNameFromAttrs = %q, want %q", got, c.want)
			}
		})
	}
}

// TestAgentTokenAttrsRegistered guards that the coding-agent token keys are part
// of the coalesce lists (so they flow into the token SQL fragments).
func TestAgentTokenAttrsRegistered(t *testing.T) {
	wantIn := []string{"input_tokens", "input_token_count", "agent.tokens.input", "gen_ai.usage.input_tokens"}
	for _, k := range wantIn {
		if !contains(inputTokensAttrs, k) {
			t.Errorf("inputTokensAttrs missing %q", k)
		}
	}
	wantOut := []string{"output_tokens", "output_token_count", "agent.tokens.output"}
	for _, k := range wantOut {
		if !contains(outputTokensAttrs, k) {
			t.Errorf("outputTokensAttrs missing %q", k)
		}
	}
	if !contains(costAttrs, "cost_usd") {
		t.Errorf("costAttrs missing cost_usd (Claude Code cost would not render)")
	}
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}
