package agents

import (
	"errors"
	"fmt"
	"io"
	"os"

	"golang.org/x/term"
)

type runKind int

const (
	// kindInteractive is a multi-turn conversation at a terminal.
	kindInteractive runKind = iota
	// kindOneShot runs one turn: assistant text on stdout, the rest on stderr.
	kindOneShot
	// kindJSON runs one turn and prints one JSON event per line on stdout.
	kindJSON
)

type inputSource int

const (
	inputArgument  inputSource = iota // the [input] argument
	inputPrompt                       // typed at the interactive prompt
	inputStdinAll                     // everything piped on stdin
	inputStdinLine                    // one line typed at a terminal whose stdout is redirected
)

// termInfo is what the process can tell about its streams and environment.
type termInfo struct {
	StdinTTY  bool
	StdoutTTY bool
	StderrTTY bool
	NoColor   bool // NO_COLOR is set
	Dumb      bool // TERM=dumb
}

// runMode is every presentation decision for one invocation, derived once
// from the flags and the terminal so the rest of the command never asks
// "is this a TTY" again.
type runMode struct {
	Kind  runKind
	Input inputSource

	// FancyText and FancyUI say whether the assistant text stream and the
	// UI stream are terminals that get the rich layout. Color is decided
	// per stream on top of that.
	FancyText bool
	FancyUI   bool
	ColorUI   bool
	// SingleStream means all output goes to stdout (interactive mode).
	SingleStream bool

	Approval approvalPolicy
	// CanPrompt means a person can be asked for approvals and answers.
	CanPrompt bool
}

type modeRequest struct {
	HasInput bool
	JSON     bool
	Approval string // "", ask, approve or deny
}

func selectMode(req modeRequest, t termInfo) (runMode, error) {
	stdoutTTY := t.StdoutTTY && !t.Dumb
	stderrTTY := t.StderrTTY && !t.Dumb

	var m runMode
	switch {
	case req.JSON:
		m.Kind = kindJSON
		if !req.HasInput && t.StdinTTY {
			return m, errors.New("--json runs a single turn: pass the input as an argument or pipe it on stdin")
		}
	case !req.HasInput && t.StdinTTY && t.StdoutTTY:
		m.Kind = kindInteractive
	default:
		m.Kind = kindOneShot
	}

	switch {
	case req.HasInput:
		m.Input = inputArgument
	case m.Kind == kindInteractive:
		m.Input = inputPrompt
	case t.StdinTTY:
		m.Input = inputStdinLine
	default:
		m.Input = inputStdinAll
	}

	switch m.Kind {
	case kindInteractive:
		m.SingleStream = true
		m.FancyText, m.FancyUI = stdoutTTY, stdoutTTY
		m.ColorUI = stdoutTTY && !t.NoColor
		m.CanPrompt = true
	case kindOneShot:
		m.FancyText, m.FancyUI = stdoutTTY, stderrTTY
		m.ColorUI = stderrTTY && !t.NoColor
		// Approvals can be asked when a person is at the keyboard and
		// stdin is not carrying the input.
		m.CanPrompt = t.StdinTTY && t.StderrTTY && m.Input == inputArgument
	}

	switch req.Approval {
	case "":
		if m.CanPrompt {
			m.Approval = approvalAsk
		} else {
			m.Approval = approvalDeny
		}
	case "ask":
		if !m.CanPrompt {
			return m, errors.New("--approval ask needs a terminal to ask on; use --approval approve or --approval deny here")
		}
		m.Approval = approvalAsk
	case "approve":
		m.Approval = approvalApprove
	case "deny":
		m.Approval = approvalDeny
	default:
		return m, fmt.Errorf("unknown --approval value %q; valid: ask, approve, deny", req.Approval)
	}
	return m, nil
}

func isTerminal(stream any) bool {
	f, ok := stream.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

func detectTerm(in io.Reader, out, errOut io.Writer) termInfo {
	return termInfo{
		StdinTTY:  isTerminal(in),
		StdoutTTY: isTerminal(out),
		StderrTTY: isTerminal(errOut),
		NoColor:   os.Getenv("NO_COLOR") != "",
		Dumb:      os.Getenv("TERM") == "dumb",
	}
}

// terminalWidth returns a function reporting the current width of stream, or
// 0 when it is not a terminal.
func terminalWidth(stream any) func() int {
	f, ok := stream.(*os.File)
	if !ok {
		return func() int { return 0 }
	}
	return func() int {
		w, _, err := term.GetSize(int(f.Fd()))
		if err != nil {
			return 0
		}
		return w
	}
}
