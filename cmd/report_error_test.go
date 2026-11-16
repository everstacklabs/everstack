package cmd

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestUnknownTopLevelCommandIsReportedOnce(t *testing.T) {
	t.Setenv("EVS_NO_UPDATE_CHECK", "1")
	root := New(io.Discard, strings.NewReader(""), nil, nil)
	cobraOut := &bytes.Buffer{}
	root.SetOut(cobraOut)
	root.SetErr(cobraOut)
	root.SetArgs([]string{"nosuchcmd"})

	failed, err := root.ExecuteC()
	if err == nil {
		t.Fatal("ExecuteC() succeeded for an unknown command")
	}
	if cobraOut.Len() != 0 {
		t.Fatalf("cobra printed the error itself, so main would print it twice:\n%s", cobraOut.String())
	}

	reported := &bytes.Buffer{}
	ReportError(reported, failed, err)
	if n := strings.Count(reported.String(), "Error:"); n != 1 {
		t.Fatalf("error reported %d times:\n%s", n, reported.String())
	}
	if !strings.Contains(reported.String(), "Run 'evs --help' for usage.") {
		t.Fatalf("no pointer to --help:\n%s", reported.String())
	}
}

func TestReportErrorAddsHelpOnlyForCommandLineMistakes(t *testing.T) {
	root := New(io.Discard, strings.NewReader(""), nil, nil)
	for _, tc := range []struct {
		err      error
		wantHelp bool
	}{
		{errors.New("unknown flag: --bogus"), true},
		{errors.New(`accepts 1 arg(s), received 0`), true},
		{errors.New("not logged in; run `evs login` or provide EVS_API_KEY"), false},
		{errors.New("unknown command \"x\" for \"evs agents\"\n\nRun 'evs agents --help' for usage"), false},
	} {
		out := &bytes.Buffer{}
		ReportError(out, root, tc.err)
		gotHelp := strings.Count(out.String(), "--help' for usage") > strings.Count(tc.err.Error(), "--help' for usage")
		if gotHelp != tc.wantHelp {
			t.Errorf("ReportError(%q) added help = %v, want %v:\n%s", tc.err, gotHelp, tc.wantHelp, out.String())
		}
	}
}

func TestRuntimeErrorsDoNotPrintUsage(t *testing.T) {
	t.Setenv("EVS_NO_UPDATE_CHECK", "1")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_API_KEY", "")
	t.Setenv("EVS_API_URL", "")

	run := func(args ...string) string {
		root := New(io.Discard, strings.NewReader(""), nil, nil)
		out := &bytes.Buffer{}
		root.SetOut(out)
		root.SetErr(out)
		root.SetArgs(args)
		_, _ = root.ExecuteC()
		return out.String()
	}
	// Valid command line, no credentials: the command itself fails. This
	// command does not silence usage on its own, so it shows the root fix.
	if out := run("sandbox", "exec", "sandbox-1", "--", "true"); strings.Contains(out, "Usage:") {
		t.Fatalf("a runtime error printed usage:\n%s", out)
	}
}
