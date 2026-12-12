package siliconflow

import (
	"github.com/everstacklabs/everstack/internal/providers/factory"
	"github.com/everstacklabs/everstack/internal/providers/openai_compatible"
)

// DefaultBaseURL is the OpenAI-compatible API root documented at
// https://docs.siliconflow.com/en/userguide/quickstart
const DefaultBaseURL = "https://api.siliconflow.com/v1"

func init() {
	factory.Default.Register("siliconflow", openai_compatible.CreateOpenAICompatibleFactory(
		"siliconflow", DefaultBaseURL, "Authorization", "Bearer {api_key}",
	))
}
