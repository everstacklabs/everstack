package evaluations

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// EstimatedCostHeader is private response metadata for authenticated
// loopback calls between the runner and the gateway.
const EstimatedCostHeader = "x-evs-eval-cost-usd"

// ReadGatewayResult accepts both OpenAI JSON and grpc-gateway's single
// non-streaming result envelope. Never include response bodies in errors:
// these surface in run history and CI logs.
func ReadGatewayResult(body io.Reader) (map[string]any, error) {
	const limit = 32 << 20
	raw, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, errors.New("could not read gateway response")
	}
	if len(raw) > limit {
		return nil, errors.New("gateway response exceeds 32 MiB")
	}
	var result map[string]any
	if json.Unmarshal(raw, &result) != nil || result == nil {
		return nil, errors.New("invalid JSON from evaluation gateway")
	}
	if result["error"] != nil {
		return nil, errors.New("evaluation gateway returned an error")
	}
	if wrapped, ok := result["result"].(map[string]any); ok {
		result = wrapped
	}
	if result["error"] != nil {
		return nil, errors.New("evaluation gateway returned an error")
	}
	return result, nil
}

// CompletionMessage retains tool calls and structured parts for scorers.
func CompletionMessage(result map[string]any) map[string]any {
	choices, _ := result["choices"].([]any)
	if len(choices) == 0 {
		return nil
	}
	choice, _ := choices[0].(map[string]any)
	if message, ok := choice["message"].(map[string]any); ok && len(message) > 0 {
		return message
	}
	if text, ok := choice["text"].(string); ok {
		return map[string]any{"role": "assistant", "content": text}
	}
	return nil
}

// CompletionText is for text-only consumers such as judges and simulations.
func CompletionText(result map[string]any) string {
	switch c := CompletionMessage(result)["content"].(type) {
	case string:
		return c
	case []any:
		var text strings.Builder
		for _, part := range c {
			fields, _ := part.(map[string]any)
			if txt, ok := fields["text"].(string); ok {
				text.WriteString(txt)
			}
		}
		return text.String()
	}
	return ""
}
