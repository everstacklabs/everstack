package sandbox

import "testing"

func TestShellQuoteArgs(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "empty", args: []string{""}, want: "''"},
		{name: "spaces", args: []string{"two words"}, want: "'two words'"},
		{name: "single quote", args: []string{"it's"}, want: "'it'\\''s'"},
		{name: "dollar", args: []string{"$HOME"}, want: "'$HOME'"},
		{name: "backticks", args: []string{"`date`"}, want: "'`date`'"},
		{name: "newline", args: []string{"line one\nline two"}, want: "'line one\nline two'"},
		{name: "multiple", args: []string{"sh", "-c", `echo "$HOME"`}, want: `'sh' '-c' 'echo "$HOME"'`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := shellQuoteArgs(test.args); got != test.want {
				t.Fatalf("shellQuoteArgs(%q) = %q, want %q", test.args, got, test.want)
			}
		})
	}
}
