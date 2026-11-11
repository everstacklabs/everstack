package agents

import (
	"strings"
	"testing"
)

func TestSelectMode(t *testing.T) {
	allTTY := termInfo{StdinTTY: true, StdoutTTY: true, StderrTTY: true}
	piped := termInfo{}

	cases := []struct {
		name string
		req  modeRequest
		term termInfo
		want runMode
		err  string
	}{
		{
			name: "terminal, no input: interactive",
			term: allTTY,
			want: runMode{Kind: kindInteractive, Input: inputPrompt, FancyText: true, FancyUI: true, ColorUI: true, SingleStream: true, Approval: approvalAsk, CanPrompt: true},
		},
		{
			name: "terminal with NO_COLOR: interactive, rich layout, no color",
			term: termInfo{StdinTTY: true, StdoutTTY: true, StderrTTY: true, NoColor: true},
			want: runMode{Kind: kindInteractive, Input: inputPrompt, FancyText: true, FancyUI: true, SingleStream: true, Approval: approvalAsk, CanPrompt: true},
		},
		{
			name: "dumb terminal: interactive but plain",
			term: termInfo{StdinTTY: true, StdoutTTY: true, StderrTTY: true, Dumb: true},
			want: runMode{Kind: kindInteractive, Input: inputPrompt, SingleStream: true, Approval: approvalAsk, CanPrompt: true},
		},
		{
			name: "terminal with input: one-shot, can still ask for approval",
			req:  modeRequest{HasInput: true},
			term: allTTY,
			want: runMode{Kind: kindOneShot, Input: inputArgument, FancyText: true, FancyUI: true, ColorUI: true, Approval: approvalAsk, CanPrompt: true},
		},
		{
			name: "everything piped with input: plain one-shot, approvals denied",
			req:  modeRequest{HasInput: true},
			term: piped,
			want: runMode{Kind: kindOneShot, Input: inputArgument, Approval: approvalDeny},
		},
		{
			name: "piped stdin, terminal output: input from stdin, nobody to ask",
			term: termInfo{StdoutTTY: true, StderrTTY: true},
			want: runMode{Kind: kindOneShot, Input: inputStdinAll, FancyText: true, FancyUI: true, ColorUI: true, Approval: approvalDeny},
		},
		{
			name: "stdout piped, terminal stdin and stderr: plain text, rich stderr",
			req:  modeRequest{HasInput: true},
			term: termInfo{StdinTTY: true, StderrTTY: true},
			want: runMode{Kind: kindOneShot, Input: inputArgument, FancyUI: true, ColorUI: true, Approval: approvalAsk, CanPrompt: true},
		},
		{
			name: "stdout piped, no input: one line typed at the terminal",
			term: termInfo{StdinTTY: true, StderrTTY: true},
			want: runMode{Kind: kindOneShot, Input: inputStdinLine, FancyUI: true, ColorUI: true, Approval: approvalDeny},
		},
		{
			name: "json with input",
			req:  modeRequest{HasInput: true, JSON: true},
			term: allTTY,
			want: runMode{Kind: kindJSON, Input: inputArgument, Approval: approvalDeny},
		},
		{
			name: "json with piped stdin",
			req:  modeRequest{JSON: true},
			term: piped,
			want: runMode{Kind: kindJSON, Input: inputStdinAll, Approval: approvalDeny},
		},
		{
			name: "json at a terminal without input is refused",
			req:  modeRequest{JSON: true},
			term: allTTY,
			err:  "--json runs a single turn",
		},
		{
			name: "explicit approve in a pipe",
			req:  modeRequest{HasInput: true, Approval: "approve"},
			term: piped,
			want: runMode{Kind: kindOneShot, Input: inputArgument, Approval: approvalApprove},
		},
		{
			name: "explicit deny at a terminal",
			req:  modeRequest{Approval: "deny"},
			term: allTTY,
			want: runMode{Kind: kindInteractive, Input: inputPrompt, FancyText: true, FancyUI: true, ColorUI: true, SingleStream: true, Approval: approvalDeny, CanPrompt: true},
		},
		{
			name: "ask without a terminal is refused",
			req:  modeRequest{HasInput: true, Approval: "ask"},
			term: piped,
			err:  "--approval ask needs a terminal",
		},
		{
			name: "ask in json mode is refused",
			req:  modeRequest{HasInput: true, JSON: true, Approval: "ask"},
			term: allTTY,
			err:  "--approval ask needs a terminal",
		},
		{
			name: "unknown approval value",
			req:  modeRequest{HasInput: true, Approval: "maybe"},
			term: allTTY,
			err:  `unknown --approval value "maybe"`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := selectMode(tc.req, tc.term)
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("error = %v, want one containing %q", err, tc.err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Errorf("mode mismatch\n got: %+v\nwant: %+v", got, tc.want)
			}
		})
	}
}
