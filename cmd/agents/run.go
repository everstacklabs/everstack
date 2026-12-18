package agents

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	"github.com/everstacklabs/everstack/internal/cli/output"
	agentsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/fatih/color"
	"github.com/spf13/cobra"
)

type runFlags struct {
	session      string
	continueLast bool
	json         bool
	approval     string
}

func newRunCmd(options *connectionOptions) *cobra.Command {
	flags := &runFlags{}
	cmd := &cobra.Command{
		Use:   "run <name|id> [input]",
		Short: "Talk to a deployed agent from the terminal",
		Long: `Run a deployed agent.

With no input, at a terminal, this opens a conversation: type a message, watch
the agent stream its reply and call tools, and keep going in the same session.
Ctrl-C stops the running turn, Ctrl-D leaves, and /help lists the commands.

With input as an argument or piped on stdin, it runs one turn and exits. The
agent's reply goes to stdout and everything else (tool activity, usage) goes to
stderr, so the reply is safe to pipe. Colors and live status are used only on a
terminal and are turned off by NO_COLOR.

When the agent asks for approval before a tool call, you are asked in the
terminal. Where nobody can be asked (pipes, --json), the request is denied
unless --approval approve is given.`,
		Example: `  evs agents run support-agent
  evs agents run support-agent "Where is order 1042?"
  echo "Summarise this log" | evs agents run support-agent
  evs agents run support-agent "Hello" --json | jq -r 'select(.type=="llm.chunk").text_delta'
  evs agents run support-agent --session 7c1f0a3e-5d2b-4c1a-9a51-0f6a1b2c3d4e
  evs agents run support-agent --continue`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAgent(cmd, options, flags, args)
		},
	}
	cmd.Flags().StringVar(&flags.session, "session", "", "continue an existing session by id")
	cmd.Flags().BoolVarP(&flags.continueLast, "continue", "c", false, "continue the agent's most recent session")
	cmd.Flags().BoolVar(&flags.json, "json", false, "print one JSON event per line (single turn)")
	cmd.Flags().StringVar(&flags.approval, "approval", "", "how to answer tool approval requests: ask, approve or deny (default: ask at a terminal, deny otherwise)")
	return cmd
}

func runAgent(cmd *cobra.Command, options *connectionOptions, flags *runFlags, args []string) error {
	stdin, stdout, stderr := cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr()
	jsonOutput, err := runJSONOutput(cmd)
	if err != nil {
		return err
	}

	if flags.session != "" && flags.continueLast {
		return errors.New("use either --session or --continue, not both")
	}
	input, hasInput := "", len(args) == 2
	if hasInput {
		input = strings.TrimSpace(args[1])
		if input == "" {
			return errors.New("input is empty")
		}
	}
	mode, err := selectMode(modeRequest{HasInput: hasInput, JSON: jsonOutput, Approval: flags.approval}, detectTerm(stdin, stdout, stderr))
	if err != nil {
		return err
	}

	// Read piped input before anything touches the network, so an empty
	// pipe fails fast.
	switch mode.Input {
	case inputStdinAll:
		raw, err := io.ReadAll(stdin)
		if err != nil {
			return fmt.Errorf("could not read input from stdin: %w", err)
		}
		input = strings.TrimSpace(string(raw))
	case inputStdinLine:
		fmt.Fprint(stderr, "> ")
		line, err := bufio.NewReader(stdin).ReadString('\n')
		if err != nil && line == "" {
			return fmt.Errorf("could not read input: %w", err)
		}
		input = strings.TrimSpace(line)
	}
	if mode.Kind != kindInteractive && input == "" {
		return errors.New("input is required: pass it as an argument or pipe it on stdin")
	}

	connection := *options
	connection.command = cmd
	factory, err := requireFactory(connection)
	if err != nil {
		return err
	}
	api := newPlatformAPI(factory)

	// SIGTERM and SIGHUP end the run cleanly so the terminal is restored.
	ctx, stopSignals := signal.NotifyContext(cmd.Context(), syscall.SIGTERM, syscall.SIGHUP)
	defer stopSignals()

	agent, known, err := api.ResolveAgent(ctx, args[0])
	if err != nil {
		return err
	}
	if agent == nil {
		return unknownAgentError(args[0], known)
	}

	session, resumed, err := openSession(ctx, api, agent, flags)
	if err != nil {
		return err
	}

	r := &runner{
		api:              api,
		approval:         mode.Approval,
		approvalImplicit: flags.approval == "",
		agent:            agent,
		session:          session,
		resumed:          resumed,
	}

	// Ctrl-C while a turn streams arrives as SIGINT. Inside a prompt the
	// terminal is in raw mode and the prompter sees the key instead.
	sigint := make(chan os.Signal, 2)
	signal.Notify(sigint, os.Interrupt)
	defer signal.Stop(sigint)
	interrupts := make(chan struct{}, 2)
	go func() {
		for range sigint {
			select {
			case interrupts <- struct{}{}:
			default:
			}
		}
	}()
	r.interrupts = interrupts

	if mode.Kind == kindJSON {
		r.out = newJSONRenderer(stdout)
		return turnError(r.runTurn(ctx, input))
	}

	textOut, uiOut := stdout, stderr
	if mode.SingleStream {
		uiOut = stdout
	}
	human := newHumanRenderer(humanConfig{
		Text:        ansiWriter(textOut, mode.FancyText),
		UI:          ansiWriter(uiOut, mode.FancyUI),
		Shared:      mode.FancyText && mode.FancyUI,
		Fancy:       mode.FancyUI,
		Color:       mode.ColorUI,
		Interactive: mode.Kind == kindInteractive,
		Live:        mode.FancyUI,
		Width:       terminalWidth(uiOut),
	})
	defer human.Close()
	r.out = human
	r.st = styler{color: mode.ColorUI}

	if mode.CanPrompt {
		if in, ok := stdin.(*os.File); ok {
			r.prompt = newTermPrompter(in, ansiWriter(uiOut, mode.FancyUI), terminalWidth(uiOut))
		}
	}

	human.Header(r.header(mode.Kind == kindInteractive))
	if mode.Kind == kindInteractive {
		if r.prompt == nil {
			return errors.New("an interactive session needs a terminal on stdin")
		}
		return r.interactive(ctx)
	}
	return turnError(r.runTurn(ctx, input))
}

// ansiWriter returns a writer that understands ANSI sequences on every
// platform. On Windows consoles that means going through the colorable
// writers; elsewhere the stream is used as is.
func ansiWriter(w io.Writer, terminal bool) io.Writer {
	if !terminal {
		return w
	}
	switch w {
	case io.Writer(os.Stdout):
		return color.Output
	case io.Writer(os.Stderr):
		return color.Error
	}
	return w
}

// turnError converts the outcome of a single-turn run into the command's
// error, which sets a non-zero exit code.
func turnError(res turnResult) error {
	switch {
	case res.AgentErr != "":
		return fmt.Errorf("the agent run failed: %s", res.message())
	case res.failed():
		return errors.New(res.message())
	}
	return nil
}

// runJSONOutput reports whether -o json was given on the command line. The
// output format saved in the context or EVS_OUTPUT is for list and get
// commands; applying it here would turn an interactive session into a
// single-turn JSON run.
func runJSONOutput(cmd *cobra.Command) (bool, error) {
	if local := cmd.Flags().Lookup("json"); local != nil && local.Changed {
		return local.Value.String() == "true", nil
	}
	if !cmdutil.OutputFlagSet(cmd) {
		return false, nil
	}
	printer, err := cmdutil.Printer(cmd)
	if err != nil {
		return false, err
	}
	return printer.Format == output.FormatJSON, nil
}

func unknownAgentError(ref string, known []string) error {
	if len(known) == 0 {
		return fmt.Errorf("no agent named %q, and this workspace has no agents yet; create one with `evs init` and `evs deploy`", ref)
	}
	const show = 8
	list := known
	more := ""
	if len(list) > show {
		more = fmt.Sprintf(" and %d more", len(list)-show)
		list = list[:show]
	}
	return fmt.Errorf("no agent named %q. Agents in this workspace: %s%s. Deploy a new one with `evs deploy`", ref, strings.Join(list, ", "), more)
}

// openSession returns the session to run in: a new one, the one named by
// --session, or the agent's most recent one for --continue.
func openSession(ctx context.Context, api runnerAPI, agent *agentsv1.AgentDefinition, flags *runFlags) (*agentsv1.AgentSession, bool, error) {
	switch {
	case flags.session != "":
		session, err := loadSession(ctx, api, agent, flags.session)
		return session, true, err
	case flags.continueLast:
		sessions, _, err := api.ListSessions(ctx, agent.GetId(), 20)
		if err != nil {
			return nil, false, err
		}
		for _, s := range sessions {
			// Skip sessions that cannot be continued (cancelled) and ones
			// that never ran a turn (opened and left).
			switch s.GetStatus() {
			case agentsv1.SessionStatus_SESSION_STATUS_CANCELLED, agentsv1.SessionStatus_SESSION_STATUS_CREATED:
				continue
			}
			session, err := loadSession(ctx, api, agent, s.GetId())
			return session, true, err
		}
		return nil, false, fmt.Errorf("agent %q has no session to continue; run it without --continue to start one", agent.GetName())
	default:
		session, err := api.CreateSession(ctx, agent.GetId())
		if err != nil {
			return nil, false, fmt.Errorf("could not start a session: %w", err)
		}
		return session, false, nil
	}
}
