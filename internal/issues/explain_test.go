package issues

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/billingmeter"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/providers/billing"
)

type explainStoreStub struct {
	reads    atomic.Int32
	absent   bool
	loadErr  error
	eventErr error
}

func (s *explainStoreStub) GetIssue(ctx context.Context, tenant, fp string, from, to, retention time.Time) (*IssueAgg, error) {
	s.reads.Add(1)
	if s.loadErr != nil {
		return nil, s.loadErr
	}
	if s.absent || fp == "missing" {
		return nil, nil
	}
	return &IssueAgg{Fingerprint: fp, Provider: "openai", Model: "gpt-test", Count: 42, FirstSeen: from, LastSeen: to}, nil
}
func (s *explainStoreStub) LatestEvent(context.Context, string, string, time.Time, time.Time) (*EventDetail, error) {
	if s.eventErr != nil {
		return nil, s.eventErr
	}
	return explainFixture().LatestEvent, nil
}
func (*explainStoreStub) Breadcrumbs(context.Context, string, string) ([]SpanCrumb, error) {
	return explainFixture().Breadcrumbs, nil
}
func (*explainStoreStub) AffectedUsers(context.Context, string, string, time.Time, time.Time) (int64, int64, error) {
	return 7, 1, nil
}

type explainSourceStub struct {
	calls  atomic.Int32
	reg    *gw.Registry
	router *gw.Router
	err    error
}

func (s *explainSourceStub) ProviderBundleForRequest(context.Context) (*gw.Registry, *gw.Router, error) {
	s.calls.Add(1)
	return s.reg, s.router, s.err
}

type explainProviderStub struct {
	gw.Provider
	name  string
	calls atomic.Int32
	chat  func(context.Context, gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error)
}

func (p *explainProviderStub) Name() string            { return p.name }
func (*explainProviderStub) SupportsModel(string) bool { return true }
func (p *explainProviderStub) Chat(ctx context.Context, req gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	p.calls.Add(1)
	if p.chat != nil {
		return p.chat(ctx, req)
	}
	return explainResponse(), nil
}
func explainResponse() gw.ChatCompletionResponse {
	text := `{"headline":"The provider refused the call","what_happened":"A call failed","likely_cause":"It may be quota","fix":"Check the provider quota"}`
	return gw.ChatCompletionResponse{Choices: []gw.Choice{{Message: gw.Message{Content: []gw.ContentPart{{Type: "text", Text: &text}}}}}}
}
func explainServiceFixture() (*Service, *explainSourceStub, *explainProviderStub, context.Context, time.Time, time.Time) {
	reg := gw.NewRegistry()
	p := &explainProviderStub{name: "openai"}
	reg.Register(p)
	router := gw.NewRouter(reg, nil)
	router.SetConfiguredModels([]gw.ConfiguredModel{{ProviderName: "openai", ModelName: "gpt-test"}})
	source := &explainSourceStub{reg: reg, router: router}
	s := (&Service{explainStore: &explainStoreStub{}, now: time.Now}).WithProviderSource(source)
	to := time.Now()
	return s, source, p, contextkeys.WithTenantID(context.Background(), "tenant-a"), to.Add(-time.Hour), to
}

func TestExplainValidationBeforeProvider(t *testing.T) {
	for _, tc := range []struct {
		name, fp            string
		noTenant, badWindow bool
		code                connect.Code
	}{
		{"unknown", "missing", false, false, connect.CodeNotFound},
		{"empty", "", false, false, connect.CodeInvalidArgument},
		{"blank", "   ", false, false, connect.CodeInvalidArgument},
		{"window", "fp", false, true, connect.CodeInvalidArgument},
		{"tenant", "fp", true, false, connect.CodeUnauthenticated},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, src, _, ctx, from, to := explainServiceFixture()
			if tc.noTenant {
				ctx = context.Background()
			}
			if tc.badWindow {
				from = to
			}
			_, err := s.ExplainIssue(ctx, tc.fp, from, to)
			if connect.CodeOf(err) != tc.code || src.calls.Load() != 0 {
				t.Fatalf("error=%v provider calls=%d", err, src.calls.Load())
			}
		})
	}
}
func TestExplainCacheAndTenant(t *testing.T) {
	s, src, p, ctx, from, to := explainServiceFixture()
	p.chat = func(callCtx context.Context, req gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
		if contextkeys.IsInternalCall(callCtx) || contextkeys.Feature(callCtx) != "issues.explain" || contextkeys.GetTenantID(callCtx) != "tenant-a" {
			t.Error("lost billing/feature/tenant context")
		}
		deadline, ok := callCtx.Deadline()
		if !ok || time.Until(deadline) > 30*time.Second {
			t.Error("missing timeout")
		}
		if req.Model != "gpt-test" || req.Sampling.MaxTokens != 2000 || req.Sampling.Temperature != 0 || req.Sampling.TemperatureConfigured || req.Sampling.ReasoningEffort != "low" || len(req.Tools) != 0 || len(req.Messages) != 2 {
			t.Errorf("request=%+v", req)
		}
		return explainResponse(), nil
	}
	first, err := s.ExplainIssue(ctx, "fp", from, to)
	if err != nil {
		t.Fatal(err)
	}
	first.Headline = "mutated by caller"
	again, err := s.ExplainIssue(ctx, "fp", from, to)
	if err != nil || again.Headline == first.Headline || src.calls.Load() != 1 || p.calls.Load() != 1 {
		t.Fatalf("cached=%+v err=%v calls=%d", again, err, src.calls.Load())
	}
	p.chat = nil
	if _, err = s.ExplainIssue(contextkeys.WithTenantID(ctx, "tenant-b"), "fp", from, to); err != nil {
		t.Fatal(err)
	}
	if src.calls.Load() != 2 {
		t.Fatal("cache crossed tenants")
	}
	s.explainStore.(*explainStoreStub).absent = true
	if _, err = s.ExplainIssue(ctx, "fp", from, to); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatal("cache bypassed window existence", err)
	}
}
func TestExplainSingleflight(t *testing.T) {
	s, src, p, ctx, from, to := explainServiceFixture()
	entered, release := make(chan struct{}), make(chan struct{})
	p.chat = func(context.Context, gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
		close(entered)
		<-release
		return explainResponse(), nil
	}
	const count = 32
	var wg sync.WaitGroup
	start := make(chan struct{})
	results := make(chan error, count)
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); <-start; _, err := s.ExplainIssue(ctx, "fp", from, to); results <- err }()
	}
	close(start)
	<-entered
	deadline := time.After(5 * time.Second)
	for s.explainStore.(*explainStoreStub).reads.Load() < count {
		select {
		case <-deadline:
			t.Fatal("callers did not load")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	close(release)
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatal(err)
		}
	}
	if src.calls.Load() != 1 || p.calls.Load() != 1 {
		t.Fatalf("sources=%d chats=%d", src.calls.Load(), p.calls.Load())
	}
}
func TestExplainMissingProviderAndFailuresNotCached(t *testing.T) {
	for _, tc := range []struct {
		name      string
		configure func(*Service, *explainSourceStub, *explainProviderStub)
		code      connect.Code
		message   string
	}{
		{"no source", func(s *Service, _ *explainSourceStub, _ *explainProviderStub) { s.providerSource = nil }, connect.CodeFailedPrecondition, "Connect a model provider to use Explain with AI"},
		{"no bundle", func(_ *Service, src *explainSourceStub, _ *explainProviderStub) { src.reg = nil }, connect.CodeFailedPrecondition, "Connect a model provider to use Explain with AI"},
		{"no models", func(_ *Service, src *explainSourceStub, _ *explainProviderStub) { src.router.SetConfiguredModels(nil) }, connect.CodeFailedPrecondition, "Connect a model provider to use Explain with AI"},
		{"bad answer", func(_ *Service, _ *explainSourceStub, p *explainProviderStub) {
			p.chat = func(context.Context, gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
				return gw.ChatCompletionResponse{}, nil
			}
		}, connect.CodeInternal, "The model's answer could not be read. Try again."},
		{"unpriced", func(_ *Service, _ *explainSourceStub, p *explainProviderStub) {
			p.chat = func(context.Context, gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
				return gw.ChatCompletionResponse{}, &billing.PreDispatchError{Err: &billing.UnpricedModelError{Provider: "openai", Model: "gpt-test"}}
			}
		}, connect.CodeFailedPrecondition, "unpriced_model"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, src, p, ctx, from, to := explainServiceFixture()
			tc.configure(s, src, p)
			for n := 0; n < 2; n++ {
				_, err := s.ExplainIssue(ctx, "fp", from, to)
				if connect.CodeOf(err) != tc.code || err == nil || !strings.Contains(err.Error(), tc.message) {
					t.Fatalf("%v", err)
				}
			}
			want := int32(2)
			if tc.name == "bad answer" {
				want = 1
			}
			if s.providerSource != nil && src.calls.Load() != want {
				t.Fatalf("source calls=%d want=%d", src.calls.Load(), want)
			}
		})
	}
}

func TestExplainModelPreference(t *testing.T) {
	for _, tc := range []struct {
		name   string
		routes []gw.ConfiguredModel
		want   string
	}{
		{"anthropic first model", []gw.ConfiguredModel{{ProviderName: "openai", ModelName: "o"}, {ProviderName: "anthropic", ModelName: "z-first"}, {ProviderName: "anthropic", ModelName: "a-second"}}, "@anthropic/z-first"},
		{"openai next", []gw.ConfiguredModel{{ProviderName: "zai", ModelName: "z"}, {ProviderName: "openai", ModelName: "o"}}, "@openai/o"},
		{"alphabetical fallback", []gw.ConfiguredModel{{ProviderName: "zai", ModelName: "z"}, {ProviderName: "google", ModelName: "g-first"}, {ProviderName: "google", ModelName: "g-second"}}, "@google/g-first"},
		{"runtime alias", []gw.ConfiguredModel{{ProviderName: "google", RuntimeProviderName: "gemini", ModelName: "g-first"}}, "@gemini/g-first"},
		{"empty first", []gw.ConfiguredModel{{ProviderName: "anthropic", ModelName: ""}, {ProviderName: "openai", ModelName: "o"}}, "@openai/o"},
		{"none", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := gw.NewRegistry()
			for _, r := range tc.routes {
				name := r.RuntimeProviderName
				if name == "" {
					name = r.ProviderName
				}
				reg.Register(&explainProviderStub{name: name})
			}
			router := gw.NewRouter(reg, nil)
			router.SetConfiguredModels(tc.routes)
			if got := explainModel(reg, router); got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
		})
	}
}
func TestExplainCacheTTLAndBound(t *testing.T) {
	var cache explainState
	now := time.Now()
	key := explainKey{"a", "fp"}
	d := &Diagnosis{Headline: "first"}
	cache.put(key, d, now)
	if cache.get(key, now.Add(explainTTL-time.Nanosecond)) == nil || cache.get(key, now.Add(explainTTL)) != nil {
		t.Fatal("TTL incorrect")
	}
	for n := 0; n < explainCacheSize+1; n++ {
		cache.put(explainKey{"a", fmt.Sprint(n)}, d, now.Add(time.Duration(n)))
	}
	if len(cache.cache) != explainCacheSize || cache.get(explainKey{"a", "0"}, now) != nil {
		t.Fatal("size/oldest eviction incorrect")
	}
}

// Exercise a real billing middleware refusal, including its internal-call gate.
type explainDenySink struct{ internal bool }

func (*explainDenySink) Active() bool    { return true }
func (*explainDenySink) Markup() float64 { return 1 }
func (*explainDenySink) ResolveOrg(context.Context) (string, bool, error) {
	return "tenant-a", true, nil
}
func (*explainDenySink) Settle(context.Context, billingmeter.SettleUnit) {}
func (*explainDenySink) CountUsage(string, billingmeter.UsageDelta)      {}
func (*explainDenySink) ShadowAdmit(billingmeter.AdmissionRequest)       {}
func (*explainDenySink) AdmitSpend(context.Context, billingmeter.SpendAttempt) billingmeter.PendingSpend {
	return billingmeter.PendingSpend{}
}
func (*explainDenySink) ReleaseSpend(billingmeter.PendingSpend) {}
func (s *explainDenySink) AcquireSpend(_ context.Context, a billingmeter.SpendAttempt) (billingmeter.PendingSpend, error) {
	s.internal = a.Internal
	return billingmeter.PendingSpend{}, connect.NewError(connect.CodeResourceExhausted, errors.New("Your organization has reached its daily inference spend limit"))
}
func TestExplainBillingDenial(t *testing.T) {
	s, src, p, ctx, from, to := explainServiceFixture()
	sink := &explainDenySink{}
	src.reg.Register(billing.Wrap(p, billing.Config{Meter: sink, Provenance: billingmeter.ProvenanceBYOK}))
	_, err := s.ExplainIssue(ctx, "fp", from, to)
	if connect.CodeOf(err) != connect.CodeResourceExhausted || !strings.Contains(err.Error(), "daily inference spend limit") || sink.internal || p.calls.Load() != 0 {
		t.Fatalf("error=%v internal=%v upstream calls=%d", err, sink.internal, p.calls.Load())
	}
}
