package gateway

import "sort"

// ToolStream collects indexed upstream fragments before crossing the REST proto
// boundary, which has complete tool calls but no per-call streaming index.
// Calls without an index are already complete (Anthropic and Gemini).
type ToolStream struct {
	choices map[int]*toolChoiceState
	id      string
}
type toolChoiceState struct {
	pending map[int]*ToolCall
	seen    bool
}

func (s *ToolStream) Complete(chunk ChatResponseChunk) ChatResponseChunk {
	if chunk.ID != "" && chunk.ID != s.id {
		s.choices = nil
		s.id = chunk.ID
	}
	if s.choices == nil {
		s.choices = map[int]*toolChoiceState{}
	}
	for i := range chunk.Choices {
		d := &chunk.Choices[i]
		state := s.choices[d.Index]
		if state == nil {
			state = &toolChoiceState{pending: map[int]*ToolCall{}}
			s.choices[d.Index] = state
		}
		var complete []ToolCall
		for _, tc := range d.Delta.ToolCalls {
			state.seen = true
			if tc.Index == nil {
				tc.Type = "function"
				complete = append(complete, tc)
				continue
			}
			n := *tc.Index
			call := state.pending[n]
			if call == nil {
				call = &ToolCall{Type: "function"}
				state.pending[n] = call
			}
			if tc.ID != "" {
				call.ID = tc.ID
			}
			call.Function.Name += tc.Function.Name
			call.Function.Arguments += tc.Function.Arguments
		}
		if d.FinishReason != "" {
			indexes := make([]int, 0, len(state.pending))
			for n := range state.pending {
				indexes = append(indexes, n)
			}
			sort.Ints(indexes)
			for _, n := range indexes {
				complete = append(complete, *state.pending[n])
			}
			clear(state.pending)
			if state.seen && (d.FinishReason == "stop" || d.FinishReason == "function_call") {
				d.FinishReason = "tool_calls"
			}
		}
		d.Delta.ToolCalls = complete
	}
	return chunk
}
