package server

import (
	"strings"
	"testing"
)

func TestCleanClientName(t *testing.T) {
	cases := map[string]string{
		"  claude-code  ":       "claude-code",
		"codex\x00\x1b[31m":     "codex[31m",
		strings.Repeat("a", 80): strings.Repeat("a", 64),
		"":                      "",
	}
	for in, want := range cases {
		if got := cleanClientName(in); got != want {
			t.Errorf("cleanClientName(%q) = %q, want %q", in, got, want)
		}
	}
}
