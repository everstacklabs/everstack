package eval_runner

import (
	"errors"
	"reflect"
	"testing"
)

func TestDefinitionRejectsInvalidModelSettingsBeforeLaunch(t *testing.T) {
	for _, raw := range []string{
		`{"prompt_messages":[]}`, `{"prompt_messages":[42]}`,
		`{"prompt_messages":[{"role":"user","content":"  "}]}`,
		`{"prompt_messages":[{"role":"assistant","content":8}]}`,
		`{"prompt_messages":[{"role":"tool","content":"hi"}]}`,
		`{"templating":"other"}`, `{"sampling":42}`, `{"sampling":{"topP":2}}`,
		`{"temperature":-0.1}`, `{"top_p":"0.9"}`, `{"max_tokens":0}`, `{"max_tokens":1.2}`,
		`{"max_completion_tokens":-2}`, `{"response_format":"json"}`, `{"response_format":{"type":"json_schema"}}`,
	} {
		c := parseEvalConfig([]byte(raw))
		if err := validateModelConfig(c); c == nil || !errors.Is(err, ErrInvalidEvaluation) {
			t.Errorf("invalid definition %s: %v", raw, err)
		}
	}
}

func TestModelOptionsKeepExplicitZeroesAndIsolateProvenance(t *testing.T) {
	cfg := parseEvalConfig([]byte(`{
		"prompt_id":"p","prompt_messages":[{"content":"{{input}}"}],"templating":"jinja",
		"prompt_version":3,"playground":{"run_id":"r"},"dataset_version_id":"v",
		"model":"other","stream":true,"metadata":{"session_id":"external"},"messages":[],"trace_id":"custom",
		"sampling":{"maxTokens":40,"topP":0,"temperature":0.7,"user_id":"ignore"},
		"temperature":0,"stop":"end","response_format":{"type":"json_object"},"parallel_tool_calls":false
	}`))
	if err := validateModelConfig(cfg); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"max_tokens": float64(40), "top_p": float64(0), "temperature": float64(0), "stop": []string{"end"},
		"response_format": map[string]any{"type": "json_object"}, "parallel_tool_calls": false}
	if got := modelOptions(cfg); !reflect.DeepEqual(got, want) {
		t.Fatalf("gateway options %v, want %v", got, want)
	}
}
