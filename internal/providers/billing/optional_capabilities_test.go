package billing

import (
	"context"
	"math"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"

	"github.com/everstacklabs/everstack/internal/billingmeter"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/providers/tracing"
)

type optionalProvider struct{ *fakeResponsesProvider }

func (p *optionalProvider) Speech(context.Context, gw.SpeechRequest) (gw.SpeechResponse, error) {
	p.calls++
	return gw.SpeechResponse{}, nil
}
func (p *optionalProvider) Transcribe(context.Context, gw.TranscriptionRequest) (gw.TranscriptionResponse, error) {
	p.calls++
	return gw.TranscriptionResponse{}, nil
}
func (p *optionalProvider) Translate(context.Context, gw.TranslationRequest) (gw.TranslationResponse, error) {
	p.calls++
	return gw.TranslationResponse{}, nil
}
func (p *optionalProvider) GenerateImage(context.Context, gw.ImageGenerationRequest) (gw.ImageGenerationResponse, error) {
	p.calls++
	return gw.ImageGenerationResponse{}, nil
}
func (p *optionalProvider) EditImage(context.Context, gw.ImageEditRequest) (gw.ImageEditResponse, error) {
	p.calls++
	return gw.ImageEditResponse{}, nil
}
func (p *optionalProvider) CreateImageVariation(context.Context, gw.ImageVariationRequest) (gw.ImageVariationResponse, error) {
	p.calls++
	return gw.ImageVariationResponse{}, nil
}
func (p *optionalProvider) Moderate(context.Context, gw.ModerationRequest) (gw.ModerationResponse, error) {
	p.calls++
	return gw.ModerationResponse{}, nil
}
func (p *optionalProvider) Rerank(context.Context, gw.RerankRequest) (gw.RerankResponse, error) {
	p.calls++
	return gw.RerankResponse{}, nil
}
func (p *optionalProvider) EnrollVoice(context.Context, []byte, string, string, string) (string, error) {
	p.calls++
	return "voice", nil
}
func TestOptionalCapabilitiesCannotBypassKeySpend(t *testing.T) {
	for _, responses := range []bool{false, true} {
		sink := &enforcingKeySink{budgetSink: &budgetSink{fakeSink: newSink()}}
		inner := &optionalProvider{&fakeResponsesProvider{fakeProvider: &fakeProvider{}}}
		var p gw.Provider = inner
		// Exercise both BYOK wrapper variants.
		if !responses {
			p = optionalWithoutResponses{inner}
		}
		wrapped := tracing.NewMiddleware(Wrap(p, byokCfg(sink, attributionCatalog(t))))
		ctx := keyCtx("limited-key")
		calls := []func(context.Context) error{
			func(ctx context.Context) error {
				cap, ok := gw.UnwrapTo[gw.AudioProvider](wrapped)
				if !ok {
					t.Fatal("missing AudioProvider")
				}
				_, err := cap.Speech(ctx, gw.SpeechRequest{})
				return err
			},
			func(ctx context.Context) error {
				cap, ok := gw.UnwrapTo[gw.AudioProvider](wrapped)
				if !ok {
					t.Fatal("missing AudioProvider")
				}
				_, err := cap.Transcribe(ctx, gw.TranscriptionRequest{})
				return err
			},
			func(ctx context.Context) error {
				cap, ok := gw.UnwrapTo[gw.AudioProvider](wrapped)
				if !ok {
					t.Fatal("missing AudioProvider")
				}
				_, err := cap.Translate(ctx, gw.TranslationRequest{})
				return err
			},
			func(ctx context.Context) error {
				cap, ok := gw.UnwrapTo[gw.ImageProvider](wrapped)
				if !ok {
					t.Fatal("missing ImageProvider")
				}
				_, err := cap.GenerateImage(ctx, gw.ImageGenerationRequest{})
				return err
			},
			func(ctx context.Context) error {
				cap, ok := gw.UnwrapTo[gw.ImageProvider](wrapped)
				if !ok {
					t.Fatal("missing ImageProvider")
				}
				_, err := cap.EditImage(ctx, gw.ImageEditRequest{})
				return err
			},
			func(ctx context.Context) error {
				cap, ok := gw.UnwrapTo[gw.ImageProvider](wrapped)
				if !ok {
					t.Fatal("missing ImageProvider")
				}
				_, err := cap.CreateImageVariation(ctx, gw.ImageVariationRequest{})
				return err
			},
			func(ctx context.Context) error {
				cap, ok := gw.UnwrapTo[gw.ModerationProvider](wrapped)
				if !ok {
					t.Fatal("missing ModerationProvider")
				}
				_, err := cap.Moderate(ctx, gw.ModerationRequest{})
				return err
			},
			func(ctx context.Context) error {
				cap, ok := gw.UnwrapTo[gw.RerankProvider](wrapped)
				if !ok {
					t.Fatal("missing RerankProvider")
				}
				_, err := cap.Rerank(ctx, gw.RerankRequest{})
				return err
			},
			func(ctx context.Context) error {
				cap, ok := gw.UnwrapTo[gw.VoiceEnroller](wrapped)
				if !ok {
					t.Fatal("missing voice enroller")
				}
				_, err := cap.EnrollVoice(ctx, nil, "", "", "")
				return err
			},
		}
		for _, call := range calls {
			if err := call(ctx); connect.CodeOf(err) != connect.CodeResourceExhausted {
				t.Fatalf("missing cap refusal: %v", err)
			}
		}
		if inner.calls != 0 || sink.calls != len(calls) {
			t.Fatalf("provider=%d budget=%d", inner.calls, sink.calls)
		}
		require.Empty(t, sink.settled())
		require.Zero(t, sink.counted("org-a").Requests)
		for _, call := range calls {
			if err := call(tenantCtx("tenant-a")); err != nil {
				t.Fatal(err)
			}
		}
		if inner.calls != len(calls) {
			t.Fatal("unlimited calls did not reach provider")
		}
		want := []string{billingmeter.MetricAudioOutput, billingmeter.MetricAudioInput, billingmeter.MetricAudioInput,
			billingmeter.MetricImage, billingmeter.MetricImage, billingmeter.MetricImage, billingmeter.MetricModeration, billingmeter.MetricRerank, billingmeter.MetricAudioInput}
		units := sink.settled()
		require.Len(t, units, len(want))
		require.Equal(t, int64(len(want)), sink.counted("org-a").Requests)
		ids := map[string]bool{}
		for i, u := range units {
			require.NotEmpty(t, u.ID)
			require.False(t, ids[u.ID])
			ids[u.ID] = true
			require.Equal(t, want[i], u.Modality)
			require.True(t, u.Attempt.Unpriced)
			require.Zero(t, u.Micros)
			require.Zero(t, *u.Attempt.EstCostMicros)
		}
	}
	// A provider without audio cannot become audio-capable just by wrapping it.
	p := Wrap(&fakeProvider{}, Config{Meter: newSink(), Provenance: billingmeter.ProvenanceBYOK})
	if _, ok := gw.UnwrapTo[gw.AudioProvider](p); ok {
		t.Fatal("invented audio capability")
	}
}

// Embed only the base and optional interfaces to omit Responses.
type optionalWithoutResponses struct{ inner *optionalProvider }

func (p optionalWithoutResponses) Name() string                { return p.inner.Name() }
func (p optionalWithoutResponses) SupportsModel(m string) bool { return p.inner.SupportsModel(m) }
func (p optionalWithoutResponses) Chat(ctx context.Context, r gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	return p.inner.Chat(ctx, r)
}
func (p optionalWithoutResponses) ChatStream(ctx context.Context, r gw.ChatCompletionRequest, f func(gw.ChatResponseChunk) error) error {
	return p.inner.ChatStream(ctx, r, f)
}
func (p optionalWithoutResponses) Embed(ctx context.Context, r gw.EmbeddingsRequest) (gw.EmbeddingsResponse, error) {
	return p.inner.Embed(ctx, r)
}
func (p optionalWithoutResponses) Speech(ctx context.Context, r gw.SpeechRequest) (gw.SpeechResponse, error) {
	return p.inner.Speech(ctx, r)
}
func (p optionalWithoutResponses) Transcribe(ctx context.Context, r gw.TranscriptionRequest) (gw.TranscriptionResponse, error) {
	return p.inner.Transcribe(ctx, r)
}
func (p optionalWithoutResponses) Translate(ctx context.Context, r gw.TranslationRequest) (gw.TranslationResponse, error) {
	return p.inner.Translate(ctx, r)
}
func (p optionalWithoutResponses) GenerateImage(ctx context.Context, r gw.ImageGenerationRequest) (gw.ImageGenerationResponse, error) {
	return p.inner.GenerateImage(ctx, r)
}
func (p optionalWithoutResponses) EditImage(ctx context.Context, r gw.ImageEditRequest) (gw.ImageEditResponse, error) {
	return p.inner.EditImage(ctx, r)
}
func (p optionalWithoutResponses) CreateImageVariation(ctx context.Context, r gw.ImageVariationRequest) (gw.ImageVariationResponse, error) {
	return p.inner.CreateImageVariation(ctx, r)
}
func (p optionalWithoutResponses) Moderate(ctx context.Context, r gw.ModerationRequest) (gw.ModerationResponse, error) {
	return p.inner.Moderate(ctx, r)
}
func (p optionalWithoutResponses) Rerank(ctx context.Context, r gw.RerankRequest) (gw.RerankResponse, error) {
	return p.inner.Rerank(ctx, r)
}
func (p optionalWithoutResponses) EnrollVoice(ctx context.Context, a []byte, t, m, n string) (string, error) {
	return p.inner.EnrollVoice(ctx, a, t, m, n)
}

type optionalWithUsage struct {
	*optionalProvider
	image  gw.ImageGenerationResponse
	rerank gw.RerankResponse
	cancel context.CancelFunc
	err    error
}

func (p *optionalWithUsage) GenerateImage(context.Context, gw.ImageGenerationRequest) (gw.ImageGenerationResponse, error) {
	p.calls++
	if p.cancel != nil {
		p.cancel()
	}
	return p.image, p.err
}
func (p *optionalWithUsage) Rerank(context.Context, gw.RerankRequest) (gw.RerankResponse, error) {
	p.calls++
	return p.rerank, p.err
}
func optionalFixture() *optionalWithUsage {
	return &optionalWithUsage{optionalProvider: &optionalProvider{&fakeResponsesProvider{fakeProvider: &fakeProvider{}}},
		image: gw.ImageGenerationResponse{Model: "priced-1", Usage: &gw.ImageUsage{InputTokens: 12, OutputTokens: 31, TotalTokens: 43}}}
}
func TestOptionalUsageKeepsReportedUnitsWithoutTextPricing(t *testing.T) {
	sink := &durableKeySink{budgetSink: &budgetSink{fakeSink: newSink()}}
	inner := optionalFixture()
	p := Wrap(inner, byokCfg(sink, attributionCatalog(t)))
	var seen []billingmeter.SettledUsage
	ctx := billingmeter.WithSettleObserver(keyCtx("key-a"), func(u billingmeter.SettledUsage) { seen = append(seen, u) })
	images, ok := gw.UnwrapTo[gw.ImageProvider](p)
	require.True(t, ok)
	live, cancel := context.WithCancel(ctx)
	defer cancel()
	inner.cancel, inner.err = cancel, context.Canceled
	_, err := images.GenerateImage(live, gw.ImageGenerationRequest{Model: "alias"})
	require.ErrorIs(t, err, context.Canceled)
	require.Len(t, seen, 1)
	require.Equal(t, 12, seen[0].InputTokens)
	require.Equal(t, 31, seen[0].OutputTokens)
	require.Equal(t, "priced-1", seen[0].Model)
	require.NoError(t, sink.ctxErrs[len(sink.ctxErrs)-1])
	inner.cancel, inner.err = nil, nil
	rank, ok := gw.UnwrapTo[gw.RerankProvider](p)
	require.True(t, ok)
	for _, tc := range []struct {
		meta    gw.RerankMeta
		in, out int
	}{
		{gw.RerankMeta{Tokens: &gw.RerankTokens{InputTokens: 3, OutputTokens: 5}, BilledUnits: &gw.RerankBilledUnits{SearchUnits: 7, InputTokens: 20}}, 3, 5},
		{gw.RerankMeta{BilledUnits: &gw.RerankBilledUnits{SearchUnits: 7, InputTokens: 20}}, 20, 0},
		{gw.RerankMeta{BilledUnits: &gw.RerankBilledUnits{SearchUnits: 7}}, 0, 0},
		{gw.RerankMeta{Tokens: &gw.RerankTokens{InputTokens: -8, OutputTokens: 5}}, 0, 0},
		{gw.RerankMeta{Tokens: &gw.RerankTokens{InputTokens: math.MaxInt, OutputTokens: 1}}, 0, 0},
	} {
		inner.rerank = gw.RerankResponse{Meta: &tc.meta}
		_, err := rank.Rerank(ctx, gw.RerankRequest{Model: "priced-1"})
		require.NoError(t, err)
		got := seen[len(seen)-1]
		require.Equal(t, tc.in, got.InputTokens)
		require.Equal(t, tc.out, got.OutputTokens)
		require.Equal(t, "priced-1", got.Model)
	}
	inner.image.Usage.TotalTokens = 1
	_, err = images.GenerateImage(ctx, gw.ImageGenerationRequest{Model: "priced-1"})
	require.NoError(t, err)
	require.Equal(t, billingmeter.UsageDelta{Requests: 7, InputTokens: 35, OutputTokens: 36}, sink.counted("org-a"))
	require.Len(t, seen, 7)
	require.Len(t, sink.admittedIDs, 7)
	require.Len(t, sink.settled(), 7)
	for i, u := range sink.settled() {
		require.NotEmpty(t, u.ID)
		require.Equal(t, sink.admittedIDs[i], u.ID)
		require.Equal(t, u.ID, seen[i].AttemptID)
		require.False(t, seen[i].Priceable)
		require.True(t, u.Attempt.Unpriced)
		require.Equal(t, "key-a", u.Attempt.APIKeyID)
		require.Equal(t, billingmeter.ProvenanceBYOK, u.Attempt.Provenance)
		require.Zero(t, u.Micros)
		require.Zero(t, *u.Attempt.EstCostMicros)
		require.Nil(t, u.Attempt.Pricing)
	}
}
