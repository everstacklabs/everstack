package eval_runner

import (
	"encoding/json"
	"strings"

	"google.golang.org/protobuf/reflect/protoreflect"

	gateway "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
)

// The saved definition contains provenance and template settings as well as
// inference arguments. Only forward gateway options. In particular, a saved
// definition cannot set request identity, metadata, session or stream mode.
var samplingFields = (&gateway.SamplingParams{}).ProtoReflect().Descriptor().Fields()

func modelOptions(cfg map[string]any) map[string]any {
	options := make(map[string]any)
	for k, v := range cfg {
		if v == nil {
			continue
		}
		switch k {
		case "response_format", "tools", "tool_choice", "parallel_tool_calls", "service_tier":
			options[k] = v
		default:
			if samplingFields.ByName(protoreflect.Name(k)) != nil {
				options[k] = v
			}
		}
	}
	// Legacy definitions can use the Connect sampling object. Top-level
	// settings override nested defaults, just as on the OpenAI surface.
	if nested, ok := cfg["sampling"].(map[string]any); ok {
		for k, v := range nested {
			f := samplingFields.ByName(protoreflect.Name(k))
			if f == nil {
				f = samplingFields.ByJSONName(k)
			}
			if f == nil || v == nil {
				continue
			}
			name := string(f.Name())
			if _, set := options[name]; !set {
				options[name] = v
			}
		}
	}
	if stop, ok := options["stop"].(string); ok {
		options["stop"] = []string{stop}
	}
	return options
}

func validateModelConfig(cfg map[string]any) error {
	if _, has := cfg["prompt_messages"]; has {
		found := false
		for _, raw := range extractPromptMessages(cfg) {
			m, ok := raw.(map[string]any)
			content, text := m["content"].(string)
			if !ok || !text {
				return invalidEvaluation("each prompt message needs text content")
			}
			// Earlier prompt templates omitted role for a user message.
			switch m["role"] {
			case nil, "", "system", "user", "assistant":
			default:
				return invalidEvaluation("prompt roles must be system, user or assistant")
			}
			if strings.TrimSpace(content) != "" {
				found = true
			}
		}
		if !found {
			return invalidEvaluation("the prompt needs at least one message with text")
		}
	}
	switch cfg["templating"] {
	case nil, "", "mustache", "jinja", "none":
	default:
		return invalidEvaluation("choose a supported prompt template format")
	}
	if _, ok := cfg["sampling"].(map[string]any); !ok && cfg["sampling"] != nil {
		return invalidEvaluation("sampling settings must be an object")
	}
	opts := modelOptions(cfg)
	data, err := json.Marshal(opts)
	var sampling gateway.SamplingParams
	if err != nil || json.Unmarshal(data, &sampling) != nil {
		return invalidEvaluation("invalid model sampling settings")
	}
	if t := sampling.GetTemperature(); t < 0 || t > 2 {
		return invalidEvaluation("temperature must be between 0 and 2")
	}
	if p := sampling.GetTopP(); p < 0 || p > 1 {
		return invalidEvaluation("top P must be between 0 and 1")
	}
	if (sampling.MaxTokens != nil && sampling.GetMaxTokens() < 1) || (sampling.MaxCompletionTokens != nil && sampling.GetMaxCompletionTokens() < 1) {
		return invalidEvaluation("max tokens must be a positive integer")
	}
	if raw, ok := opts["response_format"]; ok {
		format, _ := raw.(map[string]any)
		switch format["type"] {
		case "text", "json_object":
		case "json_schema":
			if _, ok := format["json_schema"].(map[string]any); !ok {
				return invalidEvaluation("supply a response JSON schema")
			}
		default:
			return invalidEvaluation("choose text, JSON object or JSON schema output")
		}
	}
	return nil
}
