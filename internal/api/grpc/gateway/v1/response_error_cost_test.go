package v1

import (
	"context"
	"testing"

	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
	"github.com/everstacklabs/everstack/internal/billingmeter"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/stretchr/testify/require"
)

type interruptedNativeUsage struct {
	gw.ResponsesProvider
	metered bool
}

func (p interruptedNativeUsage) CreateResponse(ctx context.Context, _ gw.CreateResponseRequest) (gw.CreateResponseResponse, error) {
	if p.metered {
		billingmeter.ObserveSettle(ctx, billingmeter.SettledUsage{Modality: billingmeter.MetricResponses, AttemptID: "partial", Provider: "p", Model: "served", InputTokens: 10, OutputTokens: 2, Priceable: true, CatalogUSD: .014})
	}
	return gw.CreateResponseResponse{Model: "served", Usage: &gw.ResponseUsage{InputTokens: 10, OutputTokens: 2, TotalTokens: 12}}, context.Canceled
}

func TestFailedNativeUnaryUsage(t *testing.T) {
	for _, metered := range []bool{false, true} {
		s := &Server{ctx: t.Context()}
		m := captureLicenseUsage(s)
		err := s.handleUnaryResponse(t.Context(), interruptedNativeUsage{metered: metered}, "p", gw.CreateResponseRequest{Model: "alias"}, nil)
		require.Error(t, err)
		got := m.records()
		require.Len(t, got, 1)
		require.EqualValues(t, 10, got[0].InputTokens)
		require.EqualValues(t, 2, got[0].OutputTokens)
		if metered {
			require.Equal(t, .014, got[0].EstimatedCost)
		} else {
			require.EqualValues(t, 1, got[0].UnpricedModelCalls)
		}
	}
}

type failedChatUsage struct{ *routeModel }

func (p failedChatUsage) Chat(ctx context.Context, _ gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	return gw.ChatCompletionResponse{Model: "served", Usage: gw.Usage{PromptTokens: 10, CompletionTokens: 2, TotalTokens: 12}, Choices: []gw.Choice{{FinishReason: "stop"}}}, context.Canceled
}

func TestFailedResponsesChatRetainsOnlyPrivateUsage(t *testing.T) {
	s := routeServer(t, validator.FallbackConfig{})
	s.defaultBundle.Load().reg.Register(failedChatUsage{&routeModel{name: "pp", model: "m-primary"}})
	partial, hit, err := s.processChatCompletionInternal(t.Context(), gw.ChatCompletionRequest{Model: "m-primary"})
	require.ErrorIs(t, err, context.Canceled)
	require.False(t, hit)
	require.Empty(t, partial.Choices)
	require.Equal(t, "pp", partial.Usage.Provider)
	require.Equal(t, 12, partial.Usage.TotalTokens)
}
