// Package issues implements Sentry-style error tracking: recurring failures in
// the trace store grouped into triageable issues. It derives issue groups by
// aggregating error spans in `otel_traces` at query time (no ingest changes),
// keying each group by a normalized error signature, and overlays a mutable
// triage state (resolved/ignored/assignee) kept in Postgres.
package issues

import (
	"regexp"
	"strings"
)

// ─── ClickHouse SQL building blocks ──────────────────────────────────
//
// The canonical signature is computed in ClickHouse so grouping, counts and
// first/last-seen happen server-side without scanning rows into Go. The Go
// mirror below (NormalizeSignature/Classify) exists for unit tests and any
// future host-side use; list and detail queries both compute the fingerprint
// in SQL, so they always agree with each other.

// chRawMessage is the error text a span recorded itself: the status message,
// falling back to the exception/error message attributes. Empty when the span
// failed without saying why.
const chRawMessage = `coalesce(nullIf(StatusMessage, ''), nullIf(SpanAttributes['exception.message'], ''), nullIf(SpanAttributes['error.message'], ''), '')`

// chErrorType and chHTTPStatus read the error class and HTTP status a span
// recorded, across the OTel attribute spellings we ingest.
const chErrorType = `coalesce(nullIf(SpanAttributes['error.type'], ''), nullIf(SpanAttributes['exception.type'], ''), '')`
const chHTTPStatus = `coalesce(nullIf(SpanAttributes['http.status_code'], ''), nullIf(SpanAttributes['http.response.status_code'], ''), '')`

// chFallbackSuffix describes how a message-less span failed:
// ": <error type>" or " failed", then " (HTTP <code>)" when known.
const chFallbackSuffix = `concat(` +
	`if(` + chErrorType + ` != '', concat(': ', ` + chErrorType + `), ' failed'), ` +
	`if(` + chHTTPStatus + ` != '', concat(' (HTTP ', ` + chHTTPStatus + `, ')'), ''))`

const chSpanNameOrSpan = `if(SpanName = '', 'span', SpanName)`

// chErrorMessage is the display text for an error span. A span that failed
// without any message is named after what failed instead of being lumped
// into one "unknown error" group: "<span>: <error type> (HTTP <code>)",
// "<span> failed (HTTP <code>)" or "<span> failed".
const chErrorMessage = `if(` + chRawMessage + ` != '', ` + chRawMessage + `, concat(` + chSpanNameOrSpan + `, ` + chFallbackSuffix + `))`

// chProvider / chModel resolve the LLM provider and model across the naming
// conventions we ingest (Everstack-native, OTel gen_ai, OpenInference, the
// gateway's provider spans). Same alias lists as the Traces list
// (internal/query/handlers/traces/semconv.go).
const chProvider = `coalesce(nullIf(SpanAttributes['llm.provider'], ''), nullIf(SpanAttributes['gen_ai.provider.name'], ''), nullIf(SpanAttributes['gen_ai.system'], ''), nullIf(SpanAttributes['provider'], ''), nullIf(SpanAttributes['model.provider'], ''), '')`
const chModel = `coalesce(nullIf(SpanAttributes['llm.model'], ''), nullIf(SpanAttributes['gen_ai.response.model'], ''), nullIf(SpanAttributes['gen_ai.request.model'], ''), nullIf(SpanAttributes['llm.model_name'], ''), nullIf(SpanAttributes['llm.request.model'], ''), nullIf(SpanAttributes['model'], ''), '')`

// Diagnosis-only facts. Keep these out of chSignature/chFingerprint: triage
// state is keyed by the existing grouping. Both UNION branches expose the same
// synthesized SpanAttributes map, so these expressions work for SDK errors too.
const chDiagnosisBodyType = `coalesce(nullIf(extract(` + chRawMessage + `, 'type=([^, )]+)'), ''), nullIf(extract(` + chRawMessage + `, '"type"[[:space:]]*:[[:space:]]*"([a-zA-Z0-9_]*_error|request_too_large)"'), ''), nullIf(extract(` + chRawMessage + `, '"status"[[:space:]]*:[[:space:]]*"([A-Z_]+)"'), ''), '')`

// Escape regex question marks for clickhouse-go's positional binder. Avoid
// brace quantifiers here: its native-parameter detector reads {…:…} in regexes.
var chDiagnosisReturned = `extract(` + chRawMessage + `, '` + strings.ReplaceAll(`(?i)^(?:LLM call failed: )?(?:(?:`+knownProviderPattern()+`) chat error: )?(?:`+knownProviderPattern()+`) returned ([0-9][0-9][0-9]):`, "?", `\?`) + `')`

var chDiagnosisStatus = `coalesce(nullIf(` + chDiagnosisReturned + `, ''), nullIf(extract(` + chRawMessage + `, '"code"[[:space:]]*:[[:space:]]*([0-9][0-9][0-9])'), ''), nullIf(multiIf(` +
	chDiagnosisBodyType + ` = 'rate_limit_error', '429', ` + chDiagnosisBodyType + ` = 'authentication_error', '401', ` +
	chDiagnosisBodyType + ` = 'permission_error', '403', ` + chDiagnosisBodyType + ` = 'not_found_error', '404', ` +
	chDiagnosisBodyType + ` = 'overloaded_error', '529', ` + chDiagnosisBodyType + ` = 'api_error', '500', ` +
	chDiagnosisBodyType + ` = 'invalid_request_error', '400', ` + chDiagnosisBodyType + ` = 'request_too_large', '413', ''), ''), ` + chHTTPStatus + `)`

const chDiagnosisErrorType = `coalesce(nullIf(extract(` + chRawMessage + `, 'code=([^, )]+)'), ''), nullIf(extract(` + chRawMessage + `, '"code"[[:space:]]*:[[:space:]]*"([^" ]+)"'), ''), nullIf(` + chDiagnosisBodyType + `, ''), ` + chErrorType + `)`

// chNormalize mirrors NormalizeSignature: strip uuids, hex, numbers, paths and
// quoted strings, collapse whitespace, lowercase. Order matters (uuid before
// hex before numbers). Uses RE2 (ClickHouse) syntax.
func chNormalize(expr string) string {
	return `lower(replaceRegexpAll(replaceRegexpAll(replaceRegexpAll(replaceRegexpAll(replaceRegexpAll(replaceRegexpAll(replaceRegexpAll(` +
		expr + `,
	'[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}', '<uuid>'),
	'0x[0-9a-fA-F]+', '<hex>'),
	'[0-9]+', '<n>'),
	'/[A-Za-z0-9_./-]+', '<path>'),
	'"[^"]*"', '"<str>"'),
	'\x27[^\x27]*\x27', '<str>'),
	'[[:space:]]+', ' '))`
}

// chSignature is what an issue groups by. A message is normalized as it
// always was, so fingerprints of spans with a message (and the triage state
// keyed by them) never change. For a message-less span only the span name is
// normalized; the error type and HTTP status stay verbatim, because their
// digits are the point: a 429 and a 503 are different failures.
var chSignature = `if(` + chRawMessage + ` != '', ` + chNormalize(chRawMessage) + `, ` +
	`concat(` + chNormalize(chSpanNameOrSpan) + `, lower(` + chFallbackSuffix + `)))`

// chFingerprint is the stable cluster key: a hash of the signature.
var chFingerprint = `lower(hex(cityHash64(` + chSignature + `)))`

// chCategory is an LLM-aware classification of the failure, as a lowercase
// string matching the IssueCategory enum suffixes.
//
// The error type and HTTP status are read alongside the message, so a span
// whose title is the fallback ("provider.openai.chat: upstream_5xx") is
// classified as well as one with a message.
var chCategory = `multiIf(` +
	`positionCaseInsensitive(` + chErrorMessage + `, 'rate limit') > 0 OR positionCaseInsensitive(` + chErrorMessage + `, 'rate_limit') > 0 OR positionCaseInsensitive(` + chErrorMessage + `, '429') > 0 OR ` + chHTTPStatus + ` = '429' OR SpanAttributes['error.type'] = 'rate_limit', 'rate_limit', ` +
	`positionCaseInsensitive(` + chErrorMessage + `, 'context length') > 0 OR positionCaseInsensitive(` + chErrorMessage + `, 'context_length') > 0 OR positionCaseInsensitive(` + chErrorMessage + `, 'maximum context') > 0, 'context_length', ` +
	`positionCaseInsensitive(` + chErrorMessage + `, 'guardrail') > 0 OR positionCaseInsensitive(` + chErrorMessage + `, 'content filter') > 0 OR positionCaseInsensitive(` + chErrorMessage + `, 'moderation') > 0, 'guardrail_block', ` +
	`positionCaseInsensitive(` + chErrorMessage + `, 'timeout') > 0 OR positionCaseInsensitive(` + chErrorMessage + `, 'timed out') > 0 OR positionCaseInsensitive(` + chErrorMessage + `, 'deadline') > 0 OR ` + chHTTPStatus + ` IN ('408', '504'), 'timeout', ` +
	`positionCaseInsensitive(` + chErrorMessage + `, 'unauthorized') > 0 OR positionCaseInsensitive(` + chErrorMessage + `, '401') > 0 OR positionCaseInsensitive(` + chErrorMessage + `, '403') > 0 OR positionCaseInsensitive(` + chErrorMessage + `, 'api key') > 0 OR positionCaseInsensitive(` + chErrorMessage + `, 'api-key') > 0 OR positionCaseInsensitive(` + chErrorMessage + `, 'authentication') > 0 OR positionCaseInsensitive(` + chErrorMessage + `, 'invalid key') > 0 OR positionCaseInsensitive(` + chErrorMessage + `, 'auth_error') > 0 OR ` + chHTTPStatus + ` IN ('401', '403'), 'auth', ` +
	`positionCaseInsensitive(` + chErrorMessage + `, 'tool') > 0, 'tool_error', ` +
	`positionCaseInsensitive(` + chErrorMessage + `, 'parse') > 0 OR positionCaseInsensitive(` + chErrorMessage + `, 'json') > 0 OR positionCaseInsensitive(` + chErrorMessage + `, 'unmarshal') > 0, 'parse_error', ` +
	`positionCaseInsensitive(` + chErrorMessage + `, '500') > 0 OR positionCaseInsensitive(` + chErrorMessage + `, '502') > 0 OR positionCaseInsensitive(` + chErrorMessage + `, '503') > 0 OR positionCaseInsensitive(` + chErrorMessage + `, 'internal server') > 0 OR positionCaseInsensitive(` + chErrorMessage + `, 'overloaded') > 0 OR positionCaseInsensitive(` + chErrorMessage + `, '5xx') > 0 OR (startsWith(` + chHTTPStatus + `, '5') AND (SpanName LIKE 'provider.%' OR ` + chProvider + ` != '')), 'provider_5xx', ` +
	`'other')`

// ─── Go mirror (for tests + host-side use) ───────────────────────────

var (
	reUUID  = regexp.MustCompile(`[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`)
	reHex   = regexp.MustCompile(`0x[0-9a-fA-F]+`)
	reNum   = regexp.MustCompile(`[0-9]+`)
	rePath  = regexp.MustCompile(`/[A-Za-z0-9_./-]+`)
	reDQ    = regexp.MustCompile(`"[^"]*"`)
	reSQ    = regexp.MustCompile(`'[^']*'`)
	reSpace = regexp.MustCompile(`\s+`)
)

// NormalizeSignature reduces an error message to a stable fingerprint that
// ignores volatile bits. Mirrors the ClickHouse chSignature expression and the
// frontend's normalizeErrorSignature.
func NormalizeSignature(msg string) string {
	s := msg
	s = reUUID.ReplaceAllString(s, "<uuid>")
	s = reHex.ReplaceAllString(s, "<hex>")
	s = reNum.ReplaceAllString(s, "<n>")
	s = rePath.ReplaceAllString(s, "<path>")
	s = reDQ.ReplaceAllString(s, `"<str>"`)
	s = reSQ.ReplaceAllString(s, "<str>")
	s = reSpace.ReplaceAllString(s, " ")
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

// Classify returns the LLM-aware category for an error message, mirroring the
// chCategory SQL. Returned values match the IssueCategory enum suffixes.
func Classify(msg string) string {
	m := strings.ToLower(msg)
	contains := func(needle string) bool { return strings.Contains(m, needle) }
	switch {
	case contains("rate limit") || contains("rate_limit") || contains("429"):
		return "rate_limit"
	case contains("context length") || contains("context_length") || contains("maximum context"):
		return "context_length"
	case contains("guardrail") || contains("content filter") || contains("moderation"):
		return "guardrail_block"
	case contains("timeout") || contains("timed out") || contains("deadline"):
		return "timeout"
	case contains("unauthorized") || contains("401") || contains("403") || contains("api key") ||
		contains("api-key") || contains("authentication") || contains("invalid key") || contains("auth_error"):
		return "auth"
	case contains("tool"):
		return "tool_error"
	case contains("parse") || contains("json") || contains("unmarshal"):
		return "parse_error"
	case contains("500") || contains("502") || contains("503") || contains("internal server") || contains("overloaded") || contains("5xx"):
		return "provider_5xx"
	default:
		return "other"
	}
}

// tenantBridgeFilter scopes a query against otel_traces to a tenant. It mirrors
// the helper in internal/query/handlers/traces/tenant_filter.go: match the
// per-span tenant attribute, falling back to the resource attribute only when
// the span has no per-span tenant (the empty-string guard prevents cross-tenant
// leaks in shared gateway mode).
//
// An empty tenant matches nothing: spans without any tenant attribute must
// never be readable through a missing tenant.
func tenantBridgeFilter(tenantID string) (string, []interface{}) {
	if tenantID == "" {
		return "0", nil
	}
	return "(SpanAttributes['tenant.id'] = ? OR (SpanAttributes['tenant.id'] = '' AND ResourceAttributes['tenant.id'] = ?))",
		[]interface{}{tenantID, tenantID}
}
