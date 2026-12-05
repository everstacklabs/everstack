package billing

import (
	"context"
	"github.com/everstacklabs/everstack/internal/billingmeter"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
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

func (m *Middleware) checkUnmeteredCapability(ctx context.Context) error {
	key := contextkeys.GetAPIKeyID(ctx)
	budget, ok := m.cfg.Meter.(enforcingSpendBudget)
	if key == "" || !ok {
		return nil
	}
	org, _, err := m.cfg.Meter.ResolveOrg(ctx)
	if err != nil {
		return err
	}
	hold, err := budget.AcquireSpend(ctx, billingmeter.SpendAttempt{OrgID: org, APIKeyID: key, Internal: contextkeys.IsInternalCall(ctx), Unpriced: true})
	budget.ReleaseSpend(hold)
	return err
}

type audioSpendGuard struct {
	m     *Middleware
	inner gw.AudioProvider
}

func (g *audioSpendGuard) Speech(ctx context.Context, req gw.SpeechRequest) (gw.SpeechResponse, error) {
	if err := g.m.checkUnmeteredCapability(ctx); err != nil {
		return gw.SpeechResponse{}, err
	}
	return g.inner.Speech(ctx, req)
}
func (g *audioSpendGuard) Transcribe(ctx context.Context, req gw.TranscriptionRequest) (gw.TranscriptionResponse, error) {
	if err := g.m.checkUnmeteredCapability(ctx); err != nil {
		return gw.TranscriptionResponse{}, err
	}
	return g.inner.Transcribe(ctx, req)
}
func (g *audioSpendGuard) Translate(ctx context.Context, req gw.TranslationRequest) (gw.TranslationResponse, error) {
	if err := g.m.checkUnmeteredCapability(ctx); err != nil {
		return gw.TranslationResponse{}, err
	}
	return g.inner.Translate(ctx, req)
}

type imageSpendGuard struct {
	m     *Middleware
	inner gw.ImageProvider
}

func (g *imageSpendGuard) GenerateImage(ctx context.Context, req gw.ImageGenerationRequest) (gw.ImageGenerationResponse, error) {
	if err := g.m.checkUnmeteredCapability(ctx); err != nil {
		return gw.ImageGenerationResponse{}, err
	}
	return g.inner.GenerateImage(ctx, req)
}
func (g *imageSpendGuard) EditImage(ctx context.Context, req gw.ImageEditRequest) (gw.ImageEditResponse, error) {
	if err := g.m.checkUnmeteredCapability(ctx); err != nil {
		return gw.ImageEditResponse{}, err
	}
	return g.inner.EditImage(ctx, req)
}
func (g *imageSpendGuard) CreateImageVariation(ctx context.Context, req gw.ImageVariationRequest) (gw.ImageVariationResponse, error) {
	if err := g.m.checkUnmeteredCapability(ctx); err != nil {
		return gw.ImageVariationResponse{}, err
	}
	return g.inner.CreateImageVariation(ctx, req)
}

type moderationSpendGuard struct {
	m     *Middleware
	inner gw.ModerationProvider
}

func (g *moderationSpendGuard) Moderate(ctx context.Context, req gw.ModerationRequest) (gw.ModerationResponse, error) {
	if err := g.m.checkUnmeteredCapability(ctx); err != nil {
		return gw.ModerationResponse{}, err
	}
	return g.inner.Moderate(ctx, req)
}

type rerankSpendGuard struct {
	m     *Middleware
	inner gw.RerankProvider
}

func (g *rerankSpendGuard) Rerank(ctx context.Context, req gw.RerankRequest) (gw.RerankResponse, error) {
	if err := g.m.checkUnmeteredCapability(ctx); err != nil {
		return gw.RerankResponse{}, err
	}
	return g.inner.Rerank(ctx, req)
}

type voiceSpendGuard struct {
	m     *Middleware
	inner gw.VoiceEnroller
}

func (g *voiceSpendGuard) EnrollVoice(ctx context.Context, audio []byte, text, model, name string) (string, error) {
	if err := g.m.checkUnmeteredCapability(ctx); err != nil {
		return "", err
	}
	return g.inner.EnrollVoice(ctx, audio, text, model, name)
}
