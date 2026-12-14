package billing

import (
	"context"
	"math"

	"github.com/everstacklabs/everstack/internal/billingmeter"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/telemetry/metrics"
)

// BYOK optional modalities do not have reliable per-attempt pricing yet. Keep
// them available without a key budget, but never let capability discovery bypass
// a key's spend controls. Unsupported capabilities remain undiscoverable.
func (m *byokMiddleware) ResolveCapability(target any) (any, bool) {
	return m.resolveOptionalCapability(target)
}
func (m *byokResponsesMiddleware) ResolveCapability(target any) (any, bool) {
	return m.resolveOptionalCapability(target)
}
func (m *Middleware) resolveOptionalCapability(target any) (any, bool) {
	switch target.(type) {
	case *gw.AudioProvider:
		inner, ok := gw.UnwrapTo[gw.AudioProvider](m.inner)
		if !ok {
			return nil, true
		}
		return &audioSpendGuard{m: m, inner: inner}, true
	case *gw.ImageProvider:
		inner, ok := gw.UnwrapTo[gw.ImageProvider](m.inner)
		if !ok {
			return nil, true
		}
		return &imageSpendGuard{m: m, inner: inner}, true
	case *gw.ModerationProvider:
		inner, ok := gw.UnwrapTo[gw.ModerationProvider](m.inner)
		if !ok {
			return nil, true
		}
		return &moderationSpendGuard{m: m, inner: inner}, true
	case *gw.RerankProvider:
		inner, ok := gw.UnwrapTo[gw.RerankProvider](m.inner)
		if !ok {
			return nil, true
		}
		return &rerankSpendGuard{m: m, inner: inner}, true
	case *gw.VoiceEnroller:
		inner, ok := gw.UnwrapTo[gw.VoiceEnroller](m.inner)
		if !ok {
			return nil, true
		}
		return &voiceSpendGuard{m: m, inner: inner}, true
	default:
		return nil, false
	}
}

// runOptional preserves the spend gate for customer keys and links admission,
// completion and the usage observer with the same id. Even when a model also
// handles text, its text price cannot value an image, audio or search unit.
func runOptional[T any](ctx context.Context, m *Middleware, modality, model string, invoke func() (T, error)) (T, error) {
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	a := &attempt{id: m.newID(), modality: modality, model: model, internal: contextkeys.IsInternalCall(ctx), apiKeyID: contextkeys.GetAPIKeyID(ctx)}
	if budget, ok := m.cfg.Meter.(enforcingSpendBudget); ok && a.apiKeyID != "" {
		org, _, err := m.cfg.Meter.ResolveOrg(ctx)
		if err != nil {
			return zero, err
		}
		a.org = org
		a.pending, err = budget.AcquireSpend(ctx, billingmeter.SpendAttempt{
			AttemptID: a.id, OrgID: a.org, APIKeyID: a.apiKeyID, Internal: a.internal, Unpriced: true,
		})
		if err != nil {
			return zero, err
		}
		a.held = true
		defer m.done(a)
	}
	resp, err := invoke()
	served, usage := optionalUsage(resp)
	// An empty failure closes a durable hold at zero. A successful call with
	// no tokens still needs to appear in missing-price coverage.
	a.unpriced = err == nil || usage.Input > 0 || usage.Output > 0
	m.finishUnary(ctx, a, err, served, usage)
	return resp, err
}

// Only copy measured token counts. Other units are neither tokens nor USD.
// Rerank APIs may return the same usage under both tokens and billed_units.
func optionalUsage(resp any) (string, metrics.TokenUsage) {
	var model string
	var image *gw.ImageUsage
	var usage metrics.TokenUsage
	switch r := resp.(type) {
	case gw.ImageGenerationResponse:
		model, image = r.Model, r.Usage
	case gw.ImageEditResponse:
		model, image = r.Model, r.Usage
	case gw.ImageVariationResponse:
		model = r.Model
	case gw.ModerationResponse:
		model = r.Model
	case gw.RerankResponse:
		model = r.Model
		if meta := r.Meta; meta != nil {
			if t := meta.Tokens; t != nil {
				usage.Input, usage.Output = t.InputTokens, t.OutputTokens
			} else if b := meta.BilledUnits; b != nil {
				usage.Input, usage.Output = b.InputTokens, b.OutputTokens
			}
		}
	}
	if image != nil {
		usage.Input, usage.Output = image.InputTokens, image.OutputTokens
	}
	if !usage.Valid() || usage.Input > math.MaxInt-usage.Output ||
		(image != nil && image.TotalTokens != 0 && image.TotalTokens != usage.Input+usage.Output) {
		return model, metrics.TokenUsage{}
	}
	return model, usage
}

type audioSpendGuard struct {
	m     *Middleware
	inner gw.AudioProvider
}

func (g *audioSpendGuard) Speech(ctx context.Context, req gw.SpeechRequest) (gw.SpeechResponse, error) {
	return runOptional(ctx, g.m, billingmeter.MetricAudioOutput, req.Model, func() (gw.SpeechResponse, error) {
		return g.inner.Speech(ctx, req)
	})
}
func (g *audioSpendGuard) Transcribe(ctx context.Context, req gw.TranscriptionRequest) (gw.TranscriptionResponse, error) {
	return runOptional(ctx, g.m, billingmeter.MetricAudioInput, req.Model, func() (gw.TranscriptionResponse, error) {
		return g.inner.Transcribe(ctx, req)
	})
}
func (g *audioSpendGuard) Translate(ctx context.Context, req gw.TranslationRequest) (gw.TranslationResponse, error) {
	return runOptional(ctx, g.m, billingmeter.MetricAudioInput, req.Model, func() (gw.TranslationResponse, error) {
		return g.inner.Translate(ctx, req)
	})
}

type imageSpendGuard struct {
	m     *Middleware
	inner gw.ImageProvider
}

func (g *imageSpendGuard) GenerateImage(ctx context.Context, req gw.ImageGenerationRequest) (gw.ImageGenerationResponse, error) {
	return runOptional(ctx, g.m, billingmeter.MetricImage, req.Model, func() (gw.ImageGenerationResponse, error) {
		return g.inner.GenerateImage(ctx, req)
	})
}
func (g *imageSpendGuard) EditImage(ctx context.Context, req gw.ImageEditRequest) (gw.ImageEditResponse, error) {
	return runOptional(ctx, g.m, billingmeter.MetricImage, req.Model, func() (gw.ImageEditResponse, error) {
		return g.inner.EditImage(ctx, req)
	})
}
func (g *imageSpendGuard) CreateImageVariation(ctx context.Context, req gw.ImageVariationRequest) (gw.ImageVariationResponse, error) {
	return runOptional(ctx, g.m, billingmeter.MetricImage, req.Model, func() (gw.ImageVariationResponse, error) {
		return g.inner.CreateImageVariation(ctx, req)
	})
}

type moderationSpendGuard struct {
	m     *Middleware
	inner gw.ModerationProvider
}

func (g *moderationSpendGuard) Moderate(ctx context.Context, req gw.ModerationRequest) (gw.ModerationResponse, error) {
	return runOptional(ctx, g.m, billingmeter.MetricModeration, req.Model, func() (gw.ModerationResponse, error) {
		return g.inner.Moderate(ctx, req)
	})
}

type rerankSpendGuard struct {
	m     *Middleware
	inner gw.RerankProvider
}

func (g *rerankSpendGuard) Rerank(ctx context.Context, req gw.RerankRequest) (gw.RerankResponse, error) {
	return runOptional(ctx, g.m, billingmeter.MetricRerank, req.Model, func() (gw.RerankResponse, error) {
		return g.inner.Rerank(ctx, req)
	})
}

type voiceSpendGuard struct {
	m     *Middleware
	inner gw.VoiceEnroller
}

func (g *voiceSpendGuard) EnrollVoice(ctx context.Context, audio []byte, text, model, name string) (string, error) {
	return runOptional(ctx, g.m, billingmeter.MetricAudioInput, model, func() (string, error) {
		return g.inner.EnrollVoice(ctx, audio, text, model, name)
	})
}
