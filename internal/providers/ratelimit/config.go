package ratelimit

// rateLimitHeaderMap defines header keys used by a provider for rate-limit reporting.
type rateLimitHeaderMap struct {
	ReqLimit       []string
	ReqRemaining   []string
	ReqReset       []string
	TokenLimit     []string
	TokenRemaining []string
	TokenReset     []string
	RetryAfter     []string
}

var (
	XRateLimitLimit           = "x-ratelimit-limit"
	XRateLimitRemaining       = "x-ratelimit-remaining"
	XRateLimitReset           = "x-ratelimit-reset"
	XRateLimitLimitTokens     = "x-ratelimit-limit-tokens"
	XRateLimitRemainingTokens = "x-ratelimit-remaining-tokens"
	XRateLimitResetTokens     = "x-ratelimit-reset-tokens"
	RetryAfter                = "retry-after"
	RateLimitLimit            = "rate-limit-limit"
	RateLimitRemaining        = "rate-limit-remaining"
	RateLimitReset            = "rate-limit-reset"
	RateLimitLimitTokens      = "rate-limit-limit-tokens"
	RateLimitRemainingTokens  = "rate-limit-remaining-tokens"
	RateLimitResetTokens      = "rate-limit-reset-tokens"

	// OpenAI-specific headers (per docs)
	XRLReqLimitOpenAI       = "x-ratelimit-limit-requests"
	XRLReqRemainingOpenAI   = "x-ratelimit-remaining-requests"
	XRLReqResetOpenAI       = "x-ratelimit-reset-requests"
	XRLTokenLimitOpenAI     = "x-ratelimit-limit-tokens"
	XRLTokenRemainingOpenAI = "x-ratelimit-remaining-tokens"
	XRLTokenResetOpenAI     = "x-ratelimit-reset-tokens"

	// Anthropic-specific headers (per docs)
	AnthReqLimit       = "anthropic-ratelimit-requests-limit"
	AnthReqRemaining   = "anthropic-ratelimit-requests-remaining"
	AnthReqReset       = "anthropic-ratelimit-requests-reset"
	AnthTokenLimit     = "anthropic-ratelimit-tokens-limit"
	AnthTokenRemaining = "anthropic-ratelimit-tokens-remaining"
	AnthTokenReset     = "anthropic-ratelimit-tokens-reset"
)

// stdHeaderMap captures common/standard header names used by several providers.
var stdHeaderMap = rateLimitHeaderMap{
	ReqLimit:       []string{XRateLimitLimit, RateLimitLimit},
	ReqRemaining:   []string{XRateLimitRemaining, RateLimitRemaining},
	ReqReset:       []string{XRateLimitReset, RateLimitReset},
	TokenLimit:     []string{XRateLimitLimitTokens, RateLimitLimitTokens},
	TokenRemaining: []string{XRateLimitRemainingTokens, RateLimitRemainingTokens},
	TokenReset:     []string{XRateLimitResetTokens, RateLimitResetTokens},
	RetryAfter:     []string{RetryAfter},
}

var openaiHeaderMap = rateLimitHeaderMap{
	// Prefer OpenAI-specific, include standard as fallback
	ReqLimit:       []string{XRLReqLimitOpenAI, XRateLimitLimit, RateLimitLimit},
	ReqRemaining:   []string{XRLReqRemainingOpenAI, XRateLimitRemaining, RateLimitRemaining},
	ReqReset:       []string{XRLReqResetOpenAI, XRateLimitReset, RateLimitReset},
	TokenLimit:     []string{XRLTokenLimitOpenAI, XRateLimitLimitTokens, RateLimitLimitTokens},
	TokenRemaining: []string{XRLTokenRemainingOpenAI, XRateLimitRemainingTokens, RateLimitRemainingTokens},
	TokenReset:     []string{XRLTokenResetOpenAI, XRateLimitResetTokens, RateLimitResetTokens},
	RetryAfter:     []string{RetryAfter},
}

var anthropicHeaderMap = rateLimitHeaderMap{
	// Prefer Anthropic-specific, include standard as fallback
	ReqLimit:       []string{AnthReqLimit, XRateLimitLimit, RateLimitLimit},
	ReqRemaining:   []string{AnthReqRemaining, XRateLimitRemaining, RateLimitRemaining},
	ReqReset:       []string{AnthReqReset, XRateLimitReset, RateLimitReset},
	TokenLimit:     []string{AnthTokenLimit, XRateLimitLimitTokens, RateLimitLimitTokens},
	TokenRemaining: []string{AnthTokenRemaining, XRateLimitRemainingTokens, RateLimitRemainingTokens},
	TokenReset:     []string{AnthTokenReset, XRateLimitResetTokens, RateLimitResetTokens},
	RetryAfter:     []string{RetryAfter},
}

var cohereHeaderMap = rateLimitHeaderMap{
	ReqLimit:       []string{XRateLimitLimit, RateLimitLimit},
	ReqRemaining:   []string{XRateLimitRemaining, RateLimitRemaining},
	ReqReset:       []string{XRateLimitReset, RateLimitReset},
	TokenLimit:     []string{XRateLimitLimitTokens, RateLimitLimitTokens},
	TokenRemaining: []string{XRateLimitRemainingTokens, RateLimitRemainingTokens},
	TokenReset:     []string{XRateLimitResetTokens, RateLimitResetTokens},
	RetryAfter:     []string{RetryAfter},
}

var googleHeaderMap = rateLimitHeaderMap{
	ReqLimit:       []string{XRateLimitLimit, RateLimitLimit},
	ReqRemaining:   []string{XRateLimitRemaining, RateLimitRemaining},
	ReqReset:       []string{XRateLimitReset, RateLimitReset},
	TokenLimit:     []string{XRateLimitLimitTokens, RateLimitLimitTokens},
	TokenRemaining: []string{XRateLimitRemainingTokens, RateLimitRemainingTokens},
	TokenReset:     []string{XRateLimitResetTokens, RateLimitResetTokens},
	RetryAfter:     []string{RetryAfter},
}

var mistralHeaderMap = rateLimitHeaderMap{
	ReqLimit:       []string{XRateLimitLimit, RateLimitLimit},
	ReqRemaining:   []string{XRateLimitRemaining, RateLimitRemaining},
	ReqReset:       []string{XRateLimitReset, RateLimitReset},
	TokenLimit:     []string{XRateLimitLimitTokens, RateLimitLimitTokens},
	TokenRemaining: []string{XRateLimitRemainingTokens, RateLimitRemainingTokens},
	TokenReset:     []string{XRateLimitResetTokens, RateLimitResetTokens},
	RetryAfter:     []string{RetryAfter},
}

var providerHeaderMaps = map[string]rateLimitHeaderMap{
	"openai":    openaiHeaderMap,
	"anthropic": anthropicHeaderMap,
	"cohere":    cohereHeaderMap,
	"google":    googleHeaderMap,
	"mistral":   mistralHeaderMap,
}
