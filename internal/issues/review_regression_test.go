package issues

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/billingmeter"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/providers/billing"
	"github.com/everstacklabs/everstack/internal/services/catalog"
)

func TestScrubSignedURLs(t *testing.T) {
	urls := []string{
		"https://blob.example.net/a?sv=2024-01-01&se=2026-12-06T00%3A00%3A00Z&sp=r&sig=azure%2Bsecret%3D",
		"https://bucket.s3.amazonaws.com/a?X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Credential=AKIASECRET%2Fscope&X-Amz-Security-Token=sessionSecret&X-Amz-Signature=signatureSecret",
	}
	for _, raw := range urls {
		got := scrubText(raw)
		for _, secret := range []string{"azure%2Bsecret", "AKIASECRET", "sessionSecret", "signatureSecret"} {
			if strings.Contains(got, secret) {
				t.Fatalf("leaked %q: %s", secret, got)
			}
		}
		if !strings.Contains(got, "[redacted]") {
			t.Fatal(got)
		}
		d := explainFixture()
		d.LatestEvent.Message = raw
		d.Breadcrumbs[0].StatusMessage = raw
		_, prompt := explainPrompt(t, d)
		data := promptData(t, prompt)
		if data["latest_event_message"] != got || data["span_chain"].([]any)[0].(map[string]any)["status_message"] != got {
			t.Fatal(data)
		}
		body := BuildGitHubIssueBody(GitHubBodyInput{Message: raw})
		if !strings.Contains(body, got) {
			t.Fatal(body)
		}
	}
	if got := scrubText(urls[0]); !strings.Contains(got, "se=2026-12-06T00%3A00%3A00Z") || !strings.Contains(got, "sig=[redacted]") {
		t.Fatal(got)
	}
	for _, name := range []string{"sig", "signature", "x-amz-signature", "x-amz-credential", "x-amz-security-token", "x-goog-signature", "x-goog-credential", "token", "access_token", "refresh_token", "id_token", "api_key", "apikey", "key", "code", "client_secret", "password"} {
		if got := scrubText("https://example.com/?" + name + "=aSecret&safe=value"); !strings.Contains(got, name+"=[redacted]") || !strings.Contains(got, "safe=value") {
			t.Fatalf("%s: %s", name, got)
		}
	}
}

func TestReviewDiagnosisRules(t *testing.T) {
	for _, tc := range []struct{ name, msg, span, rule string }{
		{"mcp", "mcp: server returned 503: unavailable", "", ""},
		{"token endpoint", "token endpoint returned 401: unauthorized", "", ""},
		{"nested arbitrary prefix", "mcp: openai returned 503: unavailable", "", ""},
		{"invalid timeout parameter", "openai returned 400: Unsupported parameter: 'timeout'. (type=invalid_request_error, code=unsupported_parameter)", "", ""},
		{"invalid type timeout", "openai returned 500: request timeout (type=invalid_request_error)", "", "provider.server_error"},
		{"header timeout", "net/http: timeout awaiting response headers", "provider.openai.chat", "provider.timeout"},
		{"io timeout", "read tcp: i/o timeout", "provider.openai.chat", "provider.timeout"},
		{"deadline", "context deadline exceeded", "provider.openai.chat", "provider.timeout"},
		{"timed out", "openai returned 408: request timed out", "", "provider.timeout"},
		{"504", "openai returned 504: gateway timeout", "", "provider.timeout"},
		{"timeout option", "openai returned 422: timeout must be positive", "", ""},
		{"permission", "openai returned 403: denied (type=permission_error)", "", ""},
		{"region", "openai returned 403: blocked (code=unsupported_country_region_territory)", "", ""},
		{"project", "openai returned 403: project has no access", "", ""},
		{"401", "openai returned 401: denied", "", "provider.auth"},
		{"key code", "openai returned 403: denied (code=invalid_api_key)", "", "provider.auth"},
		{"google unauthenticated", `google error: {"error":{"code":403,"status":"UNAUTHENTICATED","message":"invalid key"}}`, "", "provider.auth"},
		{"model at 403", "openai returned 403: unavailable (code=model_not_found)", "", "provider.model_not_found"},
		{"anthropic model 403", `anthropic returned 403: {"error":{"type":"not_found_error","message":"model 'claude-x' unavailable"}}`, "", "provider.model_not_found"},
		{"Gemini quota", `google error: {"error":{"code":429,"status":"RESOURCE_EXHAUSTED","message":"You exceeded your current quota, please check your plan and billing details. Quota exceeded for metric: generativelanguage.googleapis.com/generate_content_free_tier_requests, limit: 20, model: gemini-2.5-flash. QuotaId: GenerateRequestsPerDayPerProjectPerModel-FreeTier. Please retry in 42 seconds."}}`, "", "provider.rate_limit"},
		{"Google quota without metric", "google returned 429: You exceeded your current quota", "", "provider.rate_limit"},
		{"OpenAI quota", "openai returned 429: You exceeded your current quota, please check your plan and billing details. (type=insufficient_quota, code=insufficient_quota)", "", "provider.quota"},
		{"billing wording", "openai returned 429: Your quota is exhausted, check billing and credits", "", "provider.quota"},
		{"guardrail", "blocked", "guardrail.output", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := Diagnose(DiagnoseInput{Message: tc.msg, SpanName: tc.span, UniqueMessages: 1}, nil)
			if tc.rule == "" {
				if d != nil {
					t.Fatalf("unexpected %+v", d)
				}
				return
			}
			if d == nil || d.Rule != tc.rule {
				t.Fatalf("got %+v want %s", d, tc.rule)
			}
			if tc.rule == "provider.timeout" && d.WhatHappened != "Calls to OpenAI ran past the time limit." {
				t.Fatal(d.WhatHappened)
			}
		})
	}
	for _, period := range []string{"PerMinute", "per minute", "PerDay", "per day", "retry in", "retryDelay"} {
		d := Diagnose(DiagnoseInput{Message: "openai returned 429: quota billing credit plan " + period, UniqueMessages: 1}, nil)
		if d == nil || d.Rule != "provider.rate_limit" {
			t.Fatalf("%s: %+v", period, d)
		}
	}
}

func TestMessageRulesRequireHomogeneity(t *testing.T) {
	for _, msg := range []string{
		"openai returned 400: maximum context length exceeded",
		"openai returned 429: quota exhausted, check billing",
		"openai returned 404: model 'missing' does not exist",
		`anthropic returned 404: {"error":{"type":"not_found_error","message":"model missing"}}`,
		"openai returned 408: request timed out",
		"tool 'search' timed out after 30s",
		"openai api key not provided",
		"You have used all your free requests. Add your own OpenAI or Anthropic key to keep going.",
	} {
		for _, unique := range []uint64{0, 1, 2} {
			d := Diagnose(DiagnoseInput{Message: msg, UniqueStatuses: 1, UniqueErrorTypes: 1, UniqueMessages: unique}, nil)
			if unique == 1 && d == nil {
				t.Fatalf("single message: %s", msg)
			}
			// 429 still has a status-keyed rate limit rule when quota wording is mixed.
			if unique != 1 && d != nil && d.Rule != "provider.rate_limit" {
				t.Fatalf("mixed %s: %+v", msg, d)
			}
		}
	}
}

func TestAnthropicDerivedStatuses(t *testing.T) {
	for typ, status := range anthropicStatus {
		msg := fmt.Sprintf(`anthropic chat error: {"type":"error","error":{"type":%q,"message":"failure"}}`, typ)
		p := ParseProviderError(strings.TrimPrefix(msg, "anthropic chat error: "))
		if p.Status != status || p.Provider != "" {
			t.Fatal(p)
		}
		p = ParseProviderError(msg)
		if p.Status != status || p.Provider != "anthropic" || p.Type != typ {
			t.Fatalf("%s: %+v", typ, p)
		}
		// An explicitly returned status takes precedence over inferred body type.
		p = ParseProviderError("anthropic returned 499: " + strings.TrimPrefix(msg, "anthropic chat error: "))
		if p.Status != 499 {
			t.Fatal(p)
		}
	}
	for provider := range providerIDs {
		p := ParseProviderError(provider + " chat error: " + provider + " returned 503: unavailable")
		if p.Provider != provider || p.Status != 503 {
			t.Fatal(p)
		}
	}
}

func testReviewCatalog(t *testing.T) *catalog.Cache {
	t.Helper()
	c := catalog.NewCache()
	err := c.Load([]byte(`providers:
  openai:
    models:
      - name: gpt-5.2-codex
        capabilities: [chat]
      - name: gpt-4o-mini
        capabilities: [chat]
      - name: embed
        capabilities: [embeddings]
      - name: tts
        capabilities: [tts]
      - name: image
        capabilities: [image_generation]
      - name: rerank
        capabilities: [rerank]
      - name: moderation
        capabilities: [moderation]
`), []byte("providers: {}\n"))
	if err != nil {
		t.Fatal(err)
	}
	return c
}
func TestIssueStrictCatalog(t *testing.T) {
	c := testReviewCatalog(t)
	for _, model := range []string{"gpt-5.2-codex", "gpt-5.2-codex[1m]", "gpt-4o-mini-2099-01-01", "gpt-4o-mini-20990101", "gpt-5.2-codexx", "gpt-4o-mini-2099-01-01x"} {
		d := Diagnose(DiagnoseInput{Message: fmt.Sprintf("openai returned 404: model `%s` unavailable (code=model_not_found)", model)}, c)
		real := strings.Contains(d.LikelyCause, "it's a real")
		want := model != "gpt-5.2-codexx" && model != "gpt-4o-mini-2099-01-01x"
		if real != want {
			t.Fatalf("%s: %+v", model, d)
		}
	}
	// Other callers retain the shared resolver's permissive suffix behavior.
	if _, ok := c.ResolveModel("openai", "gpt-4o-mini-2099-01-01x"); !ok {
		t.Fatal("changed shared catalog")
	}
}
func TestExplainChatModelsOnly(t *testing.T) {
	reg := gw.NewRegistry()
	reg.Register(&explainProviderStub{name: "openai"})
	router := gw.NewRouter(reg, nil)
	for _, nonchat := range []string{"embed", "tts", "image", "rerank", "moderation"} {
		router.SetConfiguredModels([]gw.ConfiguredModel{{ProviderName: "openai", ModelName: nonchat}})
		if got := explainModel(reg, router, testReviewCatalog(t)); got != "" {
			t.Fatalf("selected %s", got)
		}
	}
	router.SetConfiguredModels([]gw.ConfiguredModel{{ProviderName: "openai", ModelName: "unknown"}, {ProviderName: "openai", ModelName: "embed"}, {ProviderName: "openai", ModelName: "gpt-4o-mini"}})
	if got := explainModel(reg, router, testReviewCatalog(t)); got != "@openai/gpt-4o-mini" {
		t.Fatal(got)
	}
	router.SetConfiguredModels([]gw.ConfiguredModel{{ProviderName: "openai", ModelName: "unknown"}, {ProviderName: "openai", ModelName: "embed"}})
	if got := explainModel(reg, router, testReviewCatalog(t)); got != "@openai/unknown" {
		t.Fatal(got)
	}
}

func TestExplainFailureTTL(t *testing.T) {
	for _, failure := range []string{"empty", "invalid", "provider error", "connect provider error", "panic"} {
		t.Run(failure, func(t *testing.T) {
			s, _, p, ctx, from, to := explainServiceFixture()
			now := time.Now()
			s.now = func() time.Time { return now }
			p.chat = func(context.Context, gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
				switch failure {
				case "panic":
					panic("provider panic")
				case "provider error":
					return gw.ChatCompletionResponse{}, errors.New("upstream failure")
				case "connect provider error":
					return gw.ChatCompletionResponse{}, connect.NewError(connect.CodeResourceExhausted, errors.New("provider quota"))
				case "invalid":
					text := "not JSON"
					return gw.ChatCompletionResponse{Choices: []gw.Choice{{Message: gw.Message{Content: []gw.ContentPart{{Text: &text}}}}}}, nil
				}
				return gw.ChatCompletionResponse{}, nil
			}
			_, first := s.ExplainIssue(ctx, "fp", from, to)
			if first == nil {
				t.Fatal("expected failure")
			}
			if failure == "panic" && connect.CodeOf(first) != connect.CodeInternal {
				t.Fatal(first)
			}
			now = now.Add(explainFailureTTL - time.Nanosecond)
			_, again := s.ExplainIssue(ctx, "fp", from, to)
			if again != first || p.calls.Load() != 1 {
				t.Fatalf("err=%v cached=%v calls=%d", first, again, p.calls.Load())
			}
			other := contextkeys.WithTenantID(ctx, "other")
			if _, err := s.ExplainIssue(other, "fp", from, to); err == nil || p.calls.Load() != 2 {
				t.Fatal("failure cache crossed tenants")
			}
			now = now.Add(time.Nanosecond)
			if _, err := s.ExplainIssue(ctx, "fp", from, to); err == nil || p.calls.Load() != 3 {
				t.Fatal("failure did not expire")
			}
		})
	}
}
func TestExplainTenantRateAndCacheIsolation(t *testing.T) {
	s, _, p, ctx, from, to := explainServiceFixture()
	now := time.Now()
	s.now = func() time.Time { return now }
	for i := 0; i < 20; i++ {
		if _, err := s.ExplainIssue(ctx, fmt.Sprint(i), from, to); err != nil {
			t.Fatal(err)
		}
	}
	_, err := s.ExplainIssue(ctx, "excess", from, to)
	if connect.CodeOf(err) != connect.CodeResourceExhausted || err.Error() != "resource_exhausted: Explain with AI is limited to 20 explanations every 10 minutes. Try again shortly." || p.calls.Load() != 20 {
		t.Fatal(err, p.calls.Load())
	}
	if _, err := s.ExplainIssue(ctx, "0", from, to); err != nil {
		t.Fatal("cached call hit limiter", err)
	}
	if _, err := s.ExplainIssue(contextkeys.WithTenantID(ctx, "other"), "excess", from, to); err != nil {
		t.Fatal(err)
	}
	now = now.Add(10 * time.Minute)
	if _, err := s.ExplainIssue(ctx, "excess", from, to); err != nil {
		t.Fatal("rate did not reset", err)
	}
	var cache explainState
	cache.put(explainKey{"quiet", "first"}, &Diagnosis{Headline: "kept"}, now)
	for i := 0; i < 201; i++ {
		cache.put(explainKey{"noisy", fmt.Sprint(i)}, &Diagnosis{}, now)
	}
	if cache.get(explainKey{"quiet", "first"}, now) == nil || cache.get(explainKey{"noisy", "0"}, now) != nil || len(cache.cache) != 201 {
		t.Fatal("tenant cache eviction incorrect")
	}
}
func TestExplainBillingDenialStaysUncached(t *testing.T) {
	s, src, p, ctx, from, to := explainServiceFixture()
	src.reg.Register(billing.Wrap(p, billing.Config{Meter: &explainDenySink{}, Provenance: billingmeter.ProvenanceBYOK}))
	for i := 0; i < 21; i++ {
		if _, err := s.ExplainIssue(ctx, "fp", from, to); connect.CodeOf(err) != connect.CodeResourceExhausted {
			t.Fatal(err)
		}
	}
	if src.calls.Load() != 21 || p.calls.Load() != 0 {
		t.Fatal("billing denial cached, rate limited or dispatched")
	}
}

func TestExplainSpanChainPrioritizesFailure(t *testing.T) {
	d := explainFixture()
	d.LatestEvent.SpanID = "failure"
	d.Breadcrumbs = nil
	for i := 0; i < 25; i++ {
		d.Breadcrumbs = append(d.Breadcrumbs, SpanCrumb{SpanID: fmt.Sprint(i), Name: fmt.Sprint(i), Timestamp: time.Unix(int64(i), 0)})
	}
	d.Breadcrumbs = append(d.Breadcrumbs, SpanCrumb{SpanID: "parent", ParentSpanID: "parent", Name: "parent", Timestamp: time.Unix(30, 0)}, SpanCrumb{SpanID: "failure", ParentSpanID: "parent", Name: "failure", Timestamp: time.Unix(31, 0)})
	_, user := explainPrompt(t, d)
	chain := promptData(t, user)["span_chain"].([]any)
	if len(chain) != 20 || chain[0].(map[string]any)["name"] != "failure" || chain[1].(map[string]any)["name"] != "parent" || chain[2].(map[string]any)["name"] != "0" || chain[19].(map[string]any)["name"] != "17" {
		t.Fatal(chain)
	}
}

func TestExplainLoadFailuresUncached(t *testing.T) {
	for _, latest := range []bool{false, true} {
		s, src, p, ctx, from, to := explainServiceFixture()
		store := s.explainStore.(*explainStoreStub)
		if latest {
			store.eventErr = errors.New("load failed")
		} else {
			store.loadErr = errors.New("load failed")
		}
		for i := 0; i < 2; i++ {
			if _, err := s.ExplainIssue(ctx, "fp", from, to); connect.CodeOf(err) != connect.CodeInternal {
				t.Fatal(err)
			}
		}
		if len(s.explain.cache) != 0 || src.calls.Load() != 0 || p.calls.Load() != 0 {
			t.Fatal("load failure cached/dispatched")
		}
		store.loadErr, store.eventErr = nil, nil
		if _, err := s.ExplainIssue(ctx, "fp", from, to); err != nil || p.calls.Load() != 1 {
			t.Fatal("load error was cached", err)
		}
	}
}
func TestExplainConcurrentTenantRate(t *testing.T) {
	s, _, p, ctx, from, to := explainServiceFixture()
	var wg sync.WaitGroup
	results := make(chan error, 40)
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func(i int) { defer wg.Done(); _, err := s.ExplainIssue(ctx, fmt.Sprint(i), from, to); results <- err }(i)
	}
	wg.Wait()
	close(results)
	limited := 0
	for err := range results {
		if err != nil {
			if connect.CodeOf(err) != connect.CodeResourceExhausted {
				t.Fatal(err)
			}
			limited++
		}
	}
	if limited != 20 || p.calls.Load() != 20 {
		t.Fatalf("limited=%d calls=%d", limited, p.calls.Load())
	}
}
