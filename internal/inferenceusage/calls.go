// Package inferenceusage records the evidence for model work performed within
// a request, agent turn or workflow. Amounts are catalog estimates before
// markup. Wallet accounting stays exclusively in the provider middleware.
package inferenceusage

import (
	"cmp"
	"context"
	"math"
	"sync"

	"github.com/everstacklabs/everstack/internal/billingmeter"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/telemetry/metrics"
	"github.com/everstacklabs/everstack/internal/telemetry/modelusage"
	"github.com/google/uuid"
)

const (
	SourceSettlement = "catalog.settlement"
	SourceCatalog    = "catalog.native"
	SourceCache      = "gateway.cache"
	SourceUnknown    = "unpriced"
)

// Call is captured at dispatch completion. ID is the settlement ID where
// available. Never use an upstream response ID as the key, since providers
// can reuse IDs and a cached response retains the original ID.
type Call struct {
	ID           string  `json:"id"`
	Provider     string  `json:"provider,omitempty"`
	Model        string  `json:"model,omitempty"`
	PricedModel  string  `json:"priced_model,omitempty"`
	RateVersion  string  `json:"rate_version,omitempty"`
	Source       string  `json:"source"`
	Provenance   string  `json:"provenance,omitempty"`
	Modality     string  `json:"modality,omitempty"`
	Reason       string  `json:"reason,omitempty"`
	Internal     bool    `json:"internal,omitempty"`
	Estimated    bool    `json:"usage_estimated,omitempty"`
	Input        int     `json:"input_tokens"`
	Output       int     `json:"output_tokens"`
	CacheRead    int     `json:"cache_read_tokens,omitempty"`
	CacheWrite   int     `json:"cache_write_tokens,omitempty"`
	CacheWrite1h int     `json:"cache_write_1h_tokens,omitempty"`
	InputUSD     float64 `json:"input_usd,omitempty"`
	OutputUSD    float64 `json:"output_usd,omitempty"`
	USD          float64 `json:"estimated_usd,omitempty"`
	// AvoidedUSD is the value of a gateway cache hit at execution time.
	// It must never contribute to provider spend, charges or spend limits.
	AvoidedUSD float64 `json:"avoided_usd,omitempty"`
}

func (c Call) Tokens() metrics.TokenUsage {
	return metrics.TokenUsage{Input: c.Input, Output: c.Output, CacheRead: c.CacheRead, CacheWrite: c.CacheWrite, CacheWrite1h: c.CacheWrite1h}
}

func (c Call) Priceable() bool {
	if !c.Tokens().Valid() {
		return false
	}
	if c.Source == SourceCache {
		return c.USD == 0
	}
	return (c.Source == SourceSettlement || c.Source == SourceCatalog) && c.USD > 0 && !math.IsInf(c.USD, 0)
}

func (c Call) Cost() metrics.CostDetails {
	cost := metrics.CostDetails{InputTokens: c.Input, OutputTokens: c.Output, CachedTokens: c.CacheRead + c.CacheWrite, PricingModel: "unknown"}
	if !c.Priceable() {
		return cost
	}
	cost.Priceable = true
	cost.PricingModel = "pay_per_token"
	if c.Source == SourceCache {
		cost.PricingModel = "cached"
	}
	cost.EstimatedUSD, cost.InputCost, cost.OutputCost = c.USD, c.InputUSD, c.OutputUSD
	cost.ResolvedProvider, cost.ResolvedModel, cost.RateVersion = c.Provider, c.PricedModel, c.RateVersion
	return cost
}

func FromSettlement(u billingmeter.SettledUsage) Call {
	c := Call{ID: u.AttemptID, Provider: u.Provider, Model: u.Model, PricedModel: u.PricedModel, RateVersion: u.RateVersion,
		Source: SourceSettlement, Provenance: u.Provenance, Modality: u.Modality, Internal: u.Internal, Estimated: u.Estimated,
		Input: u.InputTokens, Output: u.OutputTokens, CacheRead: u.CacheReadTokens, CacheWrite: u.CacheWriteTokens, CacheWrite1h: u.CacheWrite1hTokens,
		InputUSD: u.InputUSD, OutputUSD: u.OutputUSD, USD: u.CatalogUSD}
	switch u.Kind {
	case billingmeter.KindFallback:
		c.Reason = "fallback"
	case billingmeter.KindRetry:
		c.Reason = "retry"
	case billingmeter.KindPlatformRetry:
		c.Reason = "platform_retry"
	default:
		c.Reason = "primary"
	}
	if !u.Priceable {
		c.Source = SourceUnknown
	}
	return c
}

// FromUsage covers providers without a meter, including self-hosted routes.
// Resolve at execution time, never against an agent's later configuration.
func FromUsage(provider, model string, tokens metrics.TokenUsage, cacheHit bool) Call {
	return fromUsage(provider, model, tokens, cacheHit, metrics.CalculateUsageCost(provider, model, tokens))
}

// FromUsage applies the rate table captured before a provider call, even
// when the response is partial or the final model differs from the request.
func (r *Recorder) FromUsage(provider, model string, tokens metrics.TokenUsage, cacheHit bool) Call {
	return fromUsage(provider, model, tokens, cacheHit, r.CatalogCost(provider, model, tokens))
}

func (r *Recorder) CatalogCost(provider, model string, tokens metrics.TokenUsage) metrics.CostDetails {
	if r == nil || r.prices == nil {
		return metrics.CalculateUsageCost(provider, model, tokens)
	}
	return r.prices.CalculateUsageCost(provider, model, tokens)
}

func fromUsage(provider, model string, tokens metrics.TokenUsage, cacheHit bool, cost metrics.CostDetails) Call {
	c := Call{ID: uuid.NewString(), Provider: provider, Model: model, Source: SourceUnknown, Reason: "primary",
		Input: tokens.Input, Output: tokens.Output, CacheRead: tokens.CacheRead, CacheWrite: tokens.CacheWrite, CacheWrite1h: tokens.CacheWrite1h}
	if cost.Priceable && cost.EstimatedUSD > 0 {
		c.Provider = cmp.Or(provider, cost.ResolvedProvider)
		c.PricedModel, c.RateVersion = cost.ResolvedModel, cost.RateVersion
		if cacheHit {
			c.AvoidedUSD = cost.EstimatedUSD
		} else {
			c.Source = SourceCatalog
			c.USD, c.InputUSD, c.OutputUSD = cost.EstimatedUSD, cost.InputCost+cost.CachedCost, cost.OutputCost
		}
	}
	if cacheHit {
		c.Source = SourceCache
		c.Reason = "cache_hit"
	}
	return c
}

// Capture observes a single provider dispatch. The settlement is authoritative
// when present, even if the reported stream is empty or interrupted.
func Capture(ctx context.Context) (context.Context, *Recorder) {
	return capture(ctx, metrics.GlobalCostSnapshot())
}

// CaptureWithCalculator uses the provider's own catalog for trace pricing.
// A provider with no catalog must not inherit unrelated global prices.
func CaptureWithCalculator(ctx context.Context, cc *metrics.CostCalculator) (context.Context, *Recorder) {
	return capture(ctx, cc.Snapshot())
}

func capture(ctx context.Context, prices *metrics.CostCalculator) (context.Context, *Recorder) {
	r := &Recorder{prices: prices}
	return billingmeter.WithSettleObserver(ctx, func(u billingmeter.SettledUsage) { r.Add(FromSettlement(u)) }), r
}

// FinishChat uses the response only if no corresponding meter ran. An
// internal summary can settle even when the outer call uses an unmetered
// provider. Preserve both in that case.
func (r *Recorder) FinishChat(provider, model string, usage *gw.Usage, hit bool) []Call {
	calls := r.Calls()
	for _, c := range calls {
		if !c.Internal || (provider == c.Provider && model == c.Model && usage != nil && c.Tokens() == modelusage.FromChat(usage)) {
			return calls
		}
	}
	if hit || (usage != nil && (usage.PromptTokens != 0 || usage.CompletionTokens != 0 || usage.TotalTokens != 0)) {
		if usage != nil {
			provider = cmp.Or(usage.Provider, provider)
		}
		c := r.FromUsage(provider, model, modelusage.FromChat(usage), hit)
		c.Estimated = usage != nil && usage.Estimated
		c.Modality = billingmeter.MetricChat
		calls = append(calls, c)
	}
	return calls
}

// Recorder can be shared by parallel workflow branches. Replayed settlements
// and calls observed by nested handlers share one ID.
type Recorder struct {
	prices *metrics.CostCalculator
	mu     sync.Mutex
	calls  []Call
	seen   map[string]struct{}
}

func (r *Recorder) Add(calls ...Call) {
	if len(calls) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.seen == nil {
		r.seen = make(map[string]struct{})
	}
	for _, c := range calls {
		if c.ID == "" {
			c.ID = uuid.NewString()
		}
		if _, exists := r.seen[c.ID]; exists {
			continue
		}
		r.seen[c.ID] = struct{}{}
		r.calls = append(r.calls, c)
	}
}

func (r *Recorder) Calls() []Call {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Call(nil), r.calls...)
}

type Total struct {
	Input, Output, CacheRead, CacheWrite, CacheWrite1h int
	USD, InputUSD, OutputUSD                           float64
	Unpriced                                           int
}

// Sum uses per-call prices. Context thresholds and rounding must never be
// applied a second time to the aggregate.
func Sum(calls []Call) Total {
	var t Total
	for _, c := range calls {
		if !c.Tokens().Valid() {
			t.Unpriced++
			continue
		}
		t.Input += c.Input
		t.Output += c.Output
		t.CacheRead += c.CacheRead
		t.CacheWrite += c.CacheWrite
		t.CacheWrite1h += c.CacheWrite1h
		if c.Priceable() {
			t.USD += c.USD
			t.InputUSD += c.InputUSD
			t.OutputUSD += c.OutputUSD
		} else {
			t.Unpriced++
		}
	}
	return t
}

// Identity describes what was actually delivered. Do not label a turn
// containing several different products with just its last successful one.
func Identity(calls []Call) (provider, model string) {
	for i, c := range calls {
		if i == 0 {
			provider, model = c.Provider, c.Model
			continue
		}
		if provider != c.Provider {
			provider = "mixed"
		}
		if model != c.Model {
			model = "mixed"
		}
	}
	return provider, model
}

// PricingStatus distinguishes free usage from a missing estimate. Older
// turns can have token counts but no provider evidence at all.
func (t Total) PricingStatus() string {
	if t.Unpriced > 0 {
		if t.USD > 0 {
			return "partial"
		}
		return "unpriced"
	}
	if t.Input+t.Output == 0 {
		return "no_usage"
	}
	if t.USD == 0 {
		return "cached"
	}
	return "priced"
}

// Len and Since let a sequential workflow identify the calls made by
// one node, including parallel child runs that have already joined.
func (r *Recorder) Len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.calls)
}

func (r *Recorder) Since(offset int) []Call {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Call(nil), r.calls[offset:]...)
}
