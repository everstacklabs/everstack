package agents

import (
	"testing"
	"time"
)

func TestCompactArgs(t *testing.T) {
	long := "The quick brown fox jumps over the lazy dog and keeps running far past the limit"
	cases := []struct {
		name, raw, want string
	}{
		{"empty", "", ""},
		{"empty object", "{}", ""},
		{"null", "null", ""},
		{"keeps key order", `{"path":"a.txt","content":"hi","mode":420}`, `path: "a.txt", content: "hi", mode: 420`},
		{"bool and null", `{"recursive":true,"limit":null}`, `recursive: true, limit: null`},
		{"collapses newlines in strings", `{"command":"ls -la\n  /tmp"}`, `command: "ls -la /tmp"`},
		{"cuts long strings", `{"q":"` + long + `"}`, `q: "The quick brown fox jumps over the lazy dog and keeps runni…"`},
		{"short array inline", `{"ids":[1,2,3]}`, `ids: [1,2,3]`},
		{"long array counted", `{"tasks":["` + long + `","` + long + `"]}`, `tasks: [2 items]`},
		{"short object inline", `{"opts":{"a":1}}`, `opts: {"a":1}`},
		{"long object elided", `{"opts":{"a":"` + long + `"}}`, `opts: {…}`},
		{"not an object", "  plain\n text ", "plain text"},
		{"broken json falls back to text", `{"a": `, `{"a":`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := compactArgs(tc.raw, "…"); got != tc.want {
				t.Errorf("compactArgs(%q)\n got: %s\nwant: %s", tc.raw, got, tc.want)
			}
		})
	}
}

func TestTruncate(t *testing.T) {
	cases := []struct {
		in       string
		max      int
		ellipsis string
		want     string
	}{
		{"short", 10, "…", "short"},
		{"exactly ten", 11, "…", "exactly ten"},
		{"one two three", 8, "…", "one two…"},
		{"one two three", 8, "...", "one t..."},
		{"héllo wörld", 6, "…", "héllo…"},
		{"anything", 0, "…", "anything"},
	}
	for _, tc := range cases {
		if got := truncate(tc.in, tc.max, tc.ellipsis); got != tc.want {
			t.Errorf("truncate(%q, %d) = %q, want %q", tc.in, tc.max, got, tc.want)
		}
	}
}

func TestFormatDuration(t *testing.T) {
	cases := map[int64]string{
		-5:     "0ms",
		0:      "0ms",
		412:    "412ms",
		999:    "999ms",
		1000:   "1.0s",
		2140:   "2.1s",
		59_900: "59.9s",
		72_000: "1m 12s",
	}
	for ms, want := range cases {
		if got := formatDuration(ms); got != want {
			t.Errorf("formatDuration(%d) = %q, want %q", ms, got, want)
		}
	}
}

func TestFormatCount(t *testing.T) {
	cases := map[int64]string{0: "0", 87: "87", 999: "999", 1000: "1,000", 12345: "12,345", 1234567: "1,234,567", -4200: "-4,200"}
	for n, want := range cases {
		if got := formatCount(n); got != want {
			t.Errorf("formatCount(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestRelativeTime(t *testing.T) {
	now := time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		ago  time.Duration
		want string
	}{
		{10 * time.Second, "just now"},
		{5 * time.Minute, "5m ago"},
		{3 * time.Hour, "3h ago"},
		{50 * time.Hour, "2d ago"},
		{90 * 24 * time.Hour, "2026-08-13"},
	}
	for _, tc := range cases {
		if got := relativeTime(now.Add(-tc.ago), now); got != tc.want {
			t.Errorf("relativeTime(-%s) = %q, want %q", tc.ago, got, tc.want)
		}
	}
	if got := relativeTime(time.Time{}, now); got != "-" {
		t.Errorf("relativeTime(zero) = %q, want -", got)
	}
}

func TestResumeCommand(t *testing.T) {
	cases := map[string]string{
		"support-agent": "evs agents run support-agent --session s1",
		"test 2":        "evs agents run 'test 2' --session s1",
		"it's":          `evs agents run 'it'\''s' --session s1`,
	}
	for name, want := range cases {
		if got := resumeCommand(name, "s1"); got != want {
			t.Errorf("resumeCommand(%q) = %q, want %q", name, got, want)
		}
	}
}
