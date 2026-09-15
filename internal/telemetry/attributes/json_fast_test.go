package attributes

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
)

// TestPlatformMarshalMatchesStdlib requires platformMarshal (sonic on
// linux/amd64+cgo, goccy elsewhere) to produce byte-identical output to
// encoding/json on every payload shape the gateway stores in spans. This is
// the guard that makes the marshal swap a pure speed change with zero data
// impact: if any shape diverges, this test fails and the swap must be scoped,
// not shipped.
func TestPlatformMarshalMatchesStdlib(t *testing.T) {
	text := "Hello <world> & \"friends\" — unicode: héllo, emoji 🎉, newline\ntab\there, slash \\ and \u0001 control"
	toolArgs := `{"location": "Paris & London", "units": "metric", "nested": {"a": [1, 2.5, true, null, "x<y"]}}`

	cases := map[string]interface{}{
		"messages": []gw.Message{
			{Role: gw.RoleSystem, Content: []gw.ContentPart{gw.Text("You are helpful. <system>")}},
			{Role: gw.RoleUser, Content: []gw.ContentPart{gw.Text(text)}},
			{
				Role:    gw.RoleAssistant,
				Content: []gw.ContentPart{gw.Text("Let me check that for you.")},
				ToolCalls: []gw.ToolCall{
					{ID: "call_1", Type: "function", Function: gw.ToolCallFunction{Name: "get_weather", Arguments: toolArgs}},
				},
			},
			{
				Role: gw.RoleTool,
				Content: []gw.ContentPart{
					{Type: "text", Text: strPtr("72°F & sunny"), ToolCallID: strPtr("call_1")},
				},
			},
		},
		"choices": []gw.Choice{
			{
				Index:        0,
				Message:      gw.Message{Role: gw.RoleAssistant, Content: []gw.ContentPart{gw.Text("Final answer with \"quotes\" & <tags>")}},
				FinishReason: "stop",
			},
			{Index: 1, Message: gw.Message{Role: gw.RoleAssistant}, FinishReason: "length"},
		},
		"usage": gw.Usage{
			PromptTokens:     123456,
			CompletionTokens: 789,
			TotalTokens:      124245,
			PromptDetails:    &gw.TokenDetails{CachedTokens: 100000, CacheReadTokens: 100000, TextTokens: 23456},
		},
		"sampling": gw.SamplingParams{Temperature: 0.699999988079071, TopP: 0.8999999761581421, MaxTokens: 4096},
		"generic_map": map[string]interface{}{
			"string":  "a<b>c&d\"e\\f",
			"int":     9223372036854775807,
			"float":   0.30000000000000004,
			"bool":    true,
			"nil":     nil,
			"unicode": "日本語 🎉 café",
			"nested":  map[string]interface{}{"list": []interface{}{1, "two", 3.5, nil, map[string]interface{}{}}},
			"empty":   "",
		},
		"big_text": strings.Repeat("lorem ipsum dolor sit amet <>&\" — ", 2000),
	}

	for name, v := range cases {
		std, stdErr := json.Marshal(v)
		fast, fastErr := platformMarshal(v)
		if (stdErr == nil) != (fastErr == nil) {
			t.Fatalf("%s: error mismatch std=%v fast=%v", name, stdErr, fastErr)
		}
		if stdErr != nil {
			continue
		}
		if string(std) != string(fast) {
			t.Errorf("%s: output differs\nstd : %.300s\nfast: %.300s", name, std, fast)
		}
	}
}

// TestSerializeToJSONUsesPlatformMarshal ties the public helper to the same
// guarantee through the exact function the hot path calls.
func TestSerializeToJSONUsesPlatformMarshal(t *testing.T) {
	v := map[string]interface{}{"a": "x<y>&\"z\"", "n": 42, "f": 1.5}
	if got, want := SerializeToJSON(v), string(mustStdMarshal(t, v)); got != want {
		t.Errorf("SerializeToJSON differs from stdlib:\n got: %s\nwant: %s", got, want)
	}
}

func mustStdMarshal(t *testing.T, v interface{}) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("stdlib marshal failed: %v", err)
	}
	return b
}

// BenchmarkSerializePayload quantifies the marshal swap on a representative
// gateway payload (20 chat messages). Run with -benchmem to compare
// allocs against encoding/json.
func BenchmarkSerializePayload(b *testing.B) {
	msgs := make([]gw.Message, 0, 20)
	for i := 0; i < 20; i++ {
		msgs = append(msgs, gw.Message{
			Role:    gw.RoleUser,
			Content: []gw.ContentPart{gw.Text(strings.Repeat("benchmark payload text with <html> & \"chars\" ", 8))},
		})
	}
	b.Run("platform", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if _, err := platformMarshal(msgs); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("stdlib", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if _, err := json.Marshal(msgs); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// sizedPayload builds a synthetic message payload of approximately sizeBytes
// for cost modeling across typical (2KB), large (100KB) and outlier (1MB)
// trace payloads.
func sizedPayload(sizeBytes int) []gw.Message {
	unit := "lorem ipsum dolor sit amet <tag> & \"quoted\" — café 🎉 "
	reps := sizeBytes/len(unit) + 1
	return []gw.Message{
		gw.NewMessage(gw.RoleSystem, gw.Text("You are helpful.")),
		gw.NewMessage(gw.RoleUser, gw.Text(strings.Repeat(unit, reps))),
	}
}

// BenchmarkMarshalBySize measures per-request marshal cost by payload size.
// This is the raw input to the trace-blob perf calculation.
func BenchmarkMarshalBySize(b *testing.B) {
	for _, size := range []int{2 * 1024, 100 * 1024, 1024 * 1024} {
		msgs := sizedPayload(size)
		raw, err := json.Marshal(msgs)
		if err != nil {
			b.Fatal(err)
		}
		b.Run(strings.ReplaceAll(humanBytes(len(raw)), " ", ""), func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(raw)))
			for i := 0; i < b.N; i++ {
				if _, err := platformMarshal(msgs); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkGzipBySize measures one-shot gzip cost (the blob upload path) at
// DefaultCompression and BestSpeed, by payload size.
func BenchmarkGzipBySize(b *testing.B) {
	for _, size := range []int{2 * 1024, 100 * 1024, 1024 * 1024} {
		msgs := sizedPayload(size)
		raw, err := json.Marshal(msgs)
		if err != nil {
			b.Fatal(err)
		}
		for _, level := range []int{gzip.DefaultCompression, gzip.BestSpeed} {
			b.Run(strings.ReplaceAll(humanBytes(len(raw)), " ", "")+levelName(level), func(b *testing.B) {
				b.ReportAllocs()
				b.SetBytes(int64(len(raw)))
				for i := 0; i < b.N; i++ {
					var buf bytes.Buffer
					w, err := gzip.NewWriterLevel(&buf, level)
					if err != nil {
						b.Fatal(err)
					}
					if _, err := w.Write(raw); err != nil {
						b.Fatal(err)
					}
					if err := w.Close(); err != nil {
						b.Fatal(err)
					}
					if buf.Len() == 0 {
						b.Fatal("empty gzip output")
					}
				}
			})
		}
	}
}

// BenchmarkAnalyzeMessages measures the per-request message-walk cost.
func BenchmarkAnalyzeMessages(b *testing.B) {
	for _, size := range []int{2 * 1024, 100 * 1024} {
		msgs := sizedPayload(size)
		b.Run(strings.ReplaceAll(humanBytes(size), " ", ""), func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				_ = AnalyzeMessages(msgs)
			}
		})
	}
}

func humanBytes(n int) string {
	switch {
	case n >= 1024*1024:
		return fmt.Sprintf("%dMB", n/(1024*1024))
	case n >= 1024:
		return fmt.Sprintf("%dKB", n/1024)
	default:
		return fmt.Sprintf("%dB", n)
	}
}

func levelName(level int) string {
	if level == gzip.BestSpeed {
		return "-bestspeed"
	}
	return "-default"
}

func strPtr(s string) *string { return &s }
