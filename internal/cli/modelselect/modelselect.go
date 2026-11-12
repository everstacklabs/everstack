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
	for _, preferred := range preferredChatModels {
		for _, model := range models {
			if strings.EqualFold(strings.TrimSpace(model), preferred) {
				return strings.TrimSpace(model)
			}
		}
	}
	for _, model := range models {
		if strings.TrimSpace(model) != "" {
			return strings.TrimSpace(model)
		}
	}
	return ""
}
