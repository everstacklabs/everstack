package issues

import (
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// ProviderError is evidence extracted from an error, before attribute fallbacks.
// A provider is set only for the gateway format or an adapter's own prefix.
type ProviderError struct {
	Provider                   string
	Status                     int
	Type, Code, Message, Model string
}

var (
	providerReturned = regexp.MustCompile(`(?i)^([a-z][a-z0-9_-]*) returned ([0-9]{3}):\s*`)
	adapterPrefix    = regexp.MustCompile(`(?i)^(` + knownProviderPattern() + `) (?:chat |stream |responses (?:stream )?|embeddings )?error:\s*`)
	openAITail       = regexp.MustCompile(`\s*\((?:type|code|param)=[^)]*\)\s*$`)
	tailField        = regexp.MustCompile(`(?:\(|,\s*)(type|code)=([^,)]+)`)
	modelQuoted      = regexp.MustCompile("(?i)\\bmodel\\s+(?:`([^`]+)`|\"([^\"]+)\"|'([^']+)')")
	modelResource    = regexp.MustCompile(`(?i)\bmodels/([a-zA-Z0-9_.:/-]+)`)
)

// ParseProviderError handles gateway wrappers, OpenAI tails, and the raw JSON
// emitted by the Anthropic and Google adapters. Malformed JSON stays raw text.
func ParseProviderError(msg string) ProviderError {
	out := ProviderError{Message: msg}
	msg = strings.TrimPrefix(msg, "LLM call failed: ")
	// Strip only an anchored, recognized adapter wrapper. Never search an
	// arbitrary integration error for a provider-looking substring.
	if m := adapterPrefix.FindStringSubmatchIndex(msg); m != nil {
		out.Provider = strings.ToLower(msg[m[2]:m[3]])
		msg = msg[m[1]:]
		out.Message = msg
	}
	if m := providerReturned.FindStringSubmatchIndex(msg); m != nil && knownProvider(msg[m[2]:m[3]]) {
		out.Provider = strings.ToLower(msg[m[2]:m[3]])
		out.Status, _ = strconv.Atoi(msg[m[4]:m[5]])
		out.Message = msg[m[1]:]
	}
	if tail := openAITail.FindString(out.Message); tail != "" {
		for _, m := range tailField.FindAllStringSubmatch(tail, -1) {
			if m[1] == "type" {
				out.Type = strings.TrimSpace(m[2])
			} else {
				out.Code = strings.TrimSpace(m[2])
			}
		}
		out.Message = strings.TrimSpace(strings.TrimSuffix(out.Message, tail))
	}
	var body struct {
		Error *struct {
			Type    string          `json:"type"`
			Code    json.RawMessage `json:"code"`
			Status  string          `json:"status"`
			Message string          `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal([]byte(out.Message), &body) == nil && body.Error != nil {
		if body.Error.Message != "" {
			out.Message = body.Error.Message
		}
		if body.Error.Type != "" {
			out.Type = body.Error.Type
		} else if body.Error.Status != "" {
			out.Type = body.Error.Status
		}
		if len(body.Error.Code) > 0 && string(body.Error.Code) != "null" {
			var code string
			if json.Unmarshal(body.Error.Code, &code) == nil {
				out.Code = code
			} else {
				var status int
				if json.Unmarshal(body.Error.Code, &status) == nil && out.Status == 0 {
					out.Status = status
				}
			}
		}
	}
	if out.Status == 0 {
		out.Status = anthropicStatus[out.Type]
	}
	if m := modelQuoted.FindStringSubmatch(out.Message); m != nil {
		for _, value := range m[1:] {
			if value != "" {
				out.Model = value
				break
			}
		}
	} else if m := modelResource.FindStringSubmatch(out.Message); m != nil {
		out.Model = m[1]
	}
	return out
}

// Includes all factory IDs, plus the display/runtime aliases in providerNames.
var providerIDs = map[string]bool{
	"typesafe": true, "kev": true, "laya": true,
	"anthropic":    true,
	"aws-bedrock":  true,
	"azure-openai": true,
	"baseten":      true,
	"stepfun":      true,
	"upstage":      true,
	"siliconflow":  true,
	"cerebras":     true,
	"chutes":       true,
	"cohere":       true,
	"deepinfra":    true,
	"deepseek":     true,
	"fireworks":    true,
	"google":       true,
	"groq":         true,
	"huggingface":  true,
	"meta":         true,
	"minimax":      true,
	"mistral":      true,
	"moonshot":     true,
	"nebius":       true,
	"novita":       true,
	"nvidia-nim":   true,
	"ollama":       true,
	"openai":       true,
	"openrouter":   true,
	"perplexity":   true,
	"qwen":         true,
	"sambanova":    true,
	"tencent":      true,
	"together":     true,
	"vertex-ai":    true,
	"voyage":       true,
	"xai":          true,
	"zai":          true,
}

func knownProvider(name string) bool {
	name = strings.ToLower(name)
	return providerIDs[name] || providerNames[name] != ""
}

var anthropicStatus = map[string]int{
	"rate_limit_error": 429, "authentication_error": 401, "permission_error": 403,
	"not_found_error": 404, "overloaded_error": 529, "api_error": 500,
	"invalid_request_error": 400, "request_too_large": 413,
}

func knownProviderPattern() string {
	ids := make(map[string]bool)
	for id := range providerIDs {
		ids[id] = true
	}
	for id := range providerNames {
		ids[id] = true
	}
	var names []string
	for id := range ids {
		names = append(names, regexp.QuoteMeta(id))
	}
	sort.Strings(names)
	return strings.Join(names, "|")
}
