package loghistory

import (
	"strings"
	"testing"
)

func TestEnvironmentRedactor(t *testing.T) {
	redact := EnvironmentRedactor(map[string]string{
		"DEBUG":          "1",
		"NODE_ENV":       "production",
		"OPENAI_API_KEY": "sk-proj-abcdefghijklmnopqrstuv",
		"PASSWORD":       "hunter2",
		"DB_PASS":        "1234",
		"FALLBACK_TOKEN": "abc",
		"MISC":           "a9GvT2pQ",
		"SHORT":          "a9GvT2p",
		"MIXED":          "aGv-Type",
		"PUBLIC_URL":     "https://example.test:3010",
		"SERVICE_URL":    "https://u:p@example.test",
		"MULTILINE_KEY":  "top\r\nopaque-part\r\nbottom",
	}, map[string]string{
		"WEBHOOK_METHOD": "POST",
		"WEBHOOK_BODY":   "production\nRequestBody123",
		"webhook_token":  "spoofedKey123",
	})
	for _, tc := range []struct{ input, want string }{
		{"2026-12-13 service started in production on port 3010", "2026-12-13 service started in production on port 3010"},
		{"POST RequestBody123 spoofedKey123", "POST RequestBody123 spoofedKey123"},
		{"sk-proj-abcdefghijklmnopqrstuv hunter2 1234", "[REDACTED] [REDACTED] [REDACTED]"},
		{"abc a9GvT2pQ a9GvT2p aGv-Type", "abc [REDACTED] a9GvT2p [REDACTED]"},
		{"https://example.test:3010 https://u:p@example.test", "https://example.test:3010 [REDACTED]"},
		{"top\r\nopaque-part\r\nbottom", "[REDACTED]"},
		{"top opaque-part bottom", "top [REDACTED] bottom"},
	} {
		if got := redact(tc.input); got != tc.want {
			t.Errorf("redact(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestRedactQuotedValuesAndArgumentBoundaries(t *testing.T) {
	cases := []struct{ name, input, want string }{
		{"JSON escaped quote", `{"password":"ab\"cdSECRET","status":"ok"}`, `{"password":"[REDACTED]","status":"ok"}`},
		{"JSON escaped backslash", `{"password":"ab\\","status":"ok"}`, `{"password":"[REDACTED]","status":"ok"}`},
		{"shell single quote", "run --password 'a b c' --verbose", "run --password '[REDACTED]' --verbose"},
		{"shell short flag", "run -p\"x y\" next", "run -p\"[REDACTED]\" next"},
		{"shell assignment", `PASSWORD="ab\"cdSECRET" cmd`, `PASSWORD="[REDACTED]" cmd`},
		{"shell single quote is literal", `PASSWORD='a\' cmd`, "PASSWORD='[REDACTED]' cmd"},
		{"shell concatenated segments", `run --password 'first'\''last SECRET' next`, "run --password '[REDACTED]' next"},
		{"shell escaped space", `run --password first\ second next`, "run --password [REDACTED] next"},
		{"multiline shell argument", "run --password 'first\nlast SECRET' next", "run --password '[REDACTED]' next"},
		{"unfinished quote", `run --password "first SECRET`, `run --password "[REDACTED]`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := RedactString(tc.input); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
