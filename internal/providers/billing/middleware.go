package billing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/billingmeter"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/correlation"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/services/catalog"
	"github.com/everstacklabs/everstack/internal/telemetry/metrics"
)

type Sink interface {
	Active() bool
	Markup() float64
	ResolveOrg(ctx context.Context) (org string, ok bool, err error)
	Settle(ctx context.Context, u billingmeter.SettleUnit)
}

// Config is what a provider factory knows about billing at construction.
type Config struct {
	// Meter is the wallet sink. Nil or inactive means the provider is not
	// wrapped.
	Meter      Sink
	Provenance string
	// KeyID is the served provider_api_keys row, for attribution.
	KeyID string
	// CatalogCache prices the attempt. A platform provider without a catalog
	// cannot price anything and therefore serves nothing.
	CatalogCache *catalog.Cache
}

func (c Config) Metered() bool {
	return c.Provenance == billingmeter.ProvenancePlatform && c.Meter != nil && c.Meter.Active()
}

// UnpricedModelError is returned before dispatch when a platform provider
// is asked for a model the catalog cannot price. It is not retryable (the
// same model will not become priced on retry) and carries the typed reason
// the design names.
type UnpricedModelError struct {
	Provider string
	Model    string
}

// Reason is the machine-readable denial reason.
const ReasonUnpricedModel = "unpriced_model"

func (e *UnpricedModelError) Error() string {
	return fmt.Sprintf("%s: model %q on provider %q has no catalog price and cannot be served on a platform key", ReasonUnpricedModel, e.Model, e.Provider)
}

// ErrUnpricedModel matches any UnpricedModelError via errors.Is.
var ErrUnpricedModel = errors.New(ReasonUnpricedModel)

// Is lets errors.Is(err, ErrUnpricedModel) match.
func (e *UnpricedModelError) Is(target error) bool { return target == ErrUnpricedModel }

type Middleware struct {
	inner gw.Provider
	cfg   Config
	now   func() time.Time
	newID func() string
}

type responsesMiddleware struct {
	*Middleware
	responses gw.ResponsesProvider
}

// Name returns the wrapped provider's name.
func (m *Middleware) Name() string { return m.inner.Name() }

// SupportsModel delegates to the wrapped provider.
func (m *Middleware) SupportsModel(model string) bool { return m.inner.SupportsModel(model) }

// attempt is the per-settle-unit state minted at dispatch.
type attempt struct {
	id       string
	org      string
	modality string
	model    string
	internal bool
	// estimated marks a unit settled on the character estimate because
	// the provider reported no usage.
	estimated bool
}

// Chat meters one unary chat attempt.
func (m *Middleware) Chat(ctx context.Context, req gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	if err != nil {
	}
	resp, err := m.inner.Chat(ctx, req)
	if err != nil {
		return resp, err
	}
}

func (m *Middleware) ChatStream(ctx context.Context, req gw.ChatCompletionRequest, onChunk func(gw.ChatResponseChunk) error) error {
	if err != nil {
		return err
	}
	var usage *gw.Usage
	var model string
	outChars := 0
	switch {
	case usage != nil:
	case err == nil:
		in, out := estimatePromptTokens(req), estimateTokens(outChars)
		a.estimated = true
		usageEstimated.WithLabelValues(m.inner.Name(), a.modality).Inc()
	}
	return err
}

// Embed meters one embeddings attempt. Providers that report no usage are
// billed on the same character estimate the tracing layer attributes.
func (m *Middleware) Embed(ctx context.Context, req gw.EmbeddingsRequest) (gw.EmbeddingsResponse, error) {
	if err != nil {
		return gw.EmbeddingsResponse{}, err
	}
	resp, err := m.inner.Embed(ctx, req)
	if err != nil {
		return resp, err
	}
	if resp.Usage != nil {
	}
}

// CreateResponse meters one unary Responses API attempt.
func (m *responsesMiddleware) CreateResponse(ctx context.Context, req gw.CreateResponseRequest) (gw.CreateResponseResponse, error) {
	if err != nil {
		return gw.CreateResponseResponse{}, err
	}
	resp, err := m.responses.CreateResponse(ctx, req)
	if err != nil {
		return resp, err
	}
}

// CreateResponseStream meters one streaming Responses API attempt.
func (m *responsesMiddleware) CreateResponseStream(ctx context.Context, req gw.CreateResponseRequest, onChunk func(gw.CreateResponseResponse) error) error {
	if err != nil {
		return err
	}
	var usage *gw.ResponseUsage
	var model string
	err = m.responses.CreateResponseStream(ctx, req, func(resp gw.CreateResponseResponse) error {
		if resp.Model != "" {
			model = resp.Model
		}
		if resp.Usage != nil {
			u := *resp.Usage
			usage = &u
		}
		return onChunk(resp)
	})
	return err
}

// Character-based token estimate for streams that report no usage: about
// four characters per token, plus a small per-message overhead for roles and
// tool calls. The same heuristic as the agent runtime's EstimateTokens
// (internal/agents/runtime/token_counter.go), which this package cannot
// import.
const charsPerToken = 4

func estimateTokens(chars int) int {
	if chars <= 0 {
		return 0
	}
	return (chars + charsPerToken - 1) / charsPerToken
}

func messageChars(msg gw.Message) int {
	n := 0
	for _, part := range msg.Content {
		if part.Text != nil {
			n += len(*part.Text)
		}
	}
	for _, tc := range msg.ToolCalls {
		n += len(tc.Function.Name) + len(tc.Function.Arguments)
	}
	return n
}

func estimatePromptTokens(req gw.ChatCompletionRequest) int {
	chars := 0
	for _, msg := range req.Messages {
		chars += 16 + messageChars(msg)
		for range msg.ToolCalls {
			chars += 20
		}
	}
	for _, tool := range req.Tools {
		chars += len(tool.Function.Name) + len(tool.Function.Description)
		if len(tool.Function.Parameters) > 0 {
			if raw, err := json.Marshal(tool.Function.Parameters); err == nil {
				chars += len(raw)
			}
		}
	}
	tokens := estimateTokens(chars)
	if tokens < 1 {
		tokens = 1
	}
	return tokens
}
