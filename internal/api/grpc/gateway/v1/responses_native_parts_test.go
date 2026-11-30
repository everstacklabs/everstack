package v1

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
)

// Provider-native content parts never reach a Responses client, unary or
// streamed, while the stored response keeps them for the next turn.
//
// The accepted set is the Codex CLI's ContentItem (codex-rs/protocol/src/
// models.rs at openai/codex 6c7f538): input_text, input_image, input_audio,
// output_text, with no catch-all, so one unknown part fails the whole message.
// The proto shape a unary client is rendered from names text parts "text",
// which the OpenAI surface renders as output_text.
var codexContentTypes = map[string]bool{"input_text": true, "input_image": true, "input_audio": true, "output_text": true, "text": true}

// Upstream shapes: an Anthropic thinking block (as the Anthropic provider
// emits it, streamed or not) and the OpenAI Responses output sequence (as the
// OpenAI provider attaches it to a unary reply).
func anthropicThinkingPart() gw.ContentPart {
	raw := json.RawMessage(`{"type":"thinking","thinking":"secret plan","signature":"sig"}`)
	return gw.ContentPart{Type: "thinking", ProviderJSON: &raw}
}

func openAIOutputSequencePart() gw.ContentPart {
	raw := json.RawMessage(`[{"type":"reasoning","id":"rs_1","encrypted_content":"opaque","summary":[]},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"pong"}]}]`)
	return gw.ContentPart{Type: "openai_responses_output", ProviderJSON: &raw}
}

// assertCodexContent walks a client payload and fails on any message content
// part, or announced part, whose type Codex would reject, or that carries
// provider-native data.
func assertCodexContent(t *testing.T, where string, v interface{}) {
	t.Helper()
	switch x := v.(type) {
	case map[string]interface{}:
		check := func(p interface{}) {
			part, _ := p.(map[string]interface{})
			typ, _ := part["type"].(string)
			if !codexContentTypes[typ] {
				t.Fatalf("%s: content part type %q reaches the client: %v", where, typ, part)
			}
			for _, k := range []string{"provider_json", "providerJson", "thinking", "signature", "encrypted_content"} {
				if _, ok := part[k]; ok {
					t.Fatalf("%s: content part carries %q: %v", where, k, part)
				}
			}
		}
		if x["type"] == "message" {
			if content, ok := x["content"].([]interface{}); ok {
				for _, p := range content {
					check(p)
				}
			}
		}
		if part, ok := x["part"]; ok {
			check(part)
		}
		for _, child := range x {
			assertCodexContent(t, where, child)
		}
	case []interface{}:
		for _, child := range x {
			assertCodexContent(t, where, child)
		}
	}
}

func clientOutputText(resp map[string]interface{}) string {
	text := ""
	out, _ := resp["output"].([]interface{})
	for _, raw := range out {
		item, _ := raw.(map[string]interface{})
		content, _ := item["content"].([]interface{})
		for _, p := range content {
			part, _ := p.(map[string]interface{})
			if s, ok := part["text"].(string); ok {
				text += s
			}
		}
	}
	return text
}

func nativeBody(stream bool) string {
	return fmt.Sprintf(`{"model":%q,"stream":%t,"input":[{"type":"message","role":"ROLE_USER","content":[{"type":"text","text":"hi"}]}]}`, streamModelName, stream)
}

// The assistant message the provider is handed on the chained turn must
// still carry the native part: Anthropic requires its thinking blocks back.
func assertNativePartReplayed(t *testing.T, h *streamHarness, p *scriptedStream, previousID, wantType string) {
	t.Helper()
	h.postUnary(t, fmt.Sprintf(`{"model":%q,"stream":false,"previous_response_id":%q,"input":[{"type":"message","role":"ROLE_USER","content":[{"type":"text","text":"again"}]}]}`, streamModelName, previousID))
	p.mu.Lock()
	defer p.mu.Unlock()
	last := p.requests[len(p.requests)-1]
	for _, m := range last.Messages {
		if m.Role != gw.RoleAssistant {
			continue
		}
		for _, part := range m.Content {
			if part.Type == wantType && part.ProviderJSON != nil {
				return
			}
		}
	}
	t.Fatalf("the chained turn lost the %s part: %+v", wantType, last.Messages)
}

func TestResponsesUnaryHidesProviderNativeParts(t *testing.T) {
	for name, native := range map[string]gw.ContentPart{"anthropic thinking": anthropicThinkingPart(), "openai output sequence": openAIOutputSequencePart()} {
		t.Run(name, func(t *testing.T) {
			turn := gw.ChatCompletionResponse{ID: "x", Model: streamModelName, Choices: []gw.Choice{{
				Message:      gw.Message{Role: gw.RoleAssistant, Content: []gw.ContentPart{native, gw.Text("pong")}},
				FinishReason: "stop",
			}}, Usage: gw.Usage{PromptTokens: 3, CompletionTokens: 1, TotalTokens: 4}}
			p := &scriptedStream{unary: []gw.ChatCompletionResponse{turn}}
			h := newStreamHarness(t, p)
			final := h.postUnary(t, nativeBody(false))
			assertCodexContent(t, "unary response", final)
			if got := clientOutputText(final); got != "pong" {
				t.Fatalf("output text = %q, want pong", got)
			}
			id, _ := final["id"].(string)
			assertNativePartReplayed(t, h, p, id, native.Type)
		})
	}
}

func TestResponsesStreamHidesProviderNativeParts(t *testing.T) {
	for name, native := range map[string]gw.ContentPart{"anthropic thinking": anthropicThinkingPart(), "openai output sequence": openAIOutputSequencePart()} {
		t.Run(name, func(t *testing.T) {
			nativeChunk := gw.ChatResponseChunk{ID: "c", Model: streamModelName, Choices: []gw.ChoiceDelta{{Delta: gw.Message{Role: gw.RoleAssistant, Content: []gw.ContentPart{native}}}}}
			// The native part arrives first (Anthropic streams thinking before
			// text), then the text grows across two deltas.
			p := &scriptedStream{turns: [][]gw.ChatResponseChunk{{nativeChunk, textChunk("po"), textChunk("ng"), finishChunk("stop", 3, 1)}}}
			h := newStreamHarness(t, p)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			all := drain(t, h.postStreamBody(t, ctx, nativeBody(true)))
			acc := &sdkAccumulator{t: t}
			for _, ev := range all {
				acc.apply(ev)
				var m map[string]interface{}
				if err := json.Unmarshal([]byte(ev.data), &m); err != nil {
					continue
				}
				assertCodexContent(t, ev.name, m)
				// A text delta addresses the client's content, where the
				// output_text part is the first and only one.
				if ev.name == "response.output_text.delta" {
					if ci, _ := m["content_index"].(float64); ci != 0 {
						t.Fatalf("text delta content_index = %v, want 0: %s", ci, ev.data)
					}
				}
			}
			if acc.terminal != "response.completed" {
				t.Fatalf("terminal = %s, events %v", acc.terminal, names(all))
			}
			if got := clientOutputText(acc.final); got != "pong" {
				t.Fatalf("final output text = %q, want pong", got)
			}
			id, _ := acc.final["id"].(string)
			// The chained turn goes to the unary script, which answers by default.
			assertNativePartReplayed(t, h, p, id, native.Type)
		})
	}
}
