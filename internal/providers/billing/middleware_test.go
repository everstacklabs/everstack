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
	orgs    map[string]string
	resolve int
	err     error
	markup  float64
	active  bool
}

func newSink() *fakeSink {
}
func (s *fakeSink) Active() bool    { return s.active }
func (s *fakeSink) Markup() float64 { return s.markup }
func (s *fakeSink) ResolveOrg(ctx context.Context) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resolve++
	if s.err != nil {
		return "", false, s.err
	}
	org, ok := s.orgs[contextkeys.ExtractTenantID(ctx)]
	return org, ok, nil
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

func counterValue(c interface{ Write(*dto.Metric) error }) float64 {
	m := &dto.Metric{}
	if err := c.Write(m); err != nil {
		return -1
	}
	return m.GetCounter().GetValue()
}
