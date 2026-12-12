package upstage

import (
	"github.com/everstacklabs/everstack/internal/providers/factory"
	"github.com/everstacklabs/everstack/internal/providers/openai_compatible"
)

// DefaultBaseURL is the OpenAI-compatible API root documented at
// https://console.upstage.ai/docs/capabilities/generate/chat
const DefaultBaseURL = "https://api.upstage.ai/v1"

func init() {
	factory.Default.Register("upstage", openai_compatible.CreateOpenAICompatibleFactory(
		"upstage", DefaultBaseURL, "Authorization", "Bearer {api_key}",
	))
}
