package loghistory

import (
	"strings"
	"testing"
)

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
