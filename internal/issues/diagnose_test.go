package issues

import (
	"strings"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/billingmeter"
	"github.com/everstacklabs/everstack/internal/services/catalog"
)

type fakeModelCatalog map[string]bool

func (f fakeModelCatalog) ResolveModel(p, m string) (*catalog.ModelDefinition, bool) {
	return &catalog.ModelDefinition{Name: m}, f[p+"/"+m]
}

func TestDiagnose(t *testing.T) {
	known := fakeModelCatalog{"openai/gpt-5.2-codex": true}
	type test struct {
		name                        string
		in                          DiagnoseInput
		cat                         ModelCatalog
		rule, headline, cause, note string
	}
	cases := []test{
		{name: "founder list", in: DiagnoseInput{UniqueMessages: 1, Message: founderMessage, SpanName: "agent.session"}, cat: known, rule: "provider.model_not_found", headline: "OpenAI rejected the model `gpt-5.2-codex`", cause: "Your OpenAI key most likely has no access to `gpt-5.2-codex`: it's a real OpenAI model, so the name isn't the problem.", note: "OpenAI uses this one error for both cases."},
		{name: "founder detail", in: DiagnoseInput{UniqueMessages: 1, Message: founderMessage, SpanName: "agent.session", KeyName: "openai-default", AgentID: "agent-1", AgentName: "Support"}, cat: known, rule: "provider.model_not_found", headline: "OpenAI rejected the model `gpt-5.2-codex`", cause: "The key `openai-default` most likely has no access to `gpt-5.2-codex`: it's a real OpenAI model, so the name isn't the problem.", note: "OpenAI uses this one error for both cases."},
		{name: "unknown model", in: DiagnoseInput{UniqueMessages: 1, Message: founderMessage}, cat: fakeModelCatalog{}, rule: "provider.model_not_found", headline: "OpenAI rejected the model `gpt-5.2-codex`", cause: "`gpt-5.2-codex` isn't in Everstack's model catalog, so the name may be misspelled or the model retired."},
		{name: "no catalog", in: DiagnoseInput{UniqueMessages: 1, Message: founderMessage}, rule: "provider.model_not_found", headline: "OpenAI rejected the model `gpt-5.2-codex`"},
		{name: "typed nil catalog", in: DiagnoseInput{UniqueMessages: 1, Message: founderMessage}, cat: (*catalog.Cache)(nil), rule: "provider.model_not_found", headline: "OpenAI rejected the model `gpt-5.2-codex`"},
		{name: "reseller", in: DiagnoseInput{UniqueMessages: 1, Message: strings.ReplaceAll(founderMessage, "openai returned", "groq returned"), KeyName: "groq-default"}, cat: known, rule: "provider.model_not_found", headline: "Groq rejected the model `gpt-5.2-codex`"},
		{name: "tokens per minute retryable", in: DiagnoseInput{UniqueMessages: 1, Message: "openai returned 429: Rate limit reached on tokens per min (TPM)", Model: "gpt-5", KeyName: "main", Retryable: true}, rule: "provider.rate_limit", headline: "Hitting OpenAI's tokens-per-minute rate limit on `gpt-5`", cause: "More traffic on `main` than its limit allows.", note: "These are safe to retry, so some users may only see a slower reply."},
		{name: "tokens per minute not retryable", in: DiagnoseInput{UniqueMessages: 1, Message: "openai returned 429: Rate limit reached on tokens-per-minute", Model: "gpt-5", KeyName: "main"}, rule: "provider.rate_limit", headline: "Hitting OpenAI's tokens-per-minute rate limit on `gpt-5`", cause: "More traffic on `main` than its limit allows."},
		{name: "requests per minute", in: DiagnoseInput{UniqueMessages: 1, Message: "openai returned 429: requests per minute limit"}, rule: "provider.rate_limit", headline: "Hitting OpenAI's requests-per-minute rate limit", cause: "More traffic on this OpenAI key than its limit allows."},
		{name: "quota", in: DiagnoseInput{UniqueMessages: 1, Message: "openai returned 429: You exceeded your current quota, please check your plan and billing details. (type=insufficient_quota, code=insufficient_quota)", KeyName: "main"}, rule: "provider.quota", headline: "OpenAI account is out of quota", cause: "The account behind `main` has used its quota or has no billing set up."},
		{name: "overloaded", in: DiagnoseInput{UniqueMessages: 1, Message: `anthropic chat error: {"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`, HTTPStatus: "529"}, rule: "provider.overloaded", headline: "Anthropic is overloaded", cause: "A problem on Anthropic's side, not in your request."},
		{name: "anthropic auth", in: DiagnoseInput{UniqueMessages: 1, Message: `anthropic chat error: {"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`, HTTPStatus: "401"}, rule: "provider.auth", headline: "Anthropic rejected an API key", cause: "The key was revoked, rotated or mistyped."},
		{name: "openai 500", in: DiagnoseInput{UniqueMessages: 1, Message: "openai returned 500: internal server error"}, rule: "provider.server_error", headline: "OpenAI is returning server errors (`500`)", cause: "A problem on OpenAI's side, not in your request."},
		{name: "provider attributes", in: DiagnoseInput{UniqueMessages: 1, Message: "upstream unavailable", SpanName: "provider.openai.chat", HTTPStatus: "503"}, rule: "provider.server_error", headline: "OpenAI is returning server errors (`503`)", cause: "A problem on OpenAI's side, not in your request."},
		{name: "provider timeout", in: DiagnoseInput{UniqueMessages: 1, Message: "context deadline exceeded", SpanName: "provider.anthropic.chat"}, rule: "provider.timeout", headline: "Calls to Anthropic are timing out", cause: "Anthropic is slow to answer, or the request is very large."},
		{name: "openai context numbers", in: DiagnoseInput{UniqueMessages: 1, Message: "openai returned 400: This model's maximum context length is 8192 tokens. However, you requested 9000 tokens. (type=invalid_request_error, code=context_length_exceeded)", Model: "gpt-4"}, rule: "provider.context_length", headline: "Prompts are too long for `gpt-4` (9000 of 8192 tokens)", cause: "Conversation history or tool output grew past the model's context window."},
		{name: "openai context no numbers", in: DiagnoseInput{UniqueMessages: 1, Message: "openai returned 400: maximum context length exceeded", Model: "gpt-4"}, rule: "provider.context_length", headline: "Prompts are too long for `gpt-4`", cause: "Conversation history or tool output grew past the model's context window."},
		{name: "anthropic context numbers", in: DiagnoseInput{UniqueMessages: 1, Message: `anthropic chat error: {"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long: 210000 tokens > 200000 maximum"}}`, Model: "claude-sonnet"}, rule: "provider.context_length", headline: "Prompts are too long for `claude-sonnet` (210000 of 200000 tokens)", cause: "Conversation history or tool output grew past the model's context window."},
		{name: "anthropic context no numbers", in: DiagnoseInput{UniqueMessages: 1, Message: `anthropic chat error: {"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long"}}`}, rule: "provider.context_length", headline: "Prompts are too long", cause: "Conversation history or tool output grew past the model's context window."},
		{name: "key backticks", in: DiagnoseInput{UniqueMessages: 1, Message: "openai returned 401: Unauthorized", KeyName: "o`penai-`default"}, rule: "provider.auth", headline: "OpenAI rejected the API key `openai-default`", cause: "The key was revoked, rotated or mistyped."},
		{name: "missing key", in: DiagnoseInput{UniqueMessages: 1, Message: "openai api key not provided"}, rule: "credentials.missing", headline: "No OpenAI key is set up"},
		{name: "tool timeout", in: DiagnoseInput{UniqueMessages: 1, Message: "tool 'search_docs' timed out after 30s"}, rule: "tool.timeout", headline: "`search_docs` timed out after 30s", cause: "The service behind `search_docs` is slow or unreachable."},
		{name: "tool span timeout", in: DiagnoseInput{UniqueMessages: 1, Message: "context deadline exceeded", SpanName: "agent.tool.search_docs"}, rule: "tool.timeout", headline: "`search_docs` timed out", cause: "The service behind `search_docs` is slow or unreachable."},
		{name: "guardrail input", in: DiagnoseInput{UniqueMessages: 1, SpanName: "guardrail.input", Message: "blocked"}},
		{name: "guardrail output", in: DiagnoseInput{UniqueMessages: 1, SpanName: "guardrail.output", Message: "blocked"}},
		{name: "trial", in: DiagnoseInput{UniqueMessages: 1, Message: "You have used all your free requests. Add your own OpenAI or Anthropic key to keep going."}, rule: "everstack.limit", headline: "Everstack's trial limit stopped the call"},
		{name: "trial provider span", in: DiagnoseInput{UniqueMessages: 1, Message: "Free requests are limited to one every few seconds. Try again in 3 seconds.", SpanName: "provider.openai.chat", Provider: "openai", HTTPStatus: "429"}, rule: "everstack.limit", headline: "Everstack's trial limit stopped the call"},
		{name: "spend", in: DiagnoseInput{UniqueMessages: 1, Message: "Your organization has reached its daily spend limit of $1.00. Requests that use Everstack credit resume when the limit resets at 00:00 UTC on 6 December 2026. To change the limit, contact support@everstack.ai."}, rule: "everstack.limit", headline: "Everstack's spend limit stopped the call"},
		{name: "HTTP integration 5xx", in: DiagnoseInput{UniqueMessages: 1, Message: "integration HTTP 503", HTTPStatus: "503", SpanName: "integration.webhook"}},
		{name: "429 substring", in: DiagnoseInput{UniqueMessages: 1, Message: "operation id 429 failed"}},
		{name: "mixed statuses", in: DiagnoseInput{UniqueMessages: 1, Message: founderMessage, UniqueStatuses: 2}, cat: known},
		{name: "mixed types", in: DiagnoseInput{UniqueMessages: 1, Message: founderMessage, UniqueErrorTypes: 2}, cat: known},
		{name: "invalid parameter", in: DiagnoseInput{UniqueMessages: 1, Message: "openai returned 400: invalid parameter temperature (type=invalid_request_error, code=invalid_parameter)"}},
		{name: "JSON parse", in: DiagnoseInput{UniqueMessages: 1, Message: "invalid character x parsing JSON", SpanName: "provider.openai.chat"}},
		{name: "provider attribute insufficient evidence", in: DiagnoseInput{UniqueMessages: 1, Message: "HTTP 503", Provider: "openai", HTTPStatus: "503"}},
		{name: "provider content filter", in: DiagnoseInput{UniqueMessages: 1, Message: "openai returned 400: content filter guardrail blocked this request"}},
		{name: "generic tool error", in: DiagnoseInput{UniqueMessages: 1, Message: "tool failed", SpanName: "agent.tool.search_docs"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := Diagnose(tc.in, tc.cat)
			if tc.rule == "" {
				if d != nil {
					t.Fatalf("want nil, got %+v", d)
				}
				return
			}
			if d == nil {
				t.Fatal("no diagnosis")
			}
			if d.Rule != tc.rule || d.Headline != tc.headline || d.LikelyCause != tc.cause || d.CauseNote != tc.note {
				t.Fatalf("got %+v; want rule=%q headline=%q cause=%q note=%q", d, tc.rule, tc.headline, tc.cause, tc.note)
			}
			if d.Source != "RULE" || d.WhatHappened == "" || d.Fix == "" {
				t.Fatalf("incomplete diagnosis %+v", d)
			}
			if d.Rule == "tool.timeout" && len(d.Actions) != 0 {
				t.Fatalf("tool timeout actions: %+v", d.Actions)
			}
			if len(d.Actions) > 2 {
				t.Fatal("more than two actions")
			}
			for _, a := range d.Actions {
				if a.Kind == "change_agent_model" && a.Params["agent_id"] == "" {
					t.Fatal("agent action without id")
				}
			}
			if tc.name == "founder detail" {
				if d.Fix != "Give the key access to `gpt-5.2-codex` in your OpenAI account, or switch `Support` to a model the key can use." {
					t.Fatal(d.Fix)
				}
				if len(d.Actions) != 2 || d.Actions[0].Kind != "change_agent_model" || d.Actions[0].Params["agent_id"] != "agent-1" {
					t.Fatalf("actions %+v", d.Actions)
				}
				if d.WhatHappened != "OpenAI refused the call with `model_not_found` when `Support` asked for `gpt-5.2-codex`." {
					t.Fatal(d.WhatHappened)
				}
			}
			if tc.name == "founder list" {
				if strings.Contains(d.Fix, "Support") || strings.Contains(d.LikelyCause, "openai-default") || len(d.Actions) != 1 || d.Actions[0].Kind != "external" {
					t.Fatalf("detail facts in list %+v", d)
				}
			}
		})
	}
}

func TestDiagnosisFactsAndCatalog(t *testing.T) {
	// The message wins over inconsistent attributes, and the real resolver
	// recognizes a context-window variant of a catalog model.
	cache := catalog.NewCache()
	if err := cache.Load([]byte("providers:\n  openai:\n    models:\n      - name: gpt-example\n"), []byte("providers: {}\n")); err != nil {
		t.Fatal(err)
	}
	variant := Diagnose(DiagnoseInput{UniqueMessages: 1, Message: "openai returned 404: The model `gpt-example[1m]` does not exist. (code=model_not_found)", KeyName: "main"}, cache)
	if variant == nil || !strings.Contains(variant.LikelyCause, "it's a real OpenAI model") {
		t.Fatalf("variant resolver not used: %+v", variant)
	}
	in := DiagnoseInput{UniqueMessages: 1, Message: founderMessage, Provider: "anthropic", HTTPStatus: "500", Model: "wrong", ErrorType: "server_error", AgentName: "Untrusted name without id"}
	d := Diagnose(in, fakeModelCatalog{"openai/gpt-5.2-codex": true})
	if d == nil || d.Rule != "provider.model_not_found" || strings.Contains(d.Fix, in.AgentName) {
		t.Fatalf("%+v", d)
	}
	// All substitutions, including action params, are plain values.
	in.AgentID = "`id`"
	in.AgentName = "Su`pport"
	in.KeyName = "`main`"
	d = Diagnose(in, fakeModelCatalog{"openai/gpt-5.2-codex": true})
	if !strings.Contains(d.Fix, "`Support`") || d.Actions[0].Params["agent_id"] != "id" || d.Actions[0].Params["agent_name"] != "Support" || strings.Contains(d.LikelyCause, "``") {
		t.Fatalf("%+v", d)
	}
}

func TestEverstackRefusalTemplates(t *testing.T) {
	for _, reason := range []string{billingmeter.ReasonModelTrialExhausted, billingmeter.ReasonModelTrialExpired, billingmeter.ReasonModelTrialPaused, billingmeter.ReasonModelTrialRateLimited, billingmeter.ReasonModelTrialTextOnly, billingmeter.ReasonModelTrialToolsUnsupported, billingmeter.ReasonModelTrialInputTooLarge, billingmeter.ReasonModelTrialModelUnsupported, billingmeter.ReasonModelTrialNotEligible} {
		t.Run(reason, func(t *testing.T) {
			msg := billingmeter.ModelTrialRefusal(reason, "gpt-5", 1000, time.Second, time.Time{}).Error()
			if d := Diagnose(DiagnoseInput{UniqueMessages: 1, Message: msg}, nil); d == nil || d.Rule != "everstack.limit" {
				t.Fatalf("%q: %+v", msg, d)
			}
			if d := Diagnose(DiagnoseInput{UniqueMessages: 1, Message: msg + " unrelated"}, nil); d != nil {
				t.Fatalf("non-exact template matched: %+v", d)
			}
		})
	}
	for _, basis := range []string{"", billingmeter.SpendBasisAllInference} {
		for _, scope := range []string{"organization", billingmeter.SpendScopeAPIKey} {
			msg := (&billingmeter.SpendLimitExceededError{Scope: scope, Basis: basis, Period: "monthly", LimitMicros: 1000000, ResetsAt: time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)}).Error()
			if d := Diagnose(DiagnoseInput{UniqueMessages: 1, Message: msg}, nil); d == nil || d.Rule != "everstack.limit" {
				t.Fatalf("%q: %+v", msg, d)
			}
		}
	}
}

func TestEverstackConnectRefusal(t *testing.T) {
	now := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	spend := billingmeter.SpendLimitError(billingmeter.SpendLimit{Period: "daily", LimitMicros: 1000000}, now)
	trial, _ := billingmeter.ModelTrialConnectError(billingmeter.ModelTrialRefusal(billingmeter.ReasonModelTrialRateLimited, "", 0, time.Second, time.Time{}))
	for _, err := range []error{spend, trial} {
		d := Diagnose(DiagnoseInput{UniqueMessages: 1, Message: "LLM call failed: " + err.Error(), SpanName: "provider.openai.chat", HTTPStatus: "429"}, nil)
		if d == nil || d.Rule != "everstack.limit" {
			t.Fatalf("%q: %+v", err, d)
		}
	}
}

func TestDiagnosisExternalActions(t *testing.T) {
	want := map[string]map[string]string{
		"openai":    {"limits": "https://platform.openai.com/settings/organization/limits", "billing": "https://platform.openai.com/settings/organization/billing/overview"},
		"anthropic": {"limits": "https://console.anthropic.com/settings/limits", "billing": "https://console.anthropic.com/settings/billing"},
	}
	for provider, pages := range want {
		for page, url := range pages {
			t.Run(provider+page, func(t *testing.T) {
				a := externalAction(provider, page)
				if len(a) != 1 || a[0].Kind != "external" || a[0].Params["url"] != url || a[0].Label != providerDisplay(provider)+" "+page {
					t.Fatalf("%+v", a)
				}
			})
		}
	}
	if len(externalAction("google", "billing")) != 0 {
		t.Fatal("invented URL")
	}
}

func TestDetailDiagnosisTraceFacts(t *testing.T) {
	message := "openai returned 404: The model `gpt-5.2-codex` does not exist. (code=model_not_found)"
	crumbs := []SpanCrumb{
		{SpanID: "outer", Name: "agent.session", AgentID: "outer-agent", AgentName: "Outer"},
		{SpanID: "nearest", ParentSpanID: "outer", Name: "agent.session", AgentID: "inner-agent", AgentName: "Inner"},
		{SpanID: "provider", ParentSpanID: "nearest", Name: "provider.openai.chat", StatusCode: "STATUS_CODE_ERROR", StatusMessage: message, KeyName: "correct-key"},
		{SpanID: "sibling", ParentSpanID: "outer", Name: "provider.openai.chat", StatusCode: "STATUS_CODE_ERROR", StatusMessage: message, KeyName: "wrong-key"},
	}
	cases := []struct {
		name, id             string
		crumbs               []SpanCrumb
		key, agent, nameWant string
	}{
		{"provider failure", "provider", crumbs, "correct-key", "inner-agent", "Inner"},
		{"propagated agent failure", "nearest", crumbs, "correct-key", "inner-agent", "Inner"},
		{"missing chain", "unavailable", crumbs, "", "", ""},
		{"missing crumbs", "provider", nil, "", "", ""},
		{"cycle", "cycle", []SpanCrumb{{SpanID: "cycle", ParentSpanID: "cycle", Name: "provider.openai.chat", StatusCode: "2", KeyName: "cycle-key"}}, "cycle-key", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			detail := &IssueDetail{Issue: Issue{UniqueMessages: 1, Title: "LLM call failed: " + message, Where: "agent.session"}, LatestEvent: &EventDetail{SpanID: tc.id}, Breadcrumbs: tc.crumbs}
			in := detailDiagnosisInput(detail)
			if in.KeyName != tc.key || in.AgentID != tc.agent || in.AgentName != tc.nameWant {
				t.Fatalf("%+v", in)
			}
			d := Diagnose(in, fakeModelCatalog{"openai/gpt-5.2-codex": true})
			if d == nil {
				t.Fatal("lost detail diagnosis")
			}
		})
	}
}
