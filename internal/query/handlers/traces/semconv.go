package traces

import (
	"fmt"
	"strings"
)

// Multi-namespace attribute aliases.
//
// We accept three semantic-convention namespaces simultaneously:
//
//  - Everstack-native (`llm.*`, `trace.*`) — what our own SDKs and agents emit.
//  - OTel GenAI (`gen_ai.*`) — the official OpenTelemetry semantic-convention.
//  - OpenInference (also under `llm.*`, but with different field names) —
//    the de-facto convention used by LangChain, LlamaIndex, Instructor, etc.
//
// At read-time we coalesce across all of them so a span that arrived via any
// supported SDK lands in the same columns. New attributes get added in one
// place here, not scattered through the handlers.
var (
	modelAttrs = []string{
		"llm.model",
		"gen_ai.response.model",
		"gen_ai.request.model",
		"llm.model_name",
		"llm.request.model",
	}
	providerAttrs = []string{
		"llm.provider",
		"gen_ai.system",
		"provider",
	}
	inputTokensAttrs = []string{
		"llm.tokens.input",
		"gen_ai.usage.input_tokens",
		"gen_ai.usage.prompt_tokens",
		"llm.token_count.prompt",
	}
	outputTokensAttrs = []string{
		"llm.tokens.output",
		"gen_ai.usage.output_tokens",
		"gen_ai.usage.completion_tokens",
		"llm.token_count.completion",
	}
	totalTokensAttrs = []string{
		"llm.tokens.total",
		"gen_ai.usage.total_tokens",
		"llm.token_count.total",
	}
	inputAttrs = []string{
		"trace.input",
		"llm.request.messages",   // Everstack-native full message array
		"gen_ai.input.messages",  // OTel GenAI semconv (structured messages)
		"gen_ai.prompt",          // OTel GenAI (legacy/string prompt)
		"input.value",            // OpenInference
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
	}
)

// coalesceString returns a SQL fragment that evaluates to the first non-empty
// string attribute among the given keys, falling back to ''.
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

// modelSQL is the canonical fragment for a span's model name.
func modelSQL() string { return coalesceString("SpanAttributes", modelAttrs) }

// providerSQL is the canonical fragment for a span's provider/system.
func providerSQL() string { return coalesceString("SpanAttributes", providerAttrs) }

// costSQL is the canonical fragment for a span's total LLM cost in USD.
func costSQL() string { return coalesceFloat("SpanAttributes", costAttrs) }

// inputTokensSQL / outputTokensSQL / totalTokensSQL for usage.
func inputTokensSQL() string  { return coalesceInt64("SpanAttributes", inputTokensAttrs) }
func outputTokensSQL() string { return coalesceInt64("SpanAttributes", outputTokensAttrs) }
func totalTokensSQL() string  { return coalesceInt64("SpanAttributes", totalTokensAttrs) }

// traceInputSQL / traceOutputSQL for the request/response payload aliases.
func traceInputSQL() string  { return coalesceString("SpanAttributes", inputAttrs) }
func traceOutputSQL() string { return coalesceString("SpanAttributes", outputAttrs) }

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

// ProviderFromAttrs returns the provider name across all supported semconvs.
func ProviderFromAttrs(attrs map[string]string) string {
	return AttrFromMap(attrs, providerAttrs...)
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
