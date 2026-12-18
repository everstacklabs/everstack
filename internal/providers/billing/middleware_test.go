package billing

import (
	"context"
	"strings"
	"sync"
	"testing"

	dto "github.com/prometheus/client_model/go"

	"github.com/everstacklabs/everstack/internal/billingmeter"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/correlation"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/services/catalog"
)

const testMarkup = 1.25

const testCatalogYAML = `
providers:
  fake:
    name: fake
    models:
      - name: priced-1
        input_cost_per_1k: 0.010
        output_cost_per_1k: 0.030
        capabilities: [chat]
        status: available
      - name: priced-embed
        input_cost_per_1k: 0.002
        output_cost_per_1k: 0
        capabilities: [embeddings]
        status: available
      - name: zero-rate
        input_cost_per_1k: 0
        output_cost_per_1k: 0
        capabilities: [chat]
        status: available
`

func testCatalog(t *testing.T) *catalog.Cache {
	t.Helper()
	c := catalog.NewCache()
	if err := c.Load([]byte(testCatalogYAML), []byte("providers: {}\n")); err != nil {
		t.Fatalf("load catalog: %v", err)
	}
	return c
}

// fakeSink records every settle unit; org resolution is a fixed map.
type fakeSink struct {
	mu      sync.Mutex
	units   []billingmeter.SettleUnit
	counts  map[string]billingmeter.UsageDelta
	orgs    map[string]string
	resolve int
	err     error
	markup  float64
	active  bool
	// ctxErrs records ctx.Err() at every ResolveOrg and Settle call, so a
	// test can prove settles run on a context detached from the request.
	ctxErrs []error
	admits  []billingmeter.AdmissionRequest
}

func newSink() *fakeSink {
	return &fakeSink{orgs: map[string]string{"tenant-a": "org-a"}, markup: testMarkup, active: true}
}
func (s *fakeSink) Active() bool    { return s.active }
func (s *fakeSink) Markup() float64 { return s.markup }
func (s *fakeSink) ResolveOrg(ctx context.Context) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resolve++
	s.ctxErrs = append(s.ctxErrs, ctx.Err())
	if s.err != nil {
		return "", false, s.err
	}
	org, ok := s.orgs[contextkeys.ExtractTenantID(ctx)]
	return org, ok, nil
}
func (s *fakeSink) Settle(ctx context.Context, u billingmeter.SettleUnit) {
	s.mu.Lock()
	s.ctxErrs = append(s.ctxErrs, ctx.Err())
	s.units = append(s.units, u)
	s.mu.Unlock()
}
func (s *fakeSink) CountUsage(org string, d billingmeter.UsageDelta) {
	s.mu.Lock()
	if s.counts == nil {
		s.counts = map[string]billingmeter.UsageDelta{}
	}
	c := s.counts[org]
	c.Requests += d.Requests
	c.InputTokens += d.InputTokens
	c.OutputTokens += d.OutputTokens
	s.counts[org] = c
	s.mu.Unlock()
}
func (s *fakeSink) ShadowAdmit(req billingmeter.AdmissionRequest) {
	s.mu.Lock()
	s.admits = append(s.admits, req)
	s.mu.Unlock()
}
func (s *fakeSink) admitted() []billingmeter.AdmissionRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]billingmeter.AdmissionRequest(nil), s.admits...)
}
func (s *fakeSink) counted(org string) billingmeter.UsageDelta {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.counts[org]
}
func (s *fakeSink) settled() []billingmeter.SettleUnit {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]billingmeter.SettleUnit(nil), s.units...)
}

// fakeProvider is a base provider that reports fixed usage.
type fakeProvider struct {
	calls     int
	err       error
	respModel string
	usage     gw.Usage
}

func (p *fakeProvider) Name() string              { return "fake" }
func (p *fakeProvider) SupportsModel(string) bool { return true }
func (p *fakeProvider) Chat(ctx context.Context, req gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	p.calls++
	if p.err != nil {
		return gw.ChatCompletionResponse{}, p.err
	}
	model := p.respModel
	if model == "" {
		model = req.Model
	}
	return gw.ChatCompletionResponse{Model: model, Usage: p.usage}, nil
}
func (p *fakeProvider) ChatStream(ctx context.Context, req gw.ChatCompletionRequest, onChunk func(gw.ChatResponseChunk) error) error {
	p.calls++
	if err := onChunk(gw.ChatResponseChunk{Model: req.Model}); err != nil {
		return err
	}
	u := p.usage
	if err := onChunk(gw.ChatResponseChunk{Usage: &u}); err != nil {
		return err
	}
	return p.err
}
func (p *fakeProvider) Embed(ctx context.Context, req gw.EmbeddingsRequest) (gw.EmbeddingsResponse, error) {
	p.calls++
	if p.err != nil {
		return gw.EmbeddingsResponse{}, p.err
	}
	return gw.EmbeddingsResponse{Usage: &gw.Usage{PromptTokens: p.usage.PromptTokens, TotalTokens: p.usage.PromptTokens}}, nil
}

// fakeResponsesProvider adds the Responses API.
type fakeResponsesProvider struct {
	*fakeProvider
	rusage gw.ResponseUsage
}

func (p *fakeResponsesProvider) CreateResponse(ctx context.Context, req gw.CreateResponseRequest) (gw.CreateResponseResponse, error) {
	p.calls++
	u := p.rusage
	return gw.CreateResponseResponse{ID: "resp_1", Model: req.Model, Usage: &u}, nil
}
func (p *fakeResponsesProvider) CreateResponseStream(ctx context.Context, req gw.CreateResponseRequest, onChunk func(gw.CreateResponseResponse) error) error {
	p.calls++
	u := p.rusage
	return onChunk(gw.CreateResponseResponse{ID: "resp_1", Model: req.Model, Usage: &u})
}

func tenantCtx(tenant string) context.Context {
	return correlation.WithCorrelationID(contextkeys.WithTenantID(context.Background(), tenant), "corr-1")
}

type noUsageChatStream struct{ *fakeProvider }

func (p *noUsageChatStream) ChatStream(ctx context.Context, req gw.ChatCompletionRequest, onChunk func(gw.ChatResponseChunk) error) error {
	p.calls++
	out := strings.Repeat("o", 400) // 100 estimated output tokens
	msg := gw.NewMessage(gw.RoleAssistant, gw.Text(out))
	msg.ToolCalls = []gw.ToolCall{{Function: gw.ToolCallFunction{Name: "", Arguments: strings.Repeat("a", 40)}}} // +10
	return onChunk(gw.ChatResponseChunk{Model: req.Model, Choices: []gw.ChoiceDelta{{Delta: msg}}})
}

// A platform stream that ends cleanly without a usage chunk is not free: it
// is settled on a character estimate (prompt plus streamed output, ~4
// characters per token), marked estimated, counted and logged. Streams that
// end abnormally after content are covered in aborted_stream_test.go.
func counterValue(c interface{ Write(*dto.Metric) error }) float64 {
	m := &dto.Metric{}
	if err := c.Write(m); err != nil {
		return -1
	}
	return m.GetCounter().GetValue()
}

// BYOK attempts are counted on the display counters and recorded as
// attempts, but never priced, never refused and never charged.
func TestBYOKCountedNeverDebited(t *testing.T) {
	sink := newSink()
	inner := &fakeProvider{usage: gw.Usage{PromptTokens: 120, CompletionTokens: 30}}
	p := Wrap(inner, Config{Meter: sink, Provenance: billingmeter.ProvenanceBYOK, CatalogCache: testCatalog(t)})
	ctx := tenantCtx("tenant-a")
	if _, err := p.Chat(ctx, gw.ChatCompletionRequest{Model: "not-in-catalog"}); err != nil {
		t.Fatalf("BYOK must serve any model: %v", err)
	}
	if err := p.ChatStream(ctx, gw.ChatCompletionRequest{Model: "priced-1"}, func(gw.ChatResponseChunk) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Embed(ctx, gw.EmbeddingsRequest{Model: "priced-embed", Input: "x"}); err != nil {
		t.Fatal(err)
	}
	// Recorded as attempts for display, never charged.
	if units := sink.settled(); len(units) != 3 || len(chargedUnits(units)) != 0 {
		t.Fatalf("BYOK attempts must be recorded and never charged: %+v", units)
	}
	for _, u := range sink.settled() {
		if u.Attempt == nil || u.Attempt.Provenance != billingmeter.ProvenanceBYOK || u.Metadata[billingmeter.MetaCatalogUSD] != nil {
			t.Fatalf("BYOK record must say byok and carry no price: %+v", u)
		}
	}
	got := sink.counted("org-a")
	if got.Requests != 3 || got.InputTokens != 120+120+120 || got.OutputTokens != 30+30 {
		t.Fatalf("BYOK counts = %+v", got)
	}
	// Two tenants of different organizations count into different rows.
	sink.orgs["tenant-b"] = "org-b"
	if _, err := p.Chat(tenantCtx("tenant-b"), gw.ChatCompletionRequest{Model: "priced-1"}); err != nil {
		t.Fatal(err)
	}
	if got := sink.counted("org-b"); got.Requests != 1 {
		t.Fatalf("org-b counts = %+v", got)
	}
	// BYOK with Responses keeps the Responses API and stays see-through.
	rp := Wrap(&fakeResponsesProvider{fakeProvider: &fakeProvider{}, rusage: gw.ResponseUsage{InputTokens: 7, OutputTokens: 3}},
		Config{Meter: sink, Provenance: billingmeter.ProvenanceBYOK})
	if _, ok := rp.(gw.ResponsesProvider); !ok {
		t.Fatal("BYOK Responses wrapper must expose the Responses API")
	}
	if _, ok := rp.(gw.Unwrapper); !ok {
		t.Fatal("BYOK Responses wrapper must be see-through")
	}
	if _, err := rp.(gw.ResponsesProvider).CreateResponse(tenantCtx("tenant-b"), gw.CreateResponseRequest{Model: "anything"}); err != nil {
		t.Fatal(err)
	}
	if got := sink.counted("org-b"); got.Requests != 2 || got.InputTokens != 127 || got.OutputTokens != 33 {
		t.Fatalf("responses not counted: %+v", got)
	}
}

type noUsageStream struct{ *fakeProvider }

func (p *noUsageStream) ChatStream(ctx context.Context, req gw.ChatCompletionRequest, onChunk func(gw.ChatResponseChunk) error) error {
	return onChunk(gw.ChatResponseChunk{Model: req.Model})
}

// A served BYOK stream whose provider never reports usage is still one
// request on the display counters, with no tokens: the character estimate
// is its spend estimate on the attempt record only, never display or limit
// volume. It is never debited.
func TestStreamWithoutUsageCountsRequest(t *testing.T) {
	sink := newSink()
	for i := 0; i < 2; i++ {
		prov := billingmeter.ProvenanceBYOK
		p := Wrap(&noUsageStream{&fakeProvider{}}, Config{Meter: sink, Provenance: prov, CatalogCache: testCatalog(t)})
		if err := p.ChatStream(tenantCtx("tenant-a"), gw.ChatCompletionRequest{Model: "priced-1"}, func(gw.ChatResponseChunk) error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	if got := sink.counted("org-a"); got.Requests != 2 || got.InputTokens != 0 || got.OutputTokens != 0 {
		t.Fatalf("counts = %+v", got)
	}
	if len(chargedUnits(sink.settled())) != 0 {
		t.Fatal("no tokens, no debit")
	}
}

func chargedUnits(units []billingmeter.SettleUnit) []billingmeter.SettleUnit {
	var out []billingmeter.SettleUnit
	for _, u := range units {
		if u.Micros > 0 {
			out = append(out, u)
		}
	}
	return out
}
