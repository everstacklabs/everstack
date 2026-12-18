package billing

import (
	"context"
	"errors"
	"time"

	"github.com/everstacklabs/everstack/internal/billingmeter"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/google/uuid"
)

// Wrap preserves optional capabilities on local providers. Reject any other
// key source before inspecting the meter, even when the sink is unavailable.
func Wrap(inner gw.Provider, cfg Config) gw.Provider {
	if inner == nil {
		return nil
	}
	if cfg.Provenance != "" && cfg.Provenance != billingmeter.ProvenanceBYOK {
		return unavailableProvider{name: inner.Name()}
	}
	if !cfg.Counted() {
		return inner
	}
	m := &Middleware{inner: inner, cfg: cfg, now: func() time.Time { return time.Now().UTC() }, newID: uuid.NewString}
	if rp, ok := inner.(gw.ResponsesProvider); ok {
		return &byokResponsesMiddleware{&responsesMiddleware{Middleware: m, responses: rp}}
	}
	return &byokMiddleware{m}
}

type unavailableProvider struct{ name string }

var errUnsupportedKey = errors.New("this provider requires a locally configured key")

func (p unavailableProvider) Name() string            { return p.name }
func (unavailableProvider) SupportsModel(string) bool { return false }
func (unavailableProvider) Chat(context.Context, gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	return gw.ChatCompletionResponse{}, errUnsupportedKey
}
func (unavailableProvider) ChatStream(context.Context, gw.ChatCompletionRequest, func(gw.ChatResponseChunk) error) error {
	return errUnsupportedKey
}
func (unavailableProvider) Embed(context.Context, gw.EmbeddingsRequest) (gw.EmbeddingsResponse, error) {
	return gw.EmbeddingsResponse{}, errUnsupportedKey
}

func (m *Middleware) done(a *attempt) {
	if a == nil || !a.held {
		return
	}
	a.held = false
	if budget, ok := m.cfg.Meter.(spendBudget); ok {
		budget.ReleaseSpend(a.pending)
	}
	a.pending = billingmeter.PendingSpend{}
}
