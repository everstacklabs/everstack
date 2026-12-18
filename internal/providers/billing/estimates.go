package billing

import (
	"strings"

	"github.com/everstacklabs/everstack/internal/billingmeter"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/services/catalog"
	"github.com/everstacklabs/everstack/internal/telemetry/metrics"
)

// defaultMaxOutputTokens is used when neither the request nor the catalog
// gives an output cap.
const defaultMaxOutputTokens = 4096

// estimateInput is the request shape the estimator prices.
type estimateInput struct {
	promptTokens    int
	maxOutputTokens int
}

// A provider can return a different model or a dated snapshot. Pin the
// catalog at dispatch, then look up the actual served model in that catalog.
type attemptRates struct {
	provider   string
	catalog    *catalog.Cache
	calculator *metrics.CostCalculator
	markup     float64
}

func (m *Middleware) captureRates() attemptRates {
	c := m.cfg.CatalogCache.Snapshot()
	markup := 1.0
	if m.debit {
		markup = m.cfg.Meter.Markup()
	}
	return attemptRates{provider: m.inner.Name(), catalog: c, calculator: metrics.NewCostCalculatorFromCache(c), markup: markup}
}

// estimateMicros is the marked-up reservation for one attempt: prompt tokens
// at the input rate plus the output cap at the output rate, times the
// rate-card markup from plans.json credit_pricing.inference_markup, applied
// once exactly as settle applies it. The headroom over the actual charge
// comes from max_tokens, not from a factor, so estimate_ratio centres near 1
// for calls that use their cap. The output cap is the request's max_tokens, else the catalog's
// max_output_tokens, else defaultMaxOutputTokens. 0 when unpriced.
func (r attemptRates) estimateMicros(model string, in estimateInput) (int64, bool) {
	maxOut := in.maxOutputTokens
	switch {
	case maxOut < 0:
		maxOut = 0 // no output tokens (embeddings)
	case maxOut == 0:
		maxOut = r.catalogMaxOutput(model)
	}
	cost, usd := r.calculator.QuoteUsage(r.provider, model, metrics.TokenUsage{Input: in.promptTokens, Output: maxOut})
	if !cost.Priceable {
		return 0, false
	}
	return billingmeter.QuoteMicros(usd, r.markup)
}

func (r attemptRates) catalogMaxOutput(model string) int {
	if def := r.catalogModel(model); def != nil && def.MaxOutputTokens > 0 {
		return def.MaxOutputTokens
	}
	return defaultMaxOutputTokens
}

// catalogModel supplies only caps and bounded labels. The calculator
// applies the stricter pricing rules when selecting a tariff.
func (r attemptRates) catalogModel(model string) *catalog.ModelDefinition {
	c := r.catalog
	if c == nil {
		return nil
	}
	def, ok := c.ResolveModel(r.provider, model)
	if !ok {
		return nil
	}
	return def
}

// modelLabel is the bounded metric label for model: the catalog entry's
// name, never the raw request string (prefix matching would let any caller
// mint label values).
func (r attemptRates) modelLabel(model string) string {
	if def := r.catalogModel(model); def != nil && def.Name != "" {
		return strings.ToLower(def.Name)
	}
	return "uncatalogued"
}

func chatEstimate(req gw.ChatCompletionRequest) estimateInput {
	maxOut := req.Sampling.MaxCompletionTokens
	if maxOut <= 0 {
		maxOut = req.Sampling.MaxTokens
	}
	return estimateInput{promptTokens: estimatePromptTokens(req), maxOutputTokens: maxOut}
}

func embedEstimate(req gw.EmbeddingsRequest) estimateInput {
	tokens := estimateTokens(len(req.Input))
	if tokens < 1 {
		tokens = 1
	}
	// Embeddings have no output tokens; a zero cap prices input only.
	return estimateInput{promptTokens: tokens, maxOutputTokens: -1}
}

// responsesEstimate counts text sizes already in memory (no serialization on
// the request goroutine): instructions, plus each input item's text with the
// same per-message overhead the chat estimate uses.
func responsesEstimate(req gw.CreateResponseRequest) estimateInput {
	chars := len(req.Instructions)
	for _, item := range req.Input {
		chars += 16 + len(item.ItemID)
		for _, part := range item.Content {
			if part.Text != nil {
				chars += len(*part.Text)
			}
		}
	}
	for _, tool := range req.Tools {
		chars += len(tool.Function.Name) + len(tool.Function.Description)
	}
	tokens := estimateTokens(chars)
	if tokens < 1 {
		tokens = 1
	}
	return estimateInput{promptTokens: tokens, maxOutputTokens: req.MaxOutputTokens}
}

// observeBYOKEstimate records the list-price estimator's error for one
// settled BYOK attempt: the estimate held in P over the attempt's settled
// list-price cost. >1 means P over-counted it (the source of pending_block).
func observeBYOKEstimate(modality string, estimate, actual int64) {
	if estimate <= 0 || actual <= 0 {
		return
	}
	byokEstimateRatio.WithLabelValues(strings.TrimSpace(modality)).Observe(float64(estimate) / float64(actual))
}

// observeEstimate records the estimator's error for one settled platform
// attempt: estimate / actual, both marked up. >1 means the reservation
// would have covered the call.
func observeEstimate(modality string, estimate, actual int64) {
	if estimate <= 0 || actual <= 0 {
		return
	}
	estimateRatio.WithLabelValues(strings.TrimSpace(modality)).Observe(float64(estimate) / float64(actual))
}
