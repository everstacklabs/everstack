package functions

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	"github.com/everstacklabs/everstack/internal/cli/output"
	cliruntime "github.com/everstacklabs/everstack/internal/cli/runtime"
	functionsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/functions/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/functions/v1/functionsconnect"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const functionExecutionPageSize = int32(200)

var (
	functionLogsFollowInterval      = 2 * time.Second
	functionLogsErrorInterval       = 5 * time.Second
	functionLogsFollowMaxDuration   = 30 * time.Minute
	functionLogsMaxConsecutiveError = 5
)

type functionExecutionView struct {
	ID            string `json:"id" yaml:"id"`
	FunctionID    string `json:"function_id" yaml:"function_id"`
	RequestID     string `json:"request_id,omitempty" yaml:"request_id,omitempty"`
	Mode          string `json:"mode,omitempty" yaml:"mode,omitempty"`
	Source        string `json:"source,omitempty" yaml:"source,omitempty"`
	StartedAt     string `json:"started_at,omitempty" yaml:"started_at,omitempty"`
	CompletedAt   string `json:"completed_at,omitempty" yaml:"completed_at,omitempty"`
	DurationMS    int64  `json:"duration_ms" yaml:"duration_ms"`
	Success       bool   `json:"success" yaml:"success"`
	ErrorType     string `json:"error_type,omitempty" yaml:"error_type,omitempty"`
	ErrorMessage  string `json:"error_message,omitempty" yaml:"error_message,omitempty"`
	InputPreview  string `json:"input_preview,omitempty" yaml:"input_preview,omitempty"`
	OutputPreview string `json:"output_preview,omitempty" yaml:"output_preview,omitempty"`
	started       time.Time
}

func newLogsCmd() *cobra.Command {
	var limit int32
	var follow bool
	var executionID string
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "logs <name|id>",
		Short: "List function execution records",
		Long: strings.TrimSpace(`
List execution records with input and output previews; this is not a live stdout stream.

With --follow, the most recent records are printed first (up to --limit), then new
ones as they finish, until you press Ctrl-C.`),
		Example: "  " + strings.TrimSpace(`
  evs functions logs summarize
  evs functions logs summarize --execution exec_123
  evs functions logs summarize --follow`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if limit < 1 || limit > 200 {
				return fmt.Errorf("--limit must be between 1 and 200")
			}
			if follow && executionID != "" {
				return fmt.Errorf("--follow and --execution cannot be used together")
			}
			factory, session, err := cmdutil.NewFactory(cmd, cliruntime.Overrides{}, 0)
			if err != nil {
				return err
			}
			if err := requireFunctionAPIKey(session); err != nil {
				return err
			}
			function, err := resolveFunction(cmd.Context(), factory, args[0])
			if err != nil {
				return err
			}
			if executionID != "" {
				return showFunctionExecution(cmd, factory.Functions(), function.GetId(), executionID)
			}
			if follow {
				return followFunctionExecutions(cmd, factory.Functions(), function.GetId(), limit)
			}
			executions, err := listFunctionExecutions(cmd.Context(), factory.Functions(), function.GetId(), limit)
			if err != nil {
				return err
			}
			views := makeExecutionViews(executions)
			if handled, printErr := cmdutil.PrintStructured(cmd, views); handled || printErr != nil {
				return printErr
			}
			if len(views) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No function executions found.")
				return nil
			}
			writeExecutionTable(cmd, views, true)
			return nil
		},
	}
	cmd.Flags().Int32Var(&limit, "limit", 20, "maximum number of execution records")
	cmd.Flags().BoolVar(&follow, "follow", false, "poll for new execution records until interrupted")
	cmd.Flags().StringVar(&executionID, "execution", "", "show one execution record in full")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "output JSON")
	return cmd
}

func showFunctionExecution(cmd *cobra.Command, api functionsconnect.FunctionsServiceClient, functionID, executionID string) error {
	resp, err := api.GetFunctionExecution(cmd.Context(), connect.NewRequest(&functionsv1.GetFunctionExecutionRequest{Id: executionID}))
	if err != nil {
		return mapFunctionExecutionError(err)
	}
	if resp.Msg.GetFunctionId() != functionID {
		return fmt.Errorf("execution %q does not belong to this function", executionID)
	}
	view := makeExecutionView(resp.Msg)
	if handled, printErr := cmdutil.PrintStructured(cmd, view); handled || printErr != nil {
		return printErr
	}
	rows := [][]string{
		{"Execution ID", view.ID},
		{"Function ID", view.FunctionID},
		{"Request ID", view.RequestID},
		{"Mode", view.Mode},
		{"Source", view.Source},
		{"Started", localTimestamp(resp.Msg.GetStartedAt())},
		{"Completed", localTimestamp(resp.Msg.GetCompletedAt())},
		{"Status", executionStatus(view.Success)},
		{"Duration", formatExecutionDuration(view.DurationMS)},
		{"Error type", view.ErrorType},
		{"Error", view.ErrorMessage},
		{"Input preview", view.InputPreview},
		{"Output preview", view.OutputPreview},
	}
	printer, err := cmdutil.Printer(cmd)
	if err != nil {
		return err
	}
	printer.Table([]string{"FIELD", "VALUE"}, rows)
	return nil
}

func listFunctionExecutions(ctx context.Context, api functionsconnect.FunctionsServiceClient, functionID string, limit int32) ([]*functionsv1.FunctionExecution, error) {
	items := make([]*functionsv1.FunctionExecution, 0, limit)
	pageToken := ""
	for int32(len(items)) < limit {
		pageSize := min(limit-int32(len(items)), functionExecutionPageSize)
		resp, err := api.ListFunctionExecutions(ctx, connect.NewRequest(&functionsv1.ListFunctionExecutionsRequest{
			FunctionId: functionID,
			PageSize:   pageSize,
			PageToken:  pageToken,
		}))
		if err != nil {
			return nil, mapFunctionExecutionError(err)
		}
		for _, execution := range resp.Msg.GetExecutions() {
			items = append(items, execution)
			if int32(len(items)) == limit {
				break
			}
		}
		next := resp.Msg.GetNextPageToken()
		if next == "" || next == pageToken || len(resp.Msg.GetExecutions()) == 0 {
			break
		}
		pageToken = next
	}
	return items, nil
}

func followFunctionExecutions(cmd *cobra.Command, api functionsconnect.FunctionsServiceClient, functionID string, limit int32) error {
	signalContext, stopSignals := signal.NotifyContext(cmd.Context(), os.Interrupt)
	defer stopSignals()
	followContext, cancel := context.WithTimeout(signalContext, functionLogsFollowMaxDuration)
	defer cancel()

	printer, err := cmdutil.Printer(cmd)
	if err != nil {
		return err
	}
	if printer.Format != output.FormatTable && printer.Format != output.FormatJSON {
		return fmt.Errorf("--follow output supports table or json")
	}

	seen := make(map[string]struct{})
	headerWritten := false
	consecutiveErrors := 0
	for {
		executions, listErr := listFunctionExecutions(followContext, api, functionID, limit)
		delay := functionLogsFollowInterval
		if listErr != nil {
			if followContext.Err() != nil {
				return finishFunctionLogsFollow(cmd, signalContext, followContext)
			}
			consecutiveErrors++
			if consecutiveErrors >= functionLogsMaxConsecutiveError {
				return fmt.Errorf("stopped following function executions after %d consecutive errors: %w", consecutiveErrors, listErr)
			}
			fmt.Fprintf(cmd.ErrOrStderr(), "function execution poll failed: %v; retrying in %s\n", listErr, functionLogsErrorInterval)
			delay = functionLogsErrorInterval
		} else {
			consecutiveErrors = 0
			sort.SliceStable(executions, func(i, j int) bool {
				return executionTime(executions[i]).Before(executionTime(executions[j]))
			})
			newViews := make([]functionExecutionView, 0, len(executions))
			for _, execution := range executions {
				if _, ok := seen[execution.GetId()]; ok {
					continue
				}
				seen[execution.GetId()] = struct{}{}
				newViews = append(newViews, makeExecutionView(execution))
			}
			if printer.Format == output.FormatJSON {
				for _, view := range newViews {
					if err := printer.LineJSON(view); err != nil {
						return err
					}
				}
			} else if len(newViews) > 0 {
				writeExecutionTable(cmd, newViews, !headerWritten)
				headerWritten = true
			}
		}

		timer := time.NewTimer(delay)
		select {
		case <-followContext.Done():
			if !timer.Stop() {
				<-timer.C
			}
			return finishFunctionLogsFollow(cmd, signalContext, followContext)
		case <-timer.C:
		}
	}
}

func finishFunctionLogsFollow(cmd *cobra.Command, signalContext, followContext context.Context) error {
	if errors.Is(followContext.Err(), context.DeadlineExceeded) && signalContext.Err() == nil {
		fmt.Fprintln(cmd.ErrOrStderr(), "Stopped following function executions after 30 minutes.")
	}
	return nil
}

func makeExecutionViews(executions []*functionsv1.FunctionExecution) []functionExecutionView {
	views := make([]functionExecutionView, 0, len(executions))
	for _, execution := range executions {
		views = append(views, makeExecutionView(execution))
	}
	return views
}

func makeExecutionView(execution *functionsv1.FunctionExecution) functionExecutionView {
	if execution == nil {
		return functionExecutionView{}
	}
	view := functionExecutionView{
		ID: execution.GetId(), FunctionID: execution.GetFunctionId(), RequestID: execution.GetRequestId(), Mode: execution.GetMode(),
		Source: execution.GetSource(), DurationMS: execution.GetDurationMs(), Success: execution.GetSuccess(), ErrorType: execution.GetErrorType(),
		ErrorMessage: execution.GetErrorMessage(), InputPreview: execution.GetInputPreview(), OutputPreview: execution.GetOutputPreview(),
	}
	if execution.GetStartedAt() != nil {
		view.started = execution.GetStartedAt().AsTime()
		view.StartedAt = view.started.UTC().Format(time.RFC3339)
	}
	if execution.GetCompletedAt() != nil {
		view.CompletedAt = execution.GetCompletedAt().AsTime().UTC().Format(time.RFC3339)
	}
	return view
}

func writeExecutionTable(cmd *cobra.Command, views []functionExecutionView, header bool) {
	writer := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 3, ' ', 0)
	defer writer.Flush()
	if header {
		fmt.Fprintln(writer, "STARTED\tSTATUS\tDURATION\tSOURCE\tERROR TYPE\tEXECUTION")
	}
	for _, view := range views {
		started := ""
		if !view.started.IsZero() {
			started = view.started.Local().Format("2006-01-02 15:04:05 MST")
		}
		fmt.Fprintf(writer, "%s\t%s\t%s\t%s\t%s\t%s\n",
			started, executionStatus(view.Success), formatExecutionDuration(view.DurationMS), emptyDash(view.Source), emptyDash(view.ErrorType), view.ID)
	}
}

func executionTime(execution *functionsv1.FunctionExecution) time.Time {
	if execution == nil || execution.GetStartedAt() == nil {
		return time.Time{}
	}
	return execution.GetStartedAt().AsTime()
}

func localTimestamp(value *timestamppb.Timestamp) string {
	if value == nil {
		return ""
	}
	return value.AsTime().Local().Format("2006-01-02 15:04:05 MST")
}

func executionStatus(success bool) string {
	if success {
		return "ok"
	}
	return "failed"
}

func formatExecutionDuration(milliseconds int64) string {
	if milliseconds < 1000 {
		return fmt.Sprintf("%d ms", milliseconds)
	}
	return fmt.Sprintf("%.1f s", float64(milliseconds)/1000)
}

func emptyDash(value string) string {
	if value == "" {
		return "-"
	}
	return value
}
