package cmdutil

import (
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/output"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// Interactive reports whether both output streams are human-facing terminals.
func Interactive(cmd *cobra.Command) bool {
	if cmd == nil || os.Getenv("CI") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	for _, w := range []io.Writer{cmd.OutOrStdout(), cmd.ErrOrStderr()} {
		if f, ok := w.(*os.File); !ok || !term.IsTerminal(int(f.Fd())) {
			return false
		}
	}
	p, err := Printer(cmd)
	return err == nil && p.Format == output.FormatTable
}

var safeWord = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]*$`)

// Next prints a copyable command. Omit suggestions containing arbitrary shell
// syntax, control characters or identifiers that would be parsed as flags.
func Next(cmd *cobra.Command, words ...string) {
	if !Interactive(cmd) {
		return
	}
	for _, word := range words {
		if !safeWord.MatchString(word) {
			return
		}
	}
	fmt.Fprintln(cmd.ErrOrStderr(), "Next: evs "+strings.Join(words, " "))
}

// Only one animation may own the terminal line. An operation spanning several
// calls (e.g. a polling loop) takes precedence over its individual requests.
var progressLine sync.Mutex

type Progress struct {
	mu         sync.Mutex
	label      string
	stop, done chan struct{}
	once       sync.Once
}

// StartProgress accepts a short, single-line label. Stop it before printing.
func StartProgress(cmd *cobra.Command, label string) *Progress {
	if !Interactive(cmd) || os.Getenv("EVS_NO_PROGRESS") != "" {
		return nil
	}
	return startProgress(cmd.ErrOrStderr(), label, !NoColor(cmd) && os.Getenv("NO_COLOR") == "")
}

func startProgress(w io.Writer, label string, color bool) *Progress {
	if !progressLine.TryLock() {
		return nil
	}
	p := &Progress{label: label, stop: make(chan struct{}), done: make(chan struct{})}
	go p.render(w, color)
	return p
}

func (p *Progress) Update(label string) {
	if p != nil {
		p.mu.Lock()
		p.label = label
		p.mu.Unlock()
	}
}

func (p *Progress) Stop() {
	if p != nil {
		p.once.Do(func() {
			close(p.stop)
			<-p.done
			progressLine.Unlock()
		})
	}
}

func (p *Progress) render(w io.Writer, color bool) {
	defer close(p.done)
	start := time.Now()
	// Fast commands should finish without flashing a spinner.
	timer := time.NewTimer(200 * time.Millisecond)
	defer timer.Stop()
	frames := []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")
	const clearLine = "\r\033[2K"
	for i := 0; ; i++ {
		select {
		case <-p.stop:
			if i > 0 {
				fmt.Fprint(w, clearLine)
			}
			return
		case <-timer.C:
		}
		p.mu.Lock()
		label := p.label
		p.mu.Unlock()
		elapsed := time.Since(start).Truncate(time.Second).String()
		frame := string(frames[i%len(frames)])
		if color {
			frame = "\033[36m" + frame + "\033[0m"
		}
		if f, ok := w.(*os.File); ok {
			if width, _, err := term.GetSize(int(f.Fd())); err == nil && width > 0 {
				// Labels are ASCII. Leave a column free to avoid wrapping.
				label = label[:min(len(label), max(0, width-5-len(elapsed)))]
			}
		}
		fmt.Fprintf(w, "%s%s %s  %s", clearLine, frame, label, elapsed)
		timer.Reset(90 * time.Millisecond)
	}
}

var rpcWords = regexp.MustCompile(`([a-z0-9])([A-Z])`)
var rpcActions = map[string]string{
	"List": "Loading", "Get": "Fetching", "Create": "Creating", "Update": "Updating",
	"Delete": "Deleting", "Deploy": "Deploying", "Invoke": "Invoking", "Execute": "Executing",
	"Run": "Running", "Start": "Starting", "Stop": "Stopping", "Revive": "Starting",
	"Recreate": "Recreating", "Terminate": "Terminating", "Destroy": "Destroying",
	"Fork": "Forking", "Capture": "Capturing", "Restore": "Restoring", "Publish": "Publishing",
	"Finalize": "Finalizing", "Upload": "Uploading", "Search": "Searching", "Query": "Querying",
	"Add": "Adding", "Remove": "Removing", "Test": "Testing", "Validate": "Validating",
}

// Use only the compiled procedure name. Never render request fields or headers.
func requestProgress(cmd *cobra.Command) connect.UnaryInterceptorFunc {
	if !Interactive(cmd) || os.Getenv("EVS_NO_PROGRESS") != "" {
		return nil
	}
	w, color := cmd.ErrOrStderr(), !NoColor(cmd) && os.Getenv("NO_COLOR") == ""
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			verb, subject, _ := strings.Cut(rpcWords.ReplaceAllString(path.Base(req.Spec().Procedure), "$1 $2"), " ")
			if action, ok := rpcActions[verb]; ok && subject != "" {
				defer startProgress(w, action+" "+strings.ToLower(subject), color).Stop()
			}
			return next(ctx, req)
		}
	}
}
