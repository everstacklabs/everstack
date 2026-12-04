package issues

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/everstacklabs/everstack/internal/services/catalog"
)

// ModelCatalog uses the variant-aware resolver, never an exact-name lookup.
// *catalog.Cache implements it and its ResolveModel method is nil-safe.
type ModelCatalog interface {
	ResolveModel(provider, model string) (*catalog.ModelDefinition, bool)
}

type DiagnosisAction struct {
	Kind, Label string
	Params      map[string]string
}
type Diagnosis struct {
	Rule, Source, Headline, WhatHappened, LikelyCause, CauseNote, Fix string
	Actions                                                           []DiagnosisAction
	Model                                                             string
}

// DiagnoseInput holds facts from ONE latest event; uniqueness covers the whole
// current-window group. Key/agent identity is supplied only on the detail.
type DiagnoseInput struct {
	Message, Provider, Model, SpanName, HTTPStatus, ErrorType string
	Retryable                                                 bool
	UniqueStatuses, UniqueErrorTypes, UniqueMessages          uint64
	KeyName, AgentID, AgentName                               string
}

func cleanDiagnosisValue(s string) string { return strings.TrimSpace(strings.ReplaceAll(s, "`", "")) }
func codeValue(s string) string           { return "`" + cleanDiagnosisValue(s) + "`" }

var providerNames = map[string]string{
	"openai": "OpenAI", "anthropic": "Anthropic", "google": "Google", "gemini": "Google", "mistral": "Mistral", "groq": "Groq", "xai": "xAI", "deepseek": "DeepSeek", "cohere": "Cohere", "azure": "Azure OpenAI", "azure-openai": "Azure OpenAI", "bedrock": "Amazon Bedrock", "aws-bedrock": "Amazon Bedrock",
}

// These catalog directories describe the provider's own models at its own API:
// openai, anthropic, google, mistral, cohere, deepseek, xai, qwen, moonshot,
// minimax, meta, perplexity, voyage, zai, tencent, typesafe. Resellers, local
// engines, Azure, Bedrock, Vertex, and compatible endpoints serving others'
// models are excluded.
var firstPartyCatalog = map[string]bool{
	"openai": true, "anthropic": true, "google": true, "mistral": true, "cohere": true, "deepseek": true, "xai": true, "qwen": true, "moonshot": true, "minimax": true, "meta": true, "perplexity": true, "voyage": true, "zai": true, "tencent": true, "typesafe": true,
}

var (
	timeoutAfter     = regexp.MustCompile(`(?i)(?:timed out|timeout) after ([0-9]+(?:\.[0-9]+)?)s\b`)
	toolTimeout      = regexp.MustCompile(`(?i)\btool ['\x60"]([^'\x60"]+)['\x60"] timed out after ([0-9]+(?:\.[0-9]+)?)s\b`)
	openAIContext    = regexp.MustCompile(`(?i)maximum context length is ([0-9,]+) tokens.*?(?:requested|resulted in) ([0-9,]+) tokens`)
	anthropicContext = regexp.MustCompile(`(?i)prompt is too long:\s*([0-9,]+) tokens\s*>\s*([0-9,]+)`)
	contextCounts    = regexp.MustCompile(`(?i)([0-9,]+)\s*(?:input )?tokens.*?(?:maximum|limit)\D+([0-9,]+)`)
	missingKey       = regexp.MustCompile(`^([a-zA-Z][a-zA-Z0-9_-]*) api key not provided$`)
	trialRate        = regexp.MustCompile(`^Free requests are limited to one every few seconds\. Try again in [0-9]+ seconds\.$`)
	trialModel       = regexp.MustCompile(`^Free requests cover chat with .+ only\. Add your own key to use tools or other models\.$`)
	trialSize        = regexp.MustCompile(`^Free requests accept up to [0-9]+ bytes of text per request\. Add your own key to send longer prompts\.$`)
	spendCredit      = regexp.MustCompile(`^Your organization has reached its (daily|monthly) spend limit of \$[0-9]+\.[0-9]{2}\. Requests that use Everstack credit resume when the limit resets at 00:00 UTC on [0-9]{1,2} [A-Za-z]+ [0-9]{4}\. To change the limit, contact support@everstack\.ai\.$`)
	spendInference   = regexp.MustCompile(`^(Your organization|This API key) has reached its (daily|monthly) inference spend limit of \$[0-9]+\.[0-9]{2}\. New inference requests resume at [0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z, or when an owner or admin raises the limit\.$`)
)

// toolTimeoutFacts accepts a named runtime/tool span as evidence even when
// its message is just a deadline. A duration is never inferred from the span.
func toolTimeoutFacts(in DiagnoseInput) (tool, seconds string, ok bool) {
	if m := toolTimeout.FindStringSubmatch(in.Message); m != nil {
		return cleanDiagnosisValue(m[1]), m[2], true
	}
	name := in.SpanName
	for _, prefix := range []string{"agent.tool.", "tool."} {
		if strings.HasPrefix(name, prefix) {
			tool = cleanDiagnosisValue(strings.TrimPrefix(name, prefix))
			msg := strings.ToLower(in.Message)
			if tool != "" && (strings.Contains(msg, "timeout") || strings.Contains(msg, "timed out") || strings.Contains(msg, "deadline")) {
				if m := timeoutAfter.FindStringSubmatch(in.Message); m != nil {
					return tool, m[1], true
				}
				return tool, "", true
			}
		}
	}
	return "", "", false
}

func providerDisplay(p string) string {
	if v := providerNames[p]; v != "" {
		return v
	}
	return p
}
func action(kind, label string, params map[string]string) DiagnosisAction {
	return DiagnosisAction{kind, label, params}
}
func externalAction(provider, page string) []DiagnosisAction {
	urls := map[string]string{
		"openai/limits":     "https://platform.openai.com/settings/organization/limits",
		"openai/billing":    "https://platform.openai.com/settings/organization/billing/overview",
		"anthropic/limits":  "https://console.anthropic.com/settings/limits",
		"anthropic/billing": "https://console.anthropic.com/settings/billing",
	}
	if url := urls[provider+"/"+page]; url != "" {
		return []DiagnosisAction{action("external", providerDisplay(provider)+" "+page, map[string]string{"url": url})}
	}
	return nil
}
func agentAction(in DiagnoseInput) []DiagnosisAction {
	if in.AgentID == "" {
		return nil
	}
	params := map[string]string{"agent_id": in.AgentID}
	if in.AgentName != "" {
		params["agent_name"] = in.AgentName
	}
	return []DiagnosisAction{action("change_agent_model", "Change agent model", params)}
}

// Diagnose applies the reviewed rules in table order, and never infers a
// provider from a category, status substring, or a provider attribute alone.
func Diagnose(in DiagnoseInput, cat ModelCatalog) *Diagnosis {
	if in.UniqueStatuses > 1 || in.UniqueErrorTypes > 1 {
		return nil
	}
	parsed := ParseProviderError(in.Message)
	provider := in.Provider
	if parsed.Provider != "" {
		provider = parsed.Provider
	}
	provider = strings.ToLower(cleanDiagnosisValue(provider))
	if provider == "gemini" {
		provider = "google"
	}
	span := strings.ToLower(in.SpanName)
	evidence := parsed.Provider != "" || (strings.HasPrefix(span, "provider.") && len(strings.Split(span, ".")) >= 3)
	if provider == "" && strings.HasPrefix(span, "provider.") {
		provider = strings.Split(strings.TrimPrefix(span, "provider."), ".")[0]
	}
	p := providerDisplay(provider)
	model := cleanDiagnosisValue(in.Model)
	if parsed.Model != "" {
		model = cleanDiagnosisValue(parsed.Model)
	}
	in.KeyName = cleanDiagnosisValue(in.KeyName)
	in.AgentID = cleanDiagnosisValue(in.AgentID)
	in.AgentName = cleanDiagnosisValue(in.AgentName)
	if in.AgentID == "" {
		in.AgentName = ""
	}
	status := parsed.Status
	if status == 0 {
		status, _ = strconv.Atoi(in.HTTPStatus)
	}
	typ := parsed.Type
	if typ == "" {
		typ = in.ErrorType
	}
	typ = strings.ToLower(cleanDiagnosisValue(typ))
	code := cleanDiagnosisValue(parsed.Code)
	msg := strings.ToLower(parsed.Message)
	d := &Diagnosis{Source: "RULE"}
	caller := "the caller"
	if in.AgentID != "" && in.AgentName != "" {
		caller = codeValue(in.AgentName)
	}
	mClause := ""
	if model != "" {
		mClause = " on " + codeValue(model)
	}
	fallback := []DiagnosisAction{action("gateway_fallback", "Add a fallback", nil)}
	serverCause := "A problem on " + p + "'s side, not in your request."
	serverFix := "Add a fallback to another provider in Gateway so calls keep working while it recovers."
	ownMessage := strings.TrimPrefix(in.Message, "LLM call failed: ")
	// SpendLimitError is a Connect ResourceExhausted error even though its
	// REST status is 402. Tracing records the Connect code prefix as well.
	ownMessage = strings.TrimPrefix(ownMessage, "resource_exhausted: ")
	ownLimit, ownFix := everstackLimit(ownMessage)
	if evidence && provider != "" && ownLimit == "" && !missingKey.MatchString(ownMessage) {
		switch {
		case code == "model_not_found" || (in.UniqueMessages == 1 && strings.Contains(msg, "model") && (typ == "not_found_error" || code == "not_found_error" || strings.Contains(msg, "does not exist"))):
			d.Rule = "provider.model_not_found"
			d.Headline = p + " rejected the model"
			if model != "" {
				d.Headline += " " + codeValue(model)
			}
			d.WhatHappened = p + " refused the call"
			if code != "" {
				d.WhatHappened += " with " + codeValue(code)
			} else if typ != "" {
				d.WhatHappened += " with " + codeValue(typ)
			}
			if model != "" {
				d.WhatHappened += " when " + caller + " asked for " + codeValue(model)
			}
			d.WhatHappened += "."
			if cache, ok := cat.(*catalog.Cache); ok && cache == nil {
				cat = nil
			}
			if cat != nil && firstPartyCatalog[provider] && model != "" {
				if _, known := resolveIssueModel(cat, provider, model); known {
					d.LikelyCause = "Your " + p + " key most likely has no access to " + codeValue(model) + ": it's a real " + p + " model, so the name isn't the problem."
					if in.KeyName != "" {
						d.LikelyCause = "The key " + codeValue(in.KeyName) + " most likely has no access to " + codeValue(model) + ": it's a real " + p + " model, so the name isn't the problem."
					}
					if provider == "openai" && d.LikelyCause != "" {
						d.CauseNote = "OpenAI uses this one error for both cases."
					}
				} else {
					d.LikelyCause = codeValue(model) + " isn't in Everstack's model catalog, so the name may be misspelled or the model retired."
				}
			}
			access := "Give the key access"
			if model != "" {
				access += " to " + codeValue(model)
			}
			d.Fix = access + " in your " + p + " account, or switch " + caller + " to a model the key can use."
			d.Actions = append(agentAction(in), externalAction(provider, "limits")...)
		case status == 429 && (code == "insufficient_quota" || typ == "insufficient_quota" || (in.UniqueMessages == 1 && quotaBilling(msg))):
			d.Rule = "provider.quota"
			d.Headline = p + " account is out of quota"
			d.LikelyCause = "The " + p + " account behind this key has used its quota or has no billing set up."
			if in.KeyName != "" {
				d.LikelyCause = "The account behind " + codeValue(in.KeyName) + " has used its quota or has no billing set up."
			}
			d.Fix = "Add credit or raise the spend limit in " + p + "'s billing settings."
			d.Actions = externalAction(provider, "billing")
		case status == 429:
			d.Rule = "provider.rate_limit"
			limit := ""
			if strings.Contains(msg, "tokens per min") || strings.Contains(msg, "tokens-per-minute") || strings.Contains(msg, "tpm") {
				limit = "tokens-per-minute "
			} else if strings.Contains(msg, "requests per min") || strings.Contains(msg, "requests-per-minute") || strings.Contains(msg, "rpm") {
				limit = "requests-per-minute "
			}
			d.Headline = "Hitting " + p + "'s " + limit + "rate limit" + mClause
			d.LikelyCause = "More traffic on this " + p + " key than its limit allows."
			if in.KeyName != "" {
				d.LikelyCause = "More traffic on " + codeValue(in.KeyName) + " than its limit allows."
			}
			if in.Retryable {
				d.CauseNote = "These are safe to retry, so some users may only see a slower reply."
			}
			d.Fix = "Add a fallback model on another key or provider in Gateway, or ask " + p + " for a higher limit."
			d.Actions = append(fallback, externalAction(provider, "limits")...)
		case status == 529 || typ == "overloaded_error":
			d.Rule = "provider.overloaded"
			d.Headline = p + " is overloaded"
			d.LikelyCause = serverCause
			d.Fix = serverFix
			d.Actions = fallback
		case status == 500 || status == 502 || status == 503:
			d.Rule = "provider.server_error"
			d.Headline = p + " is returning server errors (" + codeValue(strconv.Itoa(status)) + ")"
			d.LikelyCause = serverCause
			d.Fix = serverFix
			d.Actions = fallback
		case in.UniqueMessages == 1 && providerTimeout(status, typ, strings.ToLower(code), msg):
			d.Rule = "provider.timeout"
			d.Headline = "Calls to " + p + " are timing out"
			d.WhatHappened = "Calls to " + p + " ran past the time limit."
			d.LikelyCause = p + " is slow to answer, or the request is very large."
			d.Fix = "Add a fallback in Gateway, or raise the timeout for slow models."
			d.Actions = fallback
		case in.UniqueMessages == 1 && (code == "context_length_exceeded" || typ == "context_length_exceeded" || strings.Contains(msg, "maximum context length") || strings.Contains(msg, "prompt is too long")):
			d.Rule = "provider.context_length"
			d.Headline = "Prompts are too long"
			if model != "" {
				d.Headline += " for " + codeValue(model)
			}
			n, max := "", ""
			if m := openAIContext.FindStringSubmatch(parsed.Message); m != nil {
				max, n = m[1], m[2]
			} else if m := anthropicContext.FindStringSubmatch(parsed.Message); m != nil {
				n, max = m[1], m[2]
			} else if m := contextCounts.FindStringSubmatch(parsed.Message); m != nil {
				n, max = m[1], m[2]
			}
			if n != "" {
				d.Headline += " (" + n + " of " + max + " tokens)"
			}
			d.LikelyCause = "Conversation history or tool output grew past the model's context window."
			d.Fix = "Trim history or large tool results, or switch to a model with a larger context window."
			d.Actions = agentAction(in)
		case status == 401 || invalidKey(typ) || invalidKey(strings.ToLower(code)):
			d.Rule = "provider.auth"
			d.Headline = p + " rejected "
			if in.KeyName != "" {
				d.Headline += "the API key " + codeValue(in.KeyName)
			} else {
				d.Headline += "an API key"
			}
			d.LikelyCause = "The key was revoked, rotated or mistyped."
			d.Fix = "Update the key in your " + p + " connection."
			d.Actions = []DiagnosisAction{action("provider_keys", "Update provider key", map[string]string{"provider": provider})}
		}
	}
	// Adapter configuration errors and Everstack's exact refusal templates do
	// not need provider evidence. Remove only the known runtime wrapper.
	if d.Rule == "" && in.UniqueMessages == 1 {
		if m := missingKey.FindStringSubmatch(ownMessage); m != nil {
			provider = cleanDiagnosisValue(m[1])
			p = providerDisplay(provider)
			d.Rule = "credentials.missing"
			d.Headline = "No " + p + " key is set up"
			d.Fix = "Add a " + p + " key in your provider connections."
			d.Actions = []DiagnosisAction{action("provider_keys", "Add provider key", map[string]string{"provider": provider})}
		} else if ownLimit != "" {
			d.Rule = "everstack.limit"
			d.Headline = "Everstack's " + ownLimit + " stopped the call"
			d.Fix = ownFix
		} else if toolName, seconds, ok := toolTimeoutFacts(in); ok {
			tool := codeValue(toolName)
			d.Rule = "tool.timeout"
			d.Headline = tool + " timed out"
			if seconds != "" {
				d.Headline += " after " + seconds + "s"
			}
			d.LikelyCause = "The service behind " + tool + " is slow or unreachable."
			d.Fix = "Check the service behind " + tool + ", or raise its timeout."
		}
	}
	if d.Rule == "" {
		return nil
	}
	if d.WhatHappened == "" {
		if strings.HasPrefix(d.Rule, "provider.") {
			d.WhatHappened = p + " refused the call"
			if code != "" {
				d.WhatHappened += " with " + codeValue(code)
			} else if typ != "" {
				d.WhatHappened += " with " + codeValue(typ)
			}
			if status != 0 {
				d.WhatHappened += fmt.Sprintf(" (HTTP %d)", status)
			}
			d.WhatHappened += "."
		} else {
			d.WhatHappened = d.Headline + "."
		}
	}
	return d
}

func everstackLimit(msg string) (string, string) {
	if spendCredit.MatchString(msg) {
		return "spend limit", "Contact support@everstack.ai to raise the spend limit."
	}
	if spendInference.MatchString(msg) {
		return "spend limit", "Ask an owner or admin to raise the inference spend limit."
	}
	switch msg {
	case "You have used all your free requests. Add your own OpenAI or Anthropic key to keep going.",
		"Your free requests have expired. Add your own OpenAI or Anthropic key to keep going.",
		"Free requests are paused until 00:00 UTC. Add your own OpenAI or Anthropic key to keep going now.",
		"Free requests are paused. Add your own OpenAI or Anthropic key to keep going now.",
		"Free requests are text only. Add your own key to send images or files.",
		"Free requests are not available for this organization. Add your own OpenAI or Anthropic key to keep going.":
		return "trial limit", "Add your own OpenAI or Anthropic key to keep going."
	}
	if trialRate.MatchString(msg) {
		return "trial limit", "Wait a few seconds and try again, or add your own OpenAI or Anthropic key."
	}
	if trialModel.MatchString(msg) || trialSize.MatchString(msg) {
		return "trial limit", "Add your own OpenAI or Anthropic key to keep going."
	}
	return "", ""
}

// The shared catalog resolver permits arbitrary suffixes for other callers.
// Issues may call a model real only on an exact/variant or date snapshot match.
var issueSnapshot = regexp.MustCompile(`^-(?:[0-9]{4}-[0-9]{2}-[0-9]{2}|[0-9]{8})$`)

func resolveIssueModel(cat ModelCatalog, provider, model string) (*catalog.ModelDefinition, bool) {
	if cat == nil {
		return nil, false
	}
	def, ok := cat.ResolveModel(provider, model)
	if !ok || def == nil {
		return nil, false
	}
	base := strings.ToLower(catalog.StripModelVariant(strings.TrimSpace(model)))
	name := strings.ToLower(def.Name)
	return def, base == name || (name != "" && strings.HasPrefix(base, name) && issueSnapshot.MatchString(base[len(name):]))
}

func invalidKey(value string) bool {
	return value == "invalid_api_key" || value == "authentication_error" || value == "unauthenticated"
}

func providerTimeout(status int, typ, code, msg string) bool {
	invalid := func(v string) bool {
		return v == "invalid_request_error" || v == "unsupported_parameter" || v == "invalid_parameter"
	}
	if status == 400 || invalid(typ) || invalid(code) {
		return false
	}
	return status == 408 || status == 504 || strings.Contains(msg, "context deadline exceeded") || strings.Contains(msg, "timed out") || timeoutFailure.MatchString(msg)
}

var timeoutFailure = regexp.MustCompile(`(?i)(?:^timeout[.!:]?$|\btimeout (?:exceeded|expired|after|occurred|awaiting|reached)|\b(?:request|connection|read|connect|upstream|handshake|i/o) timeout\b)`)

func quotaBilling(msg string) bool {
	for _, period := range []string{"perminute", "per minute", "perday", "per day", "retry in", "retrydelay"} {
		if strings.Contains(msg, period) {
			return false
		}
	}
	return strings.Contains(msg, "quota") && (strings.Contains(msg, "billing") || strings.Contains(msg, "credit") || strings.Contains(msg, "plan"))
}
