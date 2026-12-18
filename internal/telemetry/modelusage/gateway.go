package modelusage

import (
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/telemetry/metrics"
)

// FromChat converts the inclusive gateway token counts exactly once. A
// legacy cached_tokens aggregate in chat includes writes. The Responses
// shape below uses cached_tokens for reads only.
func FromChat(u *gw.Usage) metrics.TokenUsage {
	if u == nil {
		return metrics.TokenUsage{}
	}
	return metrics.TokenUsage{Input: u.PromptTokens, Output: u.CompletionTokens,
		CacheRead: u.CacheReadCount(), CacheWrite: u.CacheWriteCount(), CacheWrite1h: u.CacheWrite1hCount()}
}

func FromResponse(u *gw.ResponseUsage) metrics.TokenUsage {
	if u == nil {
		return metrics.TokenUsage{}
	}
	return metrics.TokenUsage{Input: u.InputTokens, Output: u.OutputTokens,
		CacheRead: u.CacheReadCount(), CacheWrite: u.CacheWriteCount(), CacheWrite1h: u.CacheWrite1hCount()}
}
