package functions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	"github.com/everstacklabs/everstack/internal/cli/output"
	cliruntime "github.com/everstacklabs/everstack/internal/cli/runtime"
	functionsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/functions/v1"
	"github.com/spf13/cobra"
	"golang.org/x/term"
	"google.golang.org/protobuf/types/known/structpb"
)

const maxFunctionInputSize = 1024 * 1024

var errFunctionExecutionFailed = errors.New("function execution failed")

type invokeView struct {
	ExecutionID string `json:"execution_id" yaml:"execution_id"`
	Success     bool   `json:"success" yaml:"success"`
	Result      any    `json:"result" yaml:"result"`
	Error       string `json:"error,omitempty" yaml:"error,omitempty"`
	ErrorType   string `json:"error_type,omitempty" yaml:"error_type,omitempty"`
	DurationMS  int64  `json:"duration_ms" yaml:"duration_ms"`
}

func newInvokeCmd() *cobra.Command {
	var inputJSON, inputFile string
	var timeout time.Duration
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "invoke <name|id>",
		Short: "Invoke a function",
		Long:  "Invoke one Everstack function with a JSON object as its input.",
		Example: "  " + strings.TrimSpace(`
  evs functions invoke summarize --input '{"text":"Hello"}'
  evs functions invoke summarize --input-file input.json
  cat input.json | evs functions invoke summarize`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("input") && cmd.Flags().Changed("input-file") {
				return fmt.Errorf("--input and --input-file cannot be used together")
			}
			if cmd.Flags().Changed("timeout") && timeout <= 0 {
				return fmt.Errorf("--timeout must be greater than zero")
			}
			input, err := readFunctionInput(cmd, inputJSON, inputFile)
			if err != nil {
				return err
			}
			factory, session, err := cmdutil.NewFactory(cmd, cliruntime.Overrides{}, 0)
			if err != nil {
				return err
			}
			if err := requireFunctionAPIKey(session); err != nil {
				return err
			}
			ctx := cmd.Context()
			if timeout > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, timeout)
				defer cancel()
			}
			function, err := resolveFunction(ctx, factory, args[0])
			if err != nil {
				return err
			}
			resp, err := factory.Functions().InvokeFunction(ctx, connect.NewRequest(&functionsv1.InvokeFunctionRequest{
				Id:    function.GetId(),
				Input: input,
			}))
			if err != nil {
				return mapFunctionExecutionError(err)
			}
			view := makeInvokeView(resp.Msg)
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			if printer.Format == output.FormatJSON || printer.Format == output.FormatYAML {
				if handled, printErr := cmdutil.PrintStructured(cmd, view); printErr != nil {
					return printErr
				} else if !handled {
					return fmt.Errorf("unsupported structured output format")
				}
				if !view.Success {
					return errFunctionExecutionFailed
				}
				return nil
			}
			if !view.Success {
				printInvokeFailure(cmd, view)
				return errFunctionExecutionFailed
			}
			if err := writePrettyJSON(cmd.OutOrStdout(), view.Result); err != nil {
				return fmt.Errorf("write function result: %w", err)
			}
			printInvokeSuccess(cmd, view)
			return nil
		},
	}
	cmd.Flags().StringVar(&inputJSON, "input", "", "function input as a JSON object")
	cmd.Flags().StringVar(&inputFile, "input-file", "", "read function input from a file, or - for stdin")
	cmd.Flags().DurationVar(&timeout, "timeout", 0, "client-side invocation deadline")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "output JSON")
	return cmd
}

func readFunctionInput(cmd *cobra.Command, inputJSON, inputFile string) (*structpb.Struct, error) {
	data := []byte("{}")
	var err error
	switch {
	case cmd.Flags().Changed("input"):
		data = []byte(inputJSON)
	case cmd.Flags().Changed("input-file"):
		data, err = readFunctionInputSource(cmd, inputFile)
	case !streamIsTerminal(cmd.InOrStdin()):
		data, err = readLimited(cmd.InOrStdin())
		if err == nil && len(strings.TrimSpace(string(data))) == 0 {
			data = []byte("{}")
		}
	}
	if err != nil {
		return nil, err
	}
	if len(data) > maxFunctionInputSize {
		return nil, fmt.Errorf("function input is larger than 1 MiB")
	}
	var decoded any
	if err := json.Unmarshal(data, &decoded); err != nil {
		return nil, fmt.Errorf("function input must be a valid JSON object: %w", err)
	}
	object, ok := decoded.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("function input must be a JSON object")
	}
	input, err := structpb.NewStruct(object)
	if err != nil {
		return nil, fmt.Errorf("function input contains an unsupported value: %w", err)
	}
	return input, nil
}

func readFunctionInputSource(cmd *cobra.Command, path string) ([]byte, error) {
	if path == "-" {
		return readLimited(cmd.InOrStdin())
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open function input file: %w", err)
	}
	defer file.Close()
	return readLimited(file)
}

func readLimited(reader io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(reader, maxFunctionInputSize+1))
	if err != nil {
		return nil, fmt.Errorf("read function input: %w", err)
	}
	if len(data) > maxFunctionInputSize {
		return nil, fmt.Errorf("function input is larger than 1 MiB")
	}
	return data, nil
}

func makeInvokeView(response *functionsv1.InvokeFunctionResponse) invokeView {
	view := invokeView{}
	if response == nil {
		return view
	}
	view.ExecutionID = response.GetExecutionId()
	view.Success = response.GetSuccess()
	view.Error = response.GetError()
	view.ErrorType = response.GetErrorType()
	view.DurationMS = response.GetDurationMs()
	if response.GetResult() != nil {
		view.Result = response.GetResult().AsInterface()
	}
	return view
}

func writePrettyJSON(writer io.Writer, value any) error {
	encoder := json.NewEncoder(writer)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

func printInvokeSuccess(cmd *cobra.Command, view invokeView) {
	line := fmt.Sprintf("ok in %d ms", view.DurationMS)
	if view.ExecutionID != "" {
		line += "  execution " + view.ExecutionID
	}
	if streamIsTerminal(cmd.ErrOrStderr()) && !cmdutil.NoColor(cmd) {
		line = "\x1b[2m" + line + "\x1b[0m"
	}
	fmt.Fprintln(cmd.ErrOrStderr(), line)
}

func printInvokeFailure(cmd *cobra.Command, view invokeView) {
	errorType := view.ErrorType
	if errorType == "" {
		errorType = "execution_error"
	}
	message := view.Error
	if message == "" {
		message = "function execution failed"
	}
	fmt.Fprintf(cmd.ErrOrStderr(), "failed (%s): %s\n", errorType, message)
}

func requireFunctionAPIKey(session cliruntime.Session) error {
	if session.APIKey != "" && session.AccessToken == "" {
		return nil
	}
	return errors.New("this command needs an API key; create one in the dashboard (Settings > Vault > API Keys), then pass --api-key or set EVS_API_KEY")
}

func mapFunctionExecutionError(err error) error {
	if connect.CodeOf(err) != connect.CodeResourceExhausted {
		return cmdutil.MapError(err)
	}
	var connectErr *connect.Error
	if errors.As(err, &connectErr) && strings.Contains(strings.ToLower(connectErr.Message()), "environment") {
		return errors.New(connectErr.Message())
	}
	return errors.New("too many concurrent executions for this account, try again shortly")
}

func streamIsTerminal(stream any) bool {
	file, ok := stream.(*os.File)
	return ok && term.IsTerminal(int(file.Fd()))
}
