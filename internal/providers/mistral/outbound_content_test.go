package mistral

import (
	"encoding/json"
	"testing"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
)

func nativePart(typ, raw string) gw.ContentPart {
	native := json.RawMessage(raw)
	return gw.ContentPart{Type: typ, ProviderJSON: &native}
}

// Only chunks Mistral accepts are forwarded natively. Another provider's
// native parts (after a fallback or a client replay) are dropped, so Mistral
// never refuses the request over them, and the text still goes out.
func TestOutboundContentForwardsOnlyMistralChunks(t *testing.T) {
	mistralThinking := nativePart("thinking", `{"type":"thinking","thinking":[{"type":"text","text":"trace"}]}`)
	anthropicThinking := nativePart("thinking", `{"type":"thinking","thinking":"secret","signature":"sig"}`)
	redacted := nativePart("redacted_thinking", `{"type":"redacted_thinking","data":"opaque"}`)
	openAISequence := nativePart("openai_responses_output", `[{"type":"reasoning","encrypted_content":"x"}]`)
	text := gw.Text("answer")

	for _, tc := range []struct {
		name  string
		parts []gw.ContentPart
		want  string
	}{
		{"mistral thinking kept", []gw.ContentPart{mistralThinking, text}, `[{"type":"thinking","thinking":[{"type":"text","text":"trace"}]},{"text":"answer","type":"text"}]`},
		{"anthropic thinking dropped", []gw.ContentPart{anthropicThinking, text}, `"answer"`},
		{"redacted thinking dropped", []gw.ContentPart{redacted, text}, `"answer"`},
		{"openai output sequence dropped", []gw.ContentPart{openAISequence, text}, `"answer"`},
		{"foreign dropped next to a mistral chunk", []gw.ContentPart{anthropicThinking, mistralThinking, openAISequence, text}, `[{"type":"thinking","thinking":[{"type":"text","text":"trace"}]},{"text":"answer","type":"text"}]`},
		{"native text kept", []gw.ContentPart{nativePart("text", `{"type":"text","text":"answer"}`)}, `[{"type":"text","text":"answer"}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := string(mistralOutboundContent(tc.parts))
			if got != tc.want {
				t.Fatalf("content = %s, want %s", got, tc.want)
			}
		})
	}
}
