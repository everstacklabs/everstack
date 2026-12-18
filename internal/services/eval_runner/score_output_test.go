package eval_runner

import "testing"

// TestScoreOutput_BuiltinExactMatch exercises the shared scorer dispatch that
// both the background runner (processItem) and the synchronous ScoreOutput RPC
// rely on. The builtin path touches no DB/sandbox, so a zero-value Runner is
// sufficient.
func TestScoreOutput_BuiltinExactMatch(t *testing.T) {
	r := &Runner{}

	cfg := ScoreConfig{
		ID:       "cfg-1",
		Name:     "ExactMatch",
		DataType: "builtin_exact_match",
	}

	t.Run("match", func(t *testing.T) {
		scores := r.ScoreOutput(nil, "tenant-1", "playground-test", ScoreInput{
			Output:         "hello",
			ExpectedOutput: "hello",
		}, []ScoreConfig{cfg})

		if got, ok := scores["ExactMatch"].(bool); !ok || got != true {
			t.Fatalf("expected ExactMatch=true, got %#v", scores["ExactMatch"])
		}
		if _, ok := scores["ExactMatch_reason"]; !ok {
			t.Fatalf("expected a reason for the score, got none: %#v", scores)
		}
		if _, ok := scores["ExactMatch_error"]; ok {
			t.Fatalf("did not expect an error key: %#v", scores)
		}
	})

	t.Run("mismatch", func(t *testing.T) {
		scores := r.ScoreOutput(nil, "tenant-1", "playground-test", ScoreInput{
			Output:         "hello",
			ExpectedOutput: "goodbye",
		}, []ScoreConfig{cfg})

		if got, ok := scores["ExactMatch"].(bool); !ok || got != false {
			t.Fatalf("expected ExactMatch=false, got %#v", scores["ExactMatch"])
		}
	})

	t.Run("no configs returns empty", func(t *testing.T) {
		scores := r.ScoreOutput(nil, "tenant-1", "playground-test", ScoreInput{Output: "x"}, nil)
		if len(scores) != 0 {
			t.Fatalf("expected empty scores, got %#v", scores)
		}
	})
}

// The same completion can arrive as text from a run and as content
// blocks from a captured gateway trace. Compare the answer a person read.
func TestCapturedTextReference(t *testing.T) {
	blocks := []any{
		map[string]any{"type": "text", "text": "Refunds take "},
		map[string]any{"type": "text", "text": "7 days."},
	}
	message := map[string]any{"role": "assistant", "content": blocks}
	plain := map[string]any{"content": "Refunds take 7 days."}
	cfg := ScoreConfig{ID: "match", Name: "same", DataType: "builtin_exact_match"}
	for _, pair := range []ScoreInput{
		{Output: message, ExpectedOutput: plain},
		{Output: plain, ExpectedOutput: message},
	} {
		got := new(Runner).ScoreOutput(nil, "tenant-1", "captures", pair, []ScoreConfig{cfg})
		if got["same"] != true {
			t.Errorf("equivalent answers differed: %#v", got)
		}
	}
	if text := templateText(message); text != plain["content"] {
		t.Errorf("reference substitution: %s", text)
	}
	// Mixed parts must not be silently reduced to a partial answer.
	mixed := map[string]any{"role": "assistant", "content": append(blocks, map[string]any{"type": "image_url", "image_url": "x"})}
	if toStringForScore(mixed) == plain["content"] {
		t.Error("image part was discarded")
	}
	structured := map[string]any{"content": blocks, "currency": "USD"}
	if toStringForScore(structured) == plain["content"] {
		t.Error("structured response was reduced to text")
	}
}
