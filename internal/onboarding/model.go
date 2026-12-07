package onboarding

import (
	"context"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
)

// ModelMilestone classifies only model endpoints, never admission or metadata calls.
func ModelMilestone(route, client, apiKeyID string, session bool) string {
	switch route {
	case "/v1/chat/completions", "/v1/responses", "/v1/embeddings",
		"/everstack.gateway.v1.GatewayService/ChatCompletion",
		"/everstack.gateway.v1.GatewayService/CreateResponse",
		"/everstack.gateway.v1.GatewayService/Embeddings":
	default:
		return ""
	}
	if client == "console" || (session && apiKeyID == "") {
		return R1
	}
	if apiKeyID != "" {
		return R2
	}
	return ""
}

// MarkModelResponse is called only after the entire model operation succeeds.
func MarkModelResponse(ctx context.Context, route string) {
	Mark(ctx, contextkeys.GetTenantID(ctx), ModelMilestone(route, contextkeys.ConsoleClient(ctx), contextkeys.GetAPIKeyID(ctx), contextkeys.OnboardingSession(ctx)), nil)
}
