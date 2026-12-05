package tracing

import (
	"sort"
	"strings"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
)

// streamResponse rebuilds the assistant response from streamed chunks so the
// streaming provider span can carry the same llm.response.choices payload the
// non-streaming Chat path records from resp.Choices.
//
// It only reads chunks; it never mutates them (they are forwarded to the
// client after being observed).
//
// Tool calls follow the gateway's streaming contract (see gw.ToolStream):
//   - Index != nil: an OpenAI-style fragment. Fragments sharing a choice and
//     index are one call: id and type come from the first fragment that has
//     them, name and arguments are concatenated in arrival order.
//   - Index == nil: a complete call (Anthropic tool_use, Gemini
//     functionCall, Bedrock toolUse, OpenAI Responses), appended as-is.
//
// One tolerance on top of that contract: a nil-index entry with no id and no
// name cannot be a complete call (every complete call is named), so it is
// treated as an argument continuation of the choice's most recent call. Some
// adapters drop the upstream index on OpenAI-style fragments; without this
// their arguments would be recorded as a run of nameless calls.
type streamResponse struct {
	choices map[int]*streamChoice
}

type streamChoice struct {
	text         strings.Builder
	finishReason string
	// complete holds nil-index calls in arrival order; indexed holds
	// fragment-assembled calls by upstream index. last is the most recently
	// touched call, the target of an index-less continuation.
	complete []*streamCall
	indexed  map[int]*streamCall
	last     *streamCall
}

type streamCall struct {
	id, typ         string
	name, arguments strings.Builder
}

func newStreamResponse() *streamResponse {
	return &streamResponse{choices: map[int]*streamChoice{}}
}

// add folds one chunk into the response and returns the number of text bytes
// it carried (the caller's streamed-content metric).
func (r *streamResponse) add(chunk gw.ChatResponseChunk) int {
	textBytes := 0
	for _, choice := range chunk.Choices {
		c := r.choices[choice.Index]
		if c == nil {
			c = &streamChoice{indexed: map[int]*streamCall{}}
			r.choices[choice.Index] = c
		}
		for _, part := range choice.Delta.Content {
			if part.Text != nil {
				textBytes += len(*part.Text)
				c.text.WriteString(*part.Text)
			}
		}
		for _, tc := range choice.Delta.ToolCalls {
			c.addToolCall(tc)
		}
		if choice.FinishReason != "" {
			c.finishReason = choice.FinishReason
		}
	}
	return textBytes
}

func (c *streamChoice) addToolCall(tc gw.ToolCall) {
	var call *streamCall
	switch {
	case tc.Index != nil:
		call = c.indexed[*tc.Index]
		if call == nil {
			call = &streamCall{}
			c.indexed[*tc.Index] = call
		}
	case tc.ID == "" && tc.Function.Name == "" && c.last != nil:
		call = c.last
	default:
		call = &streamCall{}
		c.complete = append(c.complete, call)
	}
	c.last = call
	if call.id == "" {
		call.id = tc.ID
	}
	if call.typ == "" {
		call.typ = tc.Type
	}
	call.name.WriteString(tc.Function.Name)
	call.arguments.WriteString(tc.Function.Arguments)
}

// result returns the rebuilt choices sorted by choice index, shaped like the
// non-streaming response: text as a single text part, tool calls on
// Message.ToolCalls with no Index (complete calls), arguments verbatim. Calls
// are ordered as gw.ToolStream hands them to the client: complete calls in
// arrival order, then indexed calls by upstream index.
func (r *streamResponse) result() []gw.Choice {
	if len(r.choices) == 0 {
		return nil
	}
	indices := make([]int, 0, len(r.choices))
	for idx := range r.choices {
		indices = append(indices, idx)
	}
	sort.Ints(indices)
	out := make([]gw.Choice, 0, len(indices))
	for _, idx := range indices {
		c := r.choices[idx]
		calls := c.orderedCalls()
		msg := gw.Message{Role: gw.RoleAssistant}
		// A tool-only turn has no content, as in a non-streamed response
		// ("content": null). Otherwise keep the single text part, even when
		// empty, which is what text-only streams have always recorded.
		if text := c.text.String(); text != "" || len(calls) == 0 {
			msg.Content = []gw.ContentPart{{Type: "text", Text: &text}}
		}
		for _, call := range calls {
			typ := call.typ
			if typ == "" {
				typ = "function"
			}
			msg.ToolCalls = append(msg.ToolCalls, gw.ToolCall{
				ID:   call.id,
				Type: typ,
				Function: gw.ToolCallFunction{
					Name:      call.name.String(),
					Arguments: call.arguments.String(),
				},
			})
		}
		out = append(out, gw.Choice{Index: idx, Message: msg, FinishReason: c.finishReason})
	}
	return out
}

func (c *streamChoice) orderedCalls() []*streamCall {
	calls := append([]*streamCall(nil), c.complete...)
	upstream := make([]int, 0, len(c.indexed))
	for n := range c.indexed {
		upstream = append(upstream, n)
	}
	sort.Ints(upstream)
	for _, n := range upstream {
		calls = append(calls, c.indexed[n])
	}
	return calls
}
