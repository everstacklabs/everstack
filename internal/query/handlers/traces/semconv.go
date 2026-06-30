package traces

import (
	"fmt"
	"regexp"
	"strings"
)

// Multi-namespace attribute aliases.
//
// We accept several semantic-convention namespaces simultaneously:
//
//   - Everstack-native (`llm.*`, `trace.*`) — what our own SDKs and agents emit.
//   - OTel GenAI (`gen_ai.*`) — the official OpenTelemetry semantic-convention.
//   - OpenInference (also under `llm.*`, but with different field names) —
//     the de-facto convention used by LangChain, LlamaIndex, Instructor, etc.
//   - Coding agents — Claude Code, Gemini CLI, OpenAI Codex. They mostly mirror
//     `gen_ai.*` on their trace spans but carry agent-specific keys (notably
//     cost, which the standards have no slot for, and bare token keys).
//
// At read-time we coalesce across all of them so a span that arrived via any
// supported SDK or coding agent lands in the same columns. New attributes get
// added in one place here, not scattered through the handlers.
var (
	modelAttrs = []string{
		"llm.model",
		"gen_ai.response.model",
		"gen_ai.request.model",
		"llm.model_name",
		"llm.request.model",
		"model", // coding agents (Claude Code / Gemini CLI / Codex) bare key
	}
	providerAttrs = []string{
		"llm.provider",
		"gen_ai.provider.name", // OTel GenAI canonical (supersedes gen_ai.system)
		"gen_ai.system",
		"provider",
		"model.provider", // gateway model-resolution span carries the resolved provider here
	}
	inputTokensAttrs = []string{
		"llm.tokens.input",
		"gen_ai.usage.input_tokens",
		"gen_ai.usage.prompt_tokens",
		"llm.token_count.prompt",
		"input_tokens",       // Claude Code
		"input_token_count",  // Gemini CLI / Codex
		"agent.tokens.input", // Everstack agent runtime
	}
	outputTokensAttrs = []string{
		"llm.tokens.output",
		"gen_ai.usage.output_tokens",
		"gen_ai.usage.completion_tokens",
		"llm.token_count.completion",
		"output_tokens",       // Claude Code
		"output_token_count",  // Gemini CLI / Codex
		"agent.tokens.output", // Everstack agent runtime
	}
	totalTokensAttrs = []string{
		"llm.tokens.total",
		"gen_ai.usage.total_tokens",
		"llm.token_count.total",
		"total_tokens",
		"total_token_count",
	}
	// Cache token usage. Coding agents (Claude Code) report large
	// prompt-cache hits separately from input_tokens; without these the trace
	// would undercount the tokens actually processed.
	cacheReadTokensAttrs = []string{
		"llm.tokens.cache_read",
		"llm.tokens.cached",
		"gen_ai.usage.cache_read_input_tokens",
		"cache_read_tokens",
	}
	cacheWriteTokensAttrs = []string{
		"llm.tokens.cache_creation",
		"gen_ai.usage.cache_creation_input_tokens",
		"cache_creation_tokens",
	}
	inputAttrs = []string{
		"trace.input",
		"llm.request.messages",  // Everstack-native full message array
		"gen_ai.input.messages", // OTel GenAI semconv (structured messages)
		"gen_ai.prompt",         // OTel GenAI (legacy/string prompt)
		"input.value",           // OpenInference
	}
	outputAttrs = []string{
		"trace.output",
		"llm.response.choices",   // Everstack-native response choices
		"gen_ai.output.messages", // OTel GenAI semconv
		"gen_ai.completion",      // OTel GenAI (legacy/string completion)
		"output.value",           // OpenInference
	}
	costAttrs = []string{
		"llm.cost.total",
		"cost.estimated_usd",
		"cost_usd",          // Claude Code (the only coding agent that emits cost)
		"gen_ai.usage.cost", // forward-compat if the GenAI semconv adds a cost key
	}
	// Tool/function call name across coding-agent + GenAI conventions. Used by
	// the span-detail path to label tool spans uniformly.
	toolNameAttrs = []string{
		"gen_ai.tool.name", // OTel GenAI
		"tool.name",
		"tool_name",     // Claude Code / Codex
		"function_name", // Gemini CLI
	}
	// Session / conversation grouping across namespaces. OTel GenAI uses
	// gen_ai.conversation.id; OpenInference uses session.id. Without these, a
	// span ingested via a non-native SDK would not group into a session.
	sessionAttrs = []string{
		"trace.session_id",
		"gen_ai.conversation.id",
		"session.id",
		"session_id",
		// Agent runtime stamps agent.session.id on its spans; treat it as a
		// session source so agent runs (incl. historical, pre-trace.session_id)
		// group in the Sessions view.
		"agent.session.id",
	}
	userAttrs = []string{
		"trace.user_id",
		"user.id",
		"user_id",
	}
	// Span-level (generation) I/O across namespaces. Unlike inputAttrs/outputAttrs
	// these exclude the trace-level trace.input/output keys, so a non-root
	// generation span reads its own messages, not the trace payload.
	spanInputAttrs = []string{
		"llm.request.messages",  // Everstack-native
		"gen_ai.input.messages", // OTel GenAI
		"gen_ai.prompt",         // OTel GenAI (legacy/string)
		"input.value",           // OpenInference
	}
	spanOutputAttrs = []string{
		"llm.response.choices",   // Everstack-native
		"gen_ai.output.messages", // OTel GenAI
		"gen_ai.completion",      // OTel GenAI (legacy/string)
		"output.value",           // OpenInference
	}
)

// coalesceString returns a SQL fragment that evaluates to the first non-empty
// string attribute among the given keys, falling back to ”.
//
//	coalesceString("SpanAttributes", "llm.model", "gen_ai.response.model")
//	→ coalesce(nullIf(SpanAttributes['llm.model'], ''), nullIf(SpanAttributes['gen_ai.response.model'], ''), '')
func coalesceString(mapName string, attrs []string) string {
	parts := make([]string, 0, len(attrs)+1)
	for _, a := range attrs {
		parts = append(parts, fmt.Sprintf("nullIf(%s['%s'], '')", mapName, a))
	}
	parts = append(parts, "''")
	return "coalesce(" + strings.Join(parts, ", ") + ")"
}

// coalesceFloat returns a SQL fragment that evaluates to the first non-zero
// numeric attribute among the given keys, falling back to 0.
func coalesceFloat(mapName string, attrs []string) string {
	parts := make([]string, 0, len(attrs)+1)
	for _, a := range attrs {
		parts = append(parts, fmt.Sprintf("nullIf(toFloat64OrZero(%s['%s']), 0)", mapName, a))
	}
	parts = append(parts, "0")
	return "coalesce(" + strings.Join(parts, ", ") + ")"
}

// coalesceInt64 returns a SQL fragment that evaluates to the first non-zero
// integer attribute among the given keys, falling back to 0.
func coalesceInt64(mapName string, attrs []string) string {
	parts := make([]string, 0, len(attrs)+1)
	for _, a := range attrs {
		parts = append(parts, fmt.Sprintf("nullIf(toInt64OrZero(%s['%s']), 0)", mapName, a))
	}
	parts = append(parts, "0")
	return "coalesce(" + strings.Join(parts, ", ") + ")"
}

// safeAttrKey bounds a span-attribute key to characters that can appear in an
// OTel attribute name. Tenant-supplied semantic-mapping keys are inlined into
// the coalesce SQL, so anything that could escape a string literal is rejected.
var safeAttrKey = regexp.MustCompile(`^[a-zA-Z0-9_.:/\-]{1,128}$`)

// withExtra appends tenant-supplied extra keys to a default key list. Defaults
// keep priority (they come first), so a tenant mapping is a fallback for spans
// that do not carry one of our known keys. Unsafe keys are dropped defensively.
func withExtra(base, extra []string) []string {
	if len(extra) == 0 {
		return base
	}
	out := make([]string, 0, len(base)+len(extra))
	out = append(out, base...)
	for _, e := range extra {
		if safeAttrKey.MatchString(e) {
			out = append(out, e)
		}
	}
	return out
}

// The *SQL fragments accept optional tenant-supplied extra attribute keys so a
// tenant can alias its own attribute names into our typed fields (semantic
// mappings) without us editing this file. Existing callers pass none.

// modelSQL is the canonical fragment for a span's model name.
func modelSQL(extra ...string) string { return coalesceString("SpanAttributes", withExtra(modelAttrs, extra)) }

// providerSQL is the canonical fragment for a span's provider/system.
func providerSQL(extra ...string) string {
	return coalesceString("SpanAttributes", withExtra(providerAttrs, extra))
}

// costSQL is the canonical fragment for a span's total LLM cost in USD.
func costSQL(extra ...string) string { return coalesceFloat("SpanAttributes", withExtra(costAttrs, extra)) }

// inputTokensSQL / outputTokensSQL / totalTokensSQL for usage.
func inputTokensSQL(extra ...string) string {
	return coalesceInt64("SpanAttributes", withExtra(inputTokensAttrs, extra))
}
func outputTokensSQL(extra ...string) string {
	return coalesceInt64("SpanAttributes", withExtra(outputTokensAttrs, extra))
}
func cacheReadTokensSQL(extra ...string) string {
	return coalesceInt64("SpanAttributes", withExtra(cacheReadTokensAttrs, extra))
}
func cacheWriteTokensSQL(extra ...string) string {
	return coalesceInt64("SpanAttributes", withExtra(cacheWriteTokensAttrs, extra))
}

// totalTokensSQL prefers an explicit total key; when none is present (coding
// agents report input/output/cache separately and never a total) it falls back
// to the sum of the components so the trace still reports the tokens processed.
func totalTokensSQL(extra ...string) string {
	base := coalesceInt64("SpanAttributes", withExtra(totalTokensAttrs, extra))
	sum := fmt.Sprintf("(%s + %s + %s + %s)",
		inputTokensSQL(), outputTokensSQL(), cacheReadTokensSQL(), cacheWriteTokensSQL())
	return fmt.Sprintf("if(%s > 0, %s, %s)", base, base, sum)
}

// traceInputSQL / traceOutputSQL for the request/response payload aliases.
func traceInputSQL(extra ...string) string {
	return coalesceString("SpanAttributes", withExtra(inputAttrs, extra))
}
func traceOutputSQL(extra ...string) string {
	return coalesceString("SpanAttributes", withExtra(outputAttrs, extra))
}

// sessionSQL / userSQL are the canonical fragments for a span's session and
// user, coalesced across Everstack-native, OTel GenAI, and OpenInference keys so
// spans ingested via any SDK group correctly.
func sessionSQL(extra ...string) string {
	return coalesceString("SpanAttributes", withExtra(sessionAttrs, extra))
}
func userSQL(extra ...string) string { return coalesceString("SpanAttributes", withExtra(userAttrs, extra)) }

// AttrFromMap returns the first non-empty value among the given keys in a
// Go-side attribute map. Mirrors the SQL coalesceString helper for use in
// trace_transformer and similar.
func AttrFromMap(attrs map[string]string, keys ...string) string {
	for _, k := range keys {
		if v, ok := attrs[k]; ok && v != "" {
			return v
		}
	}
	return ""
}

// ModelFromAttrs returns the model name across all supported semconvs.
func ModelFromAttrs(attrs map[string]string) string {
	return AttrFromMap(attrs, modelAttrs...)
}

// ProviderFromAttrs returns the provider name across all supported semconvs,
// falling back to model-name inference when no provider attribute is present.
// Coding agents pointed at alternative model endpoints (e.g. Claude Code talking
// to GLM via Z.ai or Kimi via Moonshot over an Anthropic-compatible endpoint)
// often carry no provider attribute — only the model name reveals the provider.
func ProviderFromAttrs(attrs map[string]string) string {
	if p := AttrFromMap(attrs, providerAttrs...); p != "" {
		return p
	}
	return InferProviderFromModel(ModelFromAttrs(attrs))
}

// ToolNameFromAttrs returns a tool/function-call span's tool name across the
// coding-agent and GenAI conventions.
func ToolNameFromAttrs(attrs map[string]string) string {
	return AttrFromMap(attrs, toolNameAttrs...)
}

// InferProviderFromModel maps a model name to its provider when no provider
// attribute is available. Conservative prefix matching; returns "" when unknown
// so callers keep whatever provider attribute they already had.
func InferProviderFromModel(model string) string {
	m := strings.ToLower(strings.TrimSpace(model))
	switch {
	case m == "":
		return ""
	case strings.HasPrefix(m, "glm"):
		return "zhipu"
	case strings.HasPrefix(m, "kimi"), strings.HasPrefix(m, "moonshot"):
		return "moonshot"
	case strings.HasPrefix(m, "claude"):
		return "anthropic"
	case strings.HasPrefix(m, "gpt"), strings.HasPrefix(m, "o1"), strings.HasPrefix(m, "o3"), strings.HasPrefix(m, "o4"):
		return "openai"
	case strings.HasPrefix(m, "gemini"):
		return "google"
	case strings.HasPrefix(m, "deepseek"):
		return "deepseek"
	case strings.HasPrefix(m, "mistral"), strings.HasPrefix(m, "mixtral"), strings.HasPrefix(m, "magistral"), strings.HasPrefix(m, "codestral"):
		return "mistral"
	case strings.HasPrefix(m, "llama"):
		return "meta"
	case strings.HasPrefix(m, "grok"):
		return "xai"
	case strings.HasPrefix(m, "qwen"):
		return "alibaba"
	case strings.HasPrefix(m, "command"):
		return "cohere"
	}
	return ""
}

// SessionFromAttrs returns the session/conversation id across all supported
// semconvs (Everstack trace.session_id, OTel gen_ai.conversation.id,
// OpenInference session.id).
func SessionFromAttrs(attrs map[string]string) string {
	return AttrFromMap(attrs, sessionAttrs...)
}

// UserFromAttrs returns the end-user id across all supported semconvs.
func UserFromAttrs(attrs map[string]string) string {
	return AttrFromMap(attrs, userAttrs...)
}

// SpanInputFromAttrs returns a generation span's input messages across semconvs.
func SpanInputFromAttrs(attrs map[string]string) string {
	return AttrFromMap(attrs, spanInputAttrs...)
}

// SpanOutputFromAttrs returns a generation span's output across semconvs.
func SpanOutputFromAttrs(attrs map[string]string) string {
	return AttrFromMap(attrs, spanOutputAttrs...)
}

// splitMetadataPredicate parses a "key=value" string into key + value parts.
// Returns ok=false if the predicate is malformed or empty.
func splitMetadataPredicate(pred string) (key string, value string, ok bool) {
	for i := 0; i < len(pred); i++ {
		if pred[i] == '=' {
			k := pred[:i]
			v := pred[i+1:]
			if k == "" {
				return "", "", false
			}
			return k, v, true
		}
	}
	return "", "", false
}
