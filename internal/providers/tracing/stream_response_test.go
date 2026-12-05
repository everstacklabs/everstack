package tracing

import (
	"context"
	"encoding/json"
	"testing"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/telemetry"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func ptr[T any](v T) *T { return &v }

func textDelta(choice int, s string) gw.ChoiceDelta {
	return gw.ChoiceDelta{Index: choice, Delta: gw.Message{Role: gw.RoleAssistant, Content: []gw.ContentPart{{Type: "text", Text: ptr(s)}}}}
}

func toolDelta(choice int, calls ...gw.ToolCall) gw.ChoiceDelta {
	return gw.ChoiceDelta{Index: choice, Delta: gw.Message{Role: gw.RoleAssistant, ToolCalls: calls}}
}

func finish(choice int, reason string) gw.ChoiceDelta {
	return gw.ChoiceDelta{Index: choice, FinishReason: reason}
}

// frag is an OpenAI chat-completions tool-call delta (index always present).
func frag(index int, id, name, args string) gw.ToolCall {
	tc := gw.ToolCall{Index: ptr(index), ID: id, Function: gw.ToolCallFunction{Name: name, Arguments: args}}
	if id != "" {
		tc.Type = "function"
	}
	return tc
}

// call is a complete call: what Anthropic/Gemini/Bedrock adapters emit, and
// what the rebuild must produce.
func call(id, name, args string) gw.ToolCall {
	return gw.ToolCall{ID: id, Type: "function", Function: gw.ToolCallFunction{Name: name, Arguments: args}}
}

func chunks(choices ...gw.ChoiceDelta) []gw.ChatResponseChunk {
	out := make([]gw.ChatResponseChunk, len(choices))
	for i, c := range choices {
		out[i] = gw.ChatResponseChunk{Choices: []gw.ChoiceDelta{c}}
	}
	return out
}

type wantChoice struct {
	index  int
	text   string
	finish string
	calls  []gw.ToolCall
}

func TestStreamResponseRebuild(t *testing.T) {
	tests := []struct {
		name   string
		chunks []gw.ChatResponseChunk
		want   []wantChoice
	}{
		{
			name: "text only",
			chunks: chunks(
				textDelta(0, "Hello"), textDelta(0, " world"), finish(0, "stop"),
			),
			want: []wantChoice{{index: 0, text: "Hello world", finish: "stop"}},
		},
		{
			name: "openai single call with argument fragments",
			chunks: chunks(
				toolDelta(0, frag(0, "call_abc", "get_weather", "")),
				toolDelta(0, frag(0, "", "", `{"lo`)),
				toolDelta(0, frag(0, "", "", `cation":"Par`)),
				toolDelta(0, frag(0, "", "", `is"}`)),
				finish(0, "tool_calls"),
			),
			want: []wantChoice{{index: 0, finish: "tool_calls", calls: []gw.ToolCall{
				call("call_abc", "get_weather", `{"location":"Paris"}`),
			}}},
		},
		{
			name: "openai parallel calls with interleaved fragments",
			chunks: chunks(
				toolDelta(0, frag(0, "call_a", "get_weather", "")),
				toolDelta(0, frag(0, "", "", `{"city":`)),
				toolDelta(0, frag(1, "call_b", "get_time", "")),
				toolDelta(0, frag(1, "", "", `{"tz":"UTC"}`)),
				toolDelta(0, frag(0, "", "", `"Rome"}`)),
				finish(0, "tool_calls"),
			),
			want: []wantChoice{{index: 0, finish: "tool_calls", calls: []gw.ToolCall{
				call("call_a", "get_weather", `{"city":"Rome"}`),
				call("call_b", "get_time", `{"tz":"UTC"}`),
			}}},
		},
		{
			name: "openai parallel calls in one chunk",
			chunks: chunks(
				toolDelta(0, frag(0, "call_a", "a", `{}`), frag(1, "call_b", "b", `{"x":1}`)),
				finish(0, "tool_calls"),
			),
			want: []wantChoice{{index: 0, finish: "tool_calls", calls: []gw.ToolCall{
				call("call_a", "a", `{}`),
				call("call_b", "b", `{"x":1}`),
			}}},
		},
		{
			name: "name split across fragments is concatenated",
			chunks: chunks(
				toolDelta(0, frag(0, "call_a", "get_", "")),
				toolDelta(0, frag(0, "", "weather", `{}`)),
			),
			want: []wantChoice{{index: 0, calls: []gw.ToolCall{call("call_a", "get_weather", `{}`)}}},
		},
		{
			name: "id and type come from the first fragment that has them",
			chunks: chunks(
				toolDelta(0, gw.ToolCall{Index: ptr(0), Function: gw.ToolCallFunction{Name: "f"}}),
				toolDelta(0, gw.ToolCall{Index: ptr(0), ID: "call_late", Type: "function", Function: gw.ToolCallFunction{Arguments: `{"a"`}}),
				toolDelta(0, gw.ToolCall{Index: ptr(0), ID: "call_ignored", Type: "other", Function: gw.ToolCallFunction{Arguments: `:1}`}}),
			),
			want: []wantChoice{{index: 0, calls: []gw.ToolCall{call("call_late", "f", `{"a":1}`)}}},
		},
		{
			name: "text then tool call in the same stream",
			chunks: chunks(
				textDelta(0, "Let me check "),
				textDelta(0, "that."),
				toolDelta(0, frag(0, "call_a", "search", "")),
				toolDelta(0, frag(0, "", "", `{"q":"go"}`)),
				finish(0, "tool_calls"),
			),
			want: []wantChoice{{index: 0, text: "Let me check that.", finish: "tool_calls", calls: []gw.ToolCall{
				call("call_a", "search", `{"q":"go"}`),
			}}},
		},
		{
			name: "multiple choices keep their own calls and text",
			chunks: chunks(
				toolDelta(1, frag(0, "call_1", "f1", `{"n":`)),
				textDelta(0, "plain answer"),
				toolDelta(1, frag(0, "", "", `1}`)),
				toolDelta(2, frag(0, "call_2", "f2", `{}`)),
				finish(0, "stop"),
				finish(1, "tool_calls"),
				finish(2, "tool_calls"),
			),
			want: []wantChoice{
				{index: 0, text: "plain answer", finish: "stop"},
				{index: 1, finish: "tool_calls", calls: []gw.ToolCall{call("call_1", "f1", `{"n":1}`)}},
				{index: 2, finish: "tool_calls", calls: []gw.ToolCall{call("call_2", "f2", `{}`)}},
			},
		},
		{
			name: "anthropic style complete calls stay separate",
			chunks: chunks(
				textDelta(0, "I'll call two tools."),
				toolDelta(0, call("toolu_1", "get_weather", `{"city":"Oslo"}`)),
				toolDelta(0, call("toolu_2", "get_weather", `{"city":"Lima"}`)),
				finish(0, "tool_calls"),
			),
			want: []wantChoice{{index: 0, text: "I'll call two tools.", finish: "tool_calls", calls: []gw.ToolCall{
				call("toolu_1", "get_weather", `{"city":"Oslo"}`),
				call("toolu_2", "get_weather", `{"city":"Lima"}`),
			}}},
		},
		{
			name: "complete calls with identical ids are not merged",
			chunks: chunks(
				toolDelta(0, call("call_0", "a", `{}`)),
				toolDelta(0, call("call_0", "b", `{}`)),
			),
			want: []wantChoice{{index: 0, calls: []gw.ToolCall{call("call_0", "a", `{}`), call("call_0", "b", `{}`)}}},
		},
		{
			name: "gemini style empty text plus call plus finish in one delta",
			chunks: []gw.ChatResponseChunk{{Choices: []gw.ChoiceDelta{{
				Index: 0,
				Delta: gw.Message{
					Role:      gw.RoleAssistant,
					Content:   []gw.ContentPart{{Type: "text", Text: ptr("")}},
					ToolCalls: []gw.ToolCall{call("call_0", "lookup", `{"id":7}`)},
				},
				FinishReason: "tool_calls",
			}}}},
			want: []wantChoice{{index: 0, finish: "tool_calls", calls: []gw.ToolCall{call("call_0", "lookup", `{"id":7}`)}}},
		},
		{
			name: "index-less fragments continue the previous call",
			chunks: chunks(
				toolDelta(0, gw.ToolCall{ID: "call_a", Type: "function", Function: gw.ToolCallFunction{Name: "f", Arguments: ""}}),
				toolDelta(0, gw.ToolCall{Function: gw.ToolCallFunction{Arguments: `{"k":`}}),
				toolDelta(0, gw.ToolCall{Function: gw.ToolCallFunction{Arguments: `"v"}`}}),
			),
			want: []wantChoice{{index: 0, calls: []gw.ToolCall{call("call_a", "f", `{"k":"v"}`)}}},
		},
		{
			name: "missing type defaults to function and arguments are verbatim",
			chunks: chunks(
				toolDelta(0, gw.ToolCall{Index: ptr(0), ID: "call_a", Function: gw.ToolCallFunction{Name: "f", Arguments: `{"trunc`}}),
				finish(0, "length"),
			),
			want: []wantChoice{{index: 0, finish: "length", calls: []gw.ToolCall{call("call_a", "f", `{"trunc`)}}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newStreamResponse()
			for _, c := range tt.chunks {
				r.add(c)
			}
			got := r.result()
			if len(got) != len(tt.want) {
				t.Fatalf("got %d choices, want %d: %+v", len(got), len(tt.want), got)
			}
			for i, w := range tt.want {
				g := got[i]
				if g.Index != w.index || g.FinishReason != w.finish {
					t.Errorf("choice %d: index/finish = %d/%q, want %d/%q", i, g.Index, g.FinishReason, w.index, w.finish)
				}
				if g.Message.Role != gw.RoleAssistant {
					t.Errorf("choice %d: role = %q", i, g.Message.Role)
				}
				if w.text == "" && len(w.calls) > 0 {
					if g.Message.Content != nil {
						t.Errorf("choice %d: tool-only turn has content %+v, want none", i, g.Message.Content)
					}
				} else if len(g.Message.Content) != 1 || g.Message.Content[0].Text == nil || *g.Message.Content[0].Text != w.text {
					t.Errorf("choice %d: content = %+v, want single text part %q", i, g.Message.Content, w.text)
				}
				gotCalls, _ := json.Marshal(g.Message.ToolCalls)
				wantCalls, _ := json.Marshal(w.calls)
				if string(gotCalls) != string(wantCalls) {
					t.Errorf("choice %d: tool calls\n got %s\nwant %s", i, gotCalls, wantCalls)
				}
				for _, tc := range g.Message.ToolCalls {
					if tc.Index != nil {
						t.Errorf("choice %d: rebuilt call %q kept a streaming index", i, tc.ID)
					}
				}
			}
		})
	}
}

// TestStreamResponseDoesNotMutateChunks guards against the rebuild touching
// chunks that are forwarded to the client afterwards.
func TestStreamResponseDoesNotMutateChunks(t *testing.T) {
	c := gw.ChatResponseChunk{Choices: []gw.ChoiceDelta{toolDelta(0, frag(0, "call_a", "f", `{}`))}}
	before, _ := json.Marshal(c)
	r := newStreamResponse()
	r.add(c)
	_ = r.result()
	after, _ := json.Marshal(c)
	if string(before) != string(after) {
		t.Fatalf("chunk mutated:\nbefore %s\nafter  %s", before, after)
	}
}

// scriptedProvider streams a fixed chunk sequence and answers Chat with the
// equivalent complete response.
type scriptedProvider struct {
	chunks []gw.ChatResponseChunk
	resp   gw.ChatCompletionResponse
}

func (scriptedProvider) Name() string              { return "openai" }
func (scriptedProvider) SupportsModel(string) bool { return true }
func (scriptedProvider) Embed(context.Context, gw.EmbeddingsRequest) (gw.EmbeddingsResponse, error) {
	return gw.EmbeddingsResponse{}, nil
}
func (p scriptedProvider) Chat(context.Context, gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	return p.resp, nil
}
func (p scriptedProvider) ChatStream(_ context.Context, _ gw.ChatCompletionRequest, onChunk func(gw.ChatResponseChunk) error) error {
	for _, c := range p.chunks {
		if err := onChunk(c); err != nil {
			return err
		}
	}
	return nil
}

func recordResponseChoices(t *testing.T, run func()) string {
	t.Helper()
	prevCfg := telemetry.GetGlobalTracingConfig()
	telemetry.SetGlobalTracingConfig(&telemetry.TracingConfig{TraceProviderCalls: true})
	defer telemetry.SetGlobalTracingConfig(prevCfg)
	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	prevTP := telemetry.GetGlobalTracerProvider()
	telemetry.SetGlobalTracerProvider(tp)
	defer telemetry.SetGlobalTracerProvider(prevTP)

	run()

	for _, s := range exporter.GetSpans() {
		for _, a := range s.Attributes {
			if string(a.Key) == "llm.response.choices" {
				return a.Value.AsString()
			}
		}
	}
	t.Fatal("no span carried llm.response.choices")
	return ""
}

// TestChatStreamRecordsToolCallsLikeChat drives a streamed tool-call response
// through the middleware and requires the span payload to be identical to the
// one the non-streaming Chat path records for the same response.
func TestChatStreamRecordsToolCallsLikeChat(t *testing.T) {
	calls := []gw.ToolCall{
		call("call_a", "get_weather", `{"city":"Paris"}`),
		call("call_b", "get_time", `{"tz":"CET"}`),
	}
	fragments := []gw.ChoiceDelta{
		toolDelta(0, frag(0, "call_a", "get_weather", "")),
		toolDelta(0, frag(1, "call_b", "get_time", "")),
		toolDelta(0, frag(0, "", "", `{"city":"Paris"}`)),
		toolDelta(0, frag(1, "", "", `{"tz":"CET"}`)),
		finish(0, "tool_calls"),
	}
	tests := []struct {
		name    string
		deltas  []gw.ChoiceDelta
		content []gw.ContentPart // what the non-streamed response carries
	}{
		{
			// The prod case: OpenAI returns "content": null with tool_calls.
			name:   "tool calls only",
			deltas: fragments,
		},
		{
			name:    "text then tool calls",
			deltas:  append([]gw.ChoiceDelta{textDelta(0, "Checking.")}, fragments...),
			content: []gw.ContentPart{{Type: "text", Text: ptr("Checking.")}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := scriptedProvider{
				chunks: chunks(tt.deltas...),
				resp: gw.ChatCompletionResponse{Model: "gpt-4o", Choices: []gw.Choice{{
					Index:        0,
					Message:      gw.Message{Role: gw.RoleAssistant, Content: tt.content, ToolCalls: calls},
					FinishReason: "tool_calls",
				}}},
			}
			req := gw.ChatCompletionRequest{Model: "gpt-4o"}

			var forwarded []gw.ToolCall
			streamed := recordResponseChoices(t, func() {
				if err := NewMiddleware(p).ChatStream(context.Background(), req, func(c gw.ChatResponseChunk) error {
					for _, ch := range c.Choices {
						forwarded = append(forwarded, ch.Delta.ToolCalls...)
					}
					return nil
				}); err != nil {
					t.Fatalf("ChatStream: %v", err)
				}
			})
			nonStreamed := recordResponseChoices(t, func() {
				if _, err := NewMiddleware(p).Chat(context.Background(), req); err != nil {
					t.Fatalf("Chat: %v", err)
				}
			})

			if streamed != nonStreamed {
				t.Fatalf("streamed payload differs from non-streamed\nstreamed:     %s\nnon-streamed: %s", streamed, nonStreamed)
			}
			// The client still receives the raw fragments, indices intact.
			if len(forwarded) != 4 || forwarded[0].Index == nil || *forwarded[1].Index != 1 {
				t.Fatalf("forwarded fragments altered: %+v", forwarded)
			}
		})
	}
}

// TestChatStreamTextOnlyPayloadUnchanged pins the exact payload text-only
// streams recorded before tool calls were added to the rebuild.
func TestChatStreamTextOnlyPayloadUnchanged(t *testing.T) {
	got := recordResponseChoices(t, func() {
		if err := NewMiddleware(fakeStreamProvider{}).ChatStream(context.Background(), gw.ChatCompletionRequest{Model: "gpt-4o"}, func(gw.ChatResponseChunk) error { return nil }); err != nil {
			t.Fatalf("ChatStream: %v", err)
		}
	})
	const want = `[{"index":0,"message":{"role":"assistant","content":[{"type":"text","text":"Hello world"}]},"finish_reason":"stop"}]`
	if got != want {
		t.Fatalf("text-only payload changed\n got %s\nwant %s", got, want)
	}
}
