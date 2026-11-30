package v1

import (
	"fmt"
	"testing"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
)

// A Codex turn after the first, as the REST transform hands it to the
// handler: a replayed reasoning item, the assistant's text and call, and the
// tool output the transform joined into a string. The handler accepts it;
// the model sees the conversation without the reasoning item and is offered
// only the function tool, not the custom or namespace one.
func TestResponsesCodexHistoryReachesTheModel(t *testing.T) {
	p := &scriptedStream{unary: []gw.ChatCompletionResponse{sunnyTurn()}}
	h := newStreamHarness(t, p)
	body := fmt.Sprintf(`{"model":%q,"stream":false,"input":[`+
		`{"type":"message","role":"ROLE_USER","content":[{"type":"text","text":"weather?"}]},`+
		`{"type":"reasoning","content":[{"type":"reasoning_text","text":"think"}]},`+
		`{"type":"message","role":"ROLE_ASSISTANT","content":[{"type":"text","text":"checking"}]},`+
		`{"type":"function_call","call_id":"call_1","name":"get_weather","arguments":"{}"},`+
		`{"type":"function_call_output","call_id":"call_1","output":"line 1\nline 2"}],`+
		`"tools":[{"type":"function","function":{"name":"get_weather","parameters":{"type":"object"}}},{"type":"custom"},{"type":"namespace"}]}`, streamModelName)
	final := h.postUnary(t, body)
	if final["status"] != "completed" {
		t.Fatalf("status = %v", final["status"])
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.requests) != 1 {
		t.Fatalf("provider saw %d requests, want 1", len(p.requests))
	}
	req := p.requests[0]
	if len(req.Tools) != 1 || req.Tools[0].Function.Name != "get_weather" {
		t.Fatalf("tools offered = %+v, want only get_weather", req.Tools)
	}
	var shape []string
	for _, m := range req.Messages {
		entry := string(m.Role)
		for _, part := range m.Content {
			if part.Text != nil {
				entry += ":" + *part.Text
			}
			if part.Type != "text" {
				t.Fatalf("message %+v carries a %q part to the model", m, part.Type)
			}
		}
		for _, tc := range m.ToolCalls {
			entry += "+call:" + tc.Function.Name
		}
		shape = append(shape, entry)
	}
	want := fmt.Sprint([]string{"user:weather?", "assistant:checking+call:get_weather", "tool:line 1\nline 2"})
	if fmt.Sprint(shape) != want {
		t.Fatalf("messages = %q, want %q", shape, want)
	}
}
