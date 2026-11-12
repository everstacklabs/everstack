// Package chat implements gateway chat commands for the Everstack CLI.
package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	"connectrpc.com/connect"
	agentscmd "github.com/everstacklabs/everstack/cmd/agents"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	"github.com/everstacklabs/everstack/internal/cli/output"
	cliruntime "github.com/everstacklabs/everstack/internal/cli/runtime"
	gatewayv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1/gatewayconnect"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

type flags struct {
	model       string
	system      string
	temperature float32
	maxTokens   int32
	json        bool
	tempSet     bool
	maxSet      bool
}

// Result is the stable structured output for one chat completion.
type Result struct {
	Text             string `json:"text" yaml:"text"`
	Model            string `json:"model" yaml:"model"`
	LatencyMS        int64  `json:"latency_ms" yaml:"latency_ms"`
	PromptTokens     int32  `json:"prompt_tokens" yaml:"prompt_tokens"`
	CompletionTokens int32  `json:"completion_tokens" yaml:"completion_tokens"`
	TotalTokens      int32  `json:"total_tokens" yaml:"total_tokens"`
	RequestID        string `json:"request_id,omitempty" yaml:"request_id,omitempty"`
}

// New creates the `evs chat` command.
func New() *cobra.Command {
	chatFlags := &flags{}
	cmd := &cobra.Command{
		Use:   "chat [prompt]",
		Short: "Send one prompt to a routable model",
		Long: `Send one prompt through the Everstack gateway and stream the reply.

Pass the prompt as an argument or pipe it on stdin. Chat inference needs an API
key from Settings > Vault > API Keys. The token from evs login cannot run
inference.`,
		Example: `  evs chat "Explain this error" -m gpt-4o-mini
  echo "Summarise this file" | evs chat
  evs chat "Hello" --json`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			captureChangedFlags(cmd, chatFlags)
			prompt, err := readPrompt(cmd, args)
			if err != nil {
				return err
			}
			return runOneShot(cmd, chatFlags, prompt)
		},
	}
	addFlags(cmd, chatFlags)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	return cmd
}

// NewPlayground creates the chat mode used by `evs playground`.
func NewPlayground() *cobra.Command {
	chatFlags := &flags{}
	cmd := &cobra.Command{
		Use:   "chat [prompt]",
		Short: "Try routable models in a conversation",
		Long: `Try routable models in an interactive conversation.

Use /model, /models, /system, /temp, /clear, /compare, /help, and /exit to
change the session. Passing a prompt runs one turn and exits, like evs chat.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			captureChangedFlags(cmd, chatFlags)
			if len(args) > 0 || !isTerminal(cmd.InOrStdin()) {
				prompt, err := readPrompt(cmd, args)
				if err != nil {
					return err
				}
				return runOneShot(cmd, chatFlags, prompt)
			}
			jsonOutput, err := outputIsJSON(cmd, chatFlags.json)
			if err != nil {
				return err
			}
			if jsonOutput {
				return errors.New("--json runs one turn: pass the prompt as an argument or pipe it on stdin")
			}
			return runInteractive(cmd, chatFlags)
		},
	}
	addFlags(cmd, chatFlags)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	return cmd
}

func addFlags(cmd *cobra.Command, chatFlags *flags) {
	cmd.Flags().StringVarP(&chatFlags.model, "model", "m", "", "model to use (default: first routable model)")
	cmd.Flags().StringVar(&chatFlags.system, "system", "", "system prompt")
	cmd.Flags().Float32Var(&chatFlags.temperature, "temperature", 0, "sampling temperature")
	cmd.Flags().Int32Var(&chatFlags.maxTokens, "max-tokens", 0, "maximum output tokens")
	cmd.Flags().BoolVar(&chatFlags.json, "json", false, "print one JSON object")
}

func captureChangedFlags(cmd *cobra.Command, chatFlags *flags) {
	chatFlags.tempSet = cmd.Flags().Changed("temperature")
	chatFlags.maxSet = cmd.Flags().Changed("max-tokens")
}

func readPrompt(cmd *cobra.Command, args []string) (string, error) {
	if len(args) == 1 {
		prompt := strings.TrimSpace(args[0])
		if prompt == "" {
			return "", errors.New("prompt is empty")
		}
		return prompt, nil
	}
	if isTerminal(cmd.InOrStdin()) {
		return "", errors.New("prompt is required: pass it as an argument or pipe it on stdin")
	}
	raw, err := io.ReadAll(cmd.InOrStdin())
	if err != nil {
		return "", fmt.Errorf("could not read prompt from stdin: %w", err)
	}
	prompt := strings.TrimSpace(string(raw))
	if prompt == "" {
		return "", errors.New("prompt is required: pass it as an argument or pipe it on stdin")
	}
	return prompt, nil
}

func runOneShot(cmd *cobra.Command, chatFlags *flags, prompt string) error {
	factory, session, err := cmdutil.NewFactory(cmd, cliruntime.Overrides{}, 0)
	if err != nil {
		return err
	}
	if err := requireAPIKey(session); err != nil {
		return err
	}
	model, defaulted, err := resolveModel(cmd.Context(), factory.Gateway(), chatFlags.model)
	if err != nil {
		return err
	}
	jsonOutput, err := outputIsJSON(cmd, chatFlags.json)
	if err != nil {
		return err
	}
	if defaulted && !jsonOutput {
		fmt.Fprintf(cmd.ErrOrStderr(), "using model %s\n", model)
	}

	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
	defer stop()
	var streamed bool
	result, err := complete(ctx, factory.GatewayStreaming(), completionRequest(model, chatFlags, []message{{Role: gatewayv1.Role_ROLE_USER, Text: prompt}}), func(text string) {
		if jsonOutput {
			return
		}
		streamed = true
		fmt.Fprint(cmd.OutOrStdout(), text)
	})
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return errors.New("interrupted")
		}
		return cmdutil.MapError(err)
	}
	if jsonOutput {
		return writeJSON(cmd.OutOrStdout(), result)
	}
	if streamed && !strings.HasSuffix(result.Text, "\n") {
		fmt.Fprintln(cmd.OutOrStdout())
	}
	writeFooter(cmd, result)
	return nil
}

func writeJSON(w io.Writer, result Result) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(result)
}

func writeFooter(cmd *cobra.Command, result Result) {
	parts := []string{
		result.Model,
		formatLatency(result.LatencyMS),
		fmt.Sprintf("%d in / %d out tokens", result.PromptTokens, result.CompletionTokens),
	}
	if result.RequestID != "" {
		parts = append(parts, result.RequestID)
	}
	line := "  " + strings.Join(parts, " · ")
	out := cmd.OutOrStdout()
	if !isTerminal(out) {
		out = cmd.ErrOrStderr()
	}
	if isTerminal(out) && !cmdutil.NoColor(cmd) {
		line = "\x1b[2m" + line + "\x1b[0m"
	}
	fmt.Fprintln(out, line)
}

func formatLatency(milliseconds int64) string {
	if milliseconds < 1000 {
		return fmt.Sprintf("%dms", milliseconds)
	}
	return fmt.Sprintf("%.1fs", float64(milliseconds)/1000)
}

func requireAPIKey(session cliruntime.Session) error {
	if session.APIKey != "" && session.AccessToken == "" {
		return nil
	}
	return errors.New("this command needs an API key; create one in the dashboard (Settings > Vault > API Keys), then pass --api-key or set EVS_API_KEY")
}

func outputIsJSON(cmd *cobra.Command, localJSON bool) (bool, error) {
	if localJSON {
		return true, nil
	}
	// Only an explicit -o on the command line changes how chat prints; a
	// saved or environment output format is for list and get commands.
	if !cmdutil.OutputFlagSet(cmd) {
		return false, nil
	}
	printer, err := cmdutil.Printer(cmd)
	if err != nil {
		return false, err
	}
	switch printer.Format {
	case output.FormatJSON:
		return true, nil
	case output.FormatTable:
		return false, nil
	default:
		return false, errors.New("chat output supports table or json")
	}
}

func isTerminal(stream any) bool {
	file, ok := stream.(*os.File)
	return ok && term.IsTerminal(int(file.Fd()))
}

type message struct {
	Role gatewayv1.Role
	Text string
}

func completionRequest(model string, chatFlags *flags, history []message) *gatewayv1.ChatCompletionRequest {
	messages := make([]*gatewayv1.Message, 0, len(history)+1)
	if chatFlags.system != "" {
		messages = append(messages, protoMessage(gatewayv1.Role_ROLE_SYSTEM, chatFlags.system))
	}
	for _, item := range history {
		messages = append(messages, protoMessage(item.Role, item.Text))
	}
	stream := true
	sampling := &gatewayv1.SamplingParams{}
	if chatFlags.tempSet {
		value := chatFlags.temperature
		sampling.Temperature = &value
	}
	if chatFlags.maxSet {
		value := chatFlags.maxTokens
		sampling.MaxTokens = &value
	}
	return &gatewayv1.ChatCompletionRequest{Model: model, Messages: messages, Sampling: sampling, Stream: &stream}
}

func protoMessage(role gatewayv1.Role, text string) *gatewayv1.Message {
	return &gatewayv1.Message{Role: role, Content: []*gatewayv1.ContentPart{{Type: "text", Data: &gatewayv1.ContentPart_Text{Text: text}}}}
}

func messageText(msg *gatewayv1.Message) string {
	if msg == nil {
		return ""
	}
	var text strings.Builder
	for _, part := range msg.GetContent() {
		text.WriteString(part.GetText())
	}
	return text.String()
}

func resolveModel(ctx context.Context, gateway gatewayconnect.GatewayServiceClient, requested string) (string, bool, error) {
	if requested != "" {
		return requested, false, nil
	}
	resp, err := gateway.ListModels(ctx, connect.NewRequest(&gatewayv1.ListModelsRequest{}))
	if err != nil {
		return "", false, cmdutil.MapError(err)
	}
	for _, provider := range resp.Msg.GetProviders() {
		for _, model := range provider.GetModels() {
			if strings.TrimSpace(model) != "" {
				return model, true, nil
			}
		}
	}
	return "", false, errors.New("no routable models are available; configure a provider with `evs providers add`, then try again")
}

func complete(ctx context.Context, gateway gatewayconnect.GatewayServiceClient, request *gatewayv1.ChatCompletionRequest, onText func(string)) (Result, error) {
	started := time.Now()
	stream, err := gateway.ChatCompletion(ctx, connect.NewRequest(request))
	if err != nil {
		return Result{}, err
	}
	result := Result{Model: request.GetModel()}
	var text strings.Builder
	for stream.Receive() {
		response := stream.Msg()
		if response.GetId() != "" {
			result.RequestID = response.GetId()
		}
		if response.GetModel() != "" {
			result.Model = response.GetModel()
		}
		if usage := response.GetUsage(); usage != nil {
			result.PromptTokens = usage.GetPromptTokens()
			result.CompletionTokens = usage.GetCompletionTokens()
			result.TotalTokens = usage.GetTotalTokens()
		}
		for _, choice := range response.GetChoices() {
			chunk := messageText(choice.GetMessage())
			if chunk == "" {
				continue
			}
			text.WriteString(chunk)
			if onText != nil {
				onText(chunk)
			}
		}
	}
	if err := stream.Err(); err != nil {
		return Result{}, err
	}
	if result.RequestID == "" {
		result.RequestID = stream.ResponseHeader().Get("x-correlation-id")
	}
	result.Text = text.String()
	result.LatencyMS = time.Since(started).Milliseconds()
	return result, nil
}

func runInteractive(cmd *cobra.Command, chatFlags *flags) error {
	factory, session, err := cmdutil.NewFactory(cmd, cliruntime.Overrides{}, 0)
	if err != nil {
		return err
	}
	if err := requireAPIKey(session); err != nil {
		return err
	}
	model, defaulted, err := resolveModel(cmd.Context(), factory.Gateway(), chatFlags.model)
	if err != nil {
		return err
	}
	in := cmd.InOrStdin().(*os.File)
	ui := agentscmd.NewTerminalUI(in, cmd.OutOrStdout(), cmdutil.NoColor(cmd))
	defer ui.Close()
	ui.Header("chat", model)
	if defaulted {
		ui.Notice("using model " + model)
	}

	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	defer signal.Stop(interrupts)

	var history []message
	var comparison []string
	for {
		line, readErr := ui.ReadLine(cmd.Context())
		if errors.Is(readErr, io.EOF) || cmd.Context().Err() != nil {
			return nil
		}
		if readErr != nil {
			return readErr
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "/") && !strings.Contains(line, "\n") {
			quit, nextComparison := handleSlash(cmd.Context(), ui, factory.Gateway(), chatFlags, &model, &history, line)
			if quit {
				return nil
			}
			if nextComparison != nil {
				comparison = nextComparison
			}
			continue
		}

		models := []string{model}
		if len(comparison) == 2 {
			models = comparison
			comparison = nil
		}
		for _, selected := range models {
			if len(models) == 2 {
				ui.Notice(selected)
			}
			// Drop a Ctrl-C left over from an earlier reply or command so
			// it does not cancel this one.
			for drained := false; !drained; {
				select {
				case <-interrupts:
				default:
					drained = true
				}
			}
			turnCtx, cancel := context.WithCancel(cmd.Context())
			done := make(chan struct{})
			go func() {
				select {
				case <-interrupts:
					cancel()
				case <-done:
				}
			}()
			ui.BeginReply()
			requestHistory := append(append([]message{}, history...), message{Role: gatewayv1.Role_ROLE_USER, Text: line})
			result, completeErr := complete(turnCtx, factory.GatewayStreaming(), completionRequest(selected, chatFlags, requestHistory), ui.WriteReply)
			wasCanceled := turnCtx.Err() != nil
			close(done)
			cancel()
			if completeErr != nil {
				if wasCanceled {
					ui.EndReply(agentscmd.ReplyStats{}, true, "")
					continue
				}
				ui.EndReply(agentscmd.ReplyStats{}, false, cmdutil.MapError(completeErr).Error())
				continue
			}
			ui.EndReply(agentscmd.ReplyStats{PromptTokens: result.PromptTokens, CompletionTokens: result.CompletionTokens, TotalTokens: result.TotalTokens}, false, "")
			if len(models) == 1 {
				history = append(requestHistory, message{Role: gatewayv1.Role_ROLE_ASSISTANT, Text: result.Text})
			}
		}
	}
}

func handleSlash(ctx context.Context, ui *agentscmd.TerminalUI, gateway gatewayconnect.GatewayServiceClient, chatFlags *flags, model *string, history *[]message, line string) (bool, []string) {
	command, args := parseSlash(line)
	ui.Spacer()
	defer ui.Spacer()
	switch command {
	case "/exit", "/quit":
		return true, nil
	case "/help":
		ui.Notice("/model <id>             switch the model")
		ui.Notice("/models                 list routable models")
		ui.Notice("/system <text>          set or clear the system prompt")
		ui.Notice("/temp <number>          set the sampling temperature")
		ui.Notice("/clear                  drop conversation history")
		ui.Notice("/compare <a> <b>        send the next prompt to two models")
		ui.Notice("/exit                   leave (Ctrl-D works too)")
		ui.Notice("Ctrl-C stops the running reply. Paste multi-line text freely; Enter sends.")
	case "/model":
		if len(args) != 1 {
			ui.Notice("usage: /model <model-id>")
			break
		}
		*model = args[0]
		ui.Header("chat", *model)
	case "/models":
		resp, err := gateway.ListModels(ctx, connect.NewRequest(&gatewayv1.ListModelsRequest{}))
		if err != nil {
			ui.Error(cmdutil.MapError(err).Error())
			break
		}
		for _, provider := range resp.Msg.GetProviders() {
			for _, item := range provider.GetModels() {
				ui.Notice(item + "  " + provider.GetProvider())
			}
		}
	case "/system":
		chatFlags.system = strings.TrimSpace(strings.Join(args, " "))
		if chatFlags.system == "" {
			ui.Notice("system prompt cleared")
		} else {
			ui.Notice("system prompt updated")
		}
	case "/temp":
		if len(args) != 1 {
			ui.Notice("usage: /temp <number>")
			break
		}
		var value float32
		if _, err := fmt.Sscan(args[0], &value); err != nil {
			ui.Error("temperature must be a number")
			break
		}
		chatFlags.temperature = value
		chatFlags.tempSet = true
		ui.Notice(fmt.Sprintf("temperature set to %g", value))
	case "/clear":
		*history = nil
		ui.Notice("conversation history cleared")
	case "/compare":
		if len(args) != 2 {
			ui.Notice("usage: /compare <model-a> <model-b>")
			break
		}
		ui.Notice("the next prompt will run on " + args[0] + " and " + args[1])
		return false, args
	default:
		ui.Notice("unknown command " + command + "; /help lists commands")
	}
	return false, nil
}

func parseSlash(line string) (string, []string) {
	fields := strings.Fields(strings.TrimSpace(line))
	if len(fields) == 0 {
		return "", nil
	}
	return fields[0], fields[1:]
}
