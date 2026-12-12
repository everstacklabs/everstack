package stepfun

import (
	"github.com/everstacklabs/everstack/internal/providers/factory"
	"github.com/everstacklabs/everstack/internal/providers/openai_compatible"
)

// DefaultBaseURL is the OpenAI-compatible API root documented at
// https://platform.stepfun.ai/docs/en/quickstart/overview.md
const DefaultBaseURL = "https://api.stepfun.ai/v1"

func init() {
	factory.Default.Register("stepfun", openai_compatible.CreateOpenAICompatibleFactory(
		"stepfun", DefaultBaseURL, "Authorization", "Bearer {api_key}",
	))
}
