package workflows

import (
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	workflowsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/workflows/v1"
	"github.com/spf13/cobra"
)

type workflowReplayResult struct {
	ExecutionID string `json:"execution_id" yaml:"execution_id"`
	Status      string `json:"status" yaml:"status"`
	Error       string `json:"error,omitempty" yaml:"error,omitempty"`
}

func newReplayCmd() *cobra.Command {
	var wait bool
	var waitTimeout time.Duration
	cmd := &cobra.Command{
		Use:   "replay <run-id>",
		Short: "Run a workflow again with a previous run's input",
		Long:  "Replay one workflow run with the same messages and metadata as the previous run.",
		Example: "  " + strings.TrimSpace(`
  evs workflows replay run_123
  evs workflows replay run_123 --wait
  evs workflows replay run_123 -o json`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			stream, err := factory.WorkflowsStreaming().ReplayWorkflowExecution(cmd.Context(), connect.NewRequest(&workflowsv1.ReplayWorkflowExecutionRequest{ExecutionId: args[0]}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			defer stream.Close()
			result := workflowReplayResult{Status: "running"}
			for stream.Receive() {
				event := stream.Msg()
				if result.ExecutionID == "" {
					result.ExecutionID = event.GetData()["execution_id"]
				}
				if event.GetError() != "" || event.GetType() == "error" {
					result.Status = "failed"
					result.Error = event.GetError()
				}
				if event.GetType() == "done" && result.Status != "failed" {
					result.Status = "completed"
				}
			}
			if err := stream.Err(); err != nil {
				return cmdutil.MapError(err)
			}
			if result.ExecutionID == "" {
				return fmt.Errorf("workflow replay did not return an execution ID")
			}
			if result.Status == "running" {
				result.Status = "completed"
			}
			if wait {
				waitContext, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
				execution, waitErr := waitForExecution(waitContext, factory, result.ExecutionID, waitTimeout)
				stop()
				if waitErr != nil {
					if errors.Is(waitErr, errWorkflowInterrupted) {
						fmt.Fprintf(cmd.ErrOrStderr(), "interrupted; run %s is still running\n", result.ExecutionID)
						workflowExit(130)
					}
					return waitErr
				}
				result.Status = execution.GetStatus()
				result.Error = execution.GetErrorMessage()
			}
			handled, printErr := cmdutil.PrintStructured(cmd, result)
			if printErr != nil {
				return printErr
			}
			if !handled {
				printer, err := cmdutil.Printer(cmd)
				if err != nil {
					return err
				}
				printer.Table([]string{"RUN ID", "STATUS", "ERROR"}, [][]string{{result.ExecutionID, result.Status, result.Error}})
			}
			if result.Status == "failed" {
				return &cmdutil.ExitCodeError{Code: 1}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&wait, "wait", false, "wait for persisted execution status")
	cmd.Flags().DurationVar(&waitTimeout, "wait-timeout", 2*time.Minute, "maximum time to wait for execution status")
	return cmd
}
