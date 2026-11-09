package gateway

import "testing"

func TestToolStreamComplete(t *testing.T) {
	for _, n := range []int{1, 2} {
		t.Run(string(rune('0'+n)), func(t *testing.T) {
			var stream ToolStream
			for step, frag := range []string{`{"x":`, `1}`} {
				calls := []ToolCall{}
				for i := n - 1; i >= 0; i-- {
					idx := i
					tc := ToolCall{Index: &idx, Function: ToolCallFunction{Arguments: frag}}
					if step == 0 {
						tc.ID = string(rune('a' + i))
						tc.Function.Name = "f"
					}
					calls = append(calls, tc)
				}
				out := stream.Complete(ChatResponseChunk{Choices: []ChoiceDelta{{Delta: Message{ToolCalls: calls}}}})
				if len(out.Choices[0].Delta.ToolCalls) != 0 {
					t.Fatal("fragments crossed boundary")
				}
			}
			out := stream.Complete(ChatResponseChunk{Choices: []ChoiceDelta{{FinishReason: "stop"}}})
			if out.Choices[0].FinishReason != "tool_calls" {
				t.Fatal(out)
			}
			calls := out.Choices[0].Delta.ToolCalls
			if len(calls) != n {
				t.Fatal(calls)
			}
			for i, tc := range calls {
				if tc.ID != string(rune('a'+i)) || tc.Function.Arguments != `{"x":1}` || tc.Index != nil || tc.Type != "function" {
					t.Fatal(tc)
				}
			}
		})
	}
	for _, finish := range []string{"tool_calls", "length", "content_filter", "function_call"} {
		var stream ToolStream
		out := stream.Complete(ChatResponseChunk{Choices: []ChoiceDelta{{Delta: Message{Content: []ContentPart{Text("before")}, ToolCalls: []ToolCall{{ID: "a", Function: ToolCallFunction{Name: "f"}}}}, FinishReason: finish}}})
		if len(out.Choices[0].Delta.ToolCalls) != 1 || *out.Choices[0].Delta.Content[0].Text != "before" {
			t.Fatal(out)
		}
		want := finish
		if finish == "function_call" {
			want = "tool_calls"
		}
		if out.Choices[0].FinishReason != want {
			t.Fatal(out)
		}
	}
}

func TestToolStreamInterruptedAttempt(t *testing.T) {
	var s ToolStream
	index := 0
	s.Complete(ChatResponseChunk{ID: "failed", Choices: []ChoiceDelta{{Delta: Message{ToolCalls: []ToolCall{{Index: &index, ID: "old", Function: ToolCallFunction{Name: "old", Arguments: `{"wrong":`}}}}}}})
	got := s.Complete(ChatResponseChunk{ID: "next", Choices: []ChoiceDelta{{Delta: Message{ToolCalls: []ToolCall{{Index: &index, ID: "new", Function: ToolCallFunction{Name: "new", Arguments: `{}`}}}}, FinishReason: "tool_calls"}}})
	call := got.Choices[0].Delta.ToolCalls[0]
	if call.ID != "new" || call.Function.Name != "new" || call.Function.Arguments != "{}" {
		t.Fatal(call)
	}
}
