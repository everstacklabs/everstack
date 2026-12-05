// Package modelselect chooses a useful default from routable gateway models.
package modelselect

import (
	"context"
	"errors"
	"strings"

	"connectrpc.com/connect"
	gatewayv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1/gatewayconnect"
)

var preferredChatModels = []string{
	"gpt-5.6-sol",
	"claude-sonnet-5",
	"gpt-5",
	"gpt-4o",
	"gemini-2.5-pro",
}

// Resolve keeps an explicit model or selects a general chat model exposed by the gateway.
func Resolve(ctx context.Context, gateway gatewayconnect.GatewayServiceClient, requested string) (string, bool, error) {
	if requested != "" {
		return requested, false, nil
	}
	resp, err := gateway.ListModels(ctx, connect.NewRequest(&gatewayv1.ListModelsRequest{}))
	if err != nil {
		return "", false, err
	}
	models := make([]string, 0)
	for _, provider := range resp.Msg.GetProviders() {
		models = append(models, provider.GetModels()...)
	}
	selected := Select(models)
	if selected == "" {
		return "", false, errors.New("no routable models are available; configure a provider with `evs providers add`, then try again")
	}
	return selected, true, nil
}

// Select prefers common general chat models and otherwise preserves gateway order.
func Select(models []string) string {
	chatModels := make([]string, 0, len(models))
	for _, model := range models {
		trimmed := strings.TrimSpace(model)
		if trimmed != "" && isConservativeChatModel(trimmed) {
			chatModels = append(chatModels, trimmed)
		}
	}
	for _, preferred := range preferredChatModels {
		for _, model := range chatModels {
			if strings.EqualFold(model, preferred) {
				return model
			}
		}
	}
	if len(chatModels) > 0 {
		return chatModels[0]
	}
	return ""
}

func isConservativeChatModel(model string) bool {
	lower := strings.ToLower(model)
	for _, excluded := range []string{"embed", "tts", "whisper", "transcribe", "speech", "image", "dall-e", "moderation", "rerank"} {
		if strings.Contains(lower, excluded) {
			return false
		}
	}
	return true
}
