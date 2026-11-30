package workflows

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/client"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	workflowsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/workflows/v1"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/encoding/protojson"
)

const workflowExecutionPageSize = int32(100)

type workflowExecutionDetailView struct {
	ID               string                     `json:"id" yaml:"id"`
	WorkflowID       string                     `json:"workflow_id" yaml:"workflow_id"`
	Status           string                     `json:"status" yaml:"status"`
	Trigger          string                     `json:"trigger" yaml:"trigger"`
	StartedAt        string                     `json:"started_at,omitempty" yaml:"started_at,omitempty"`
	CompletedAt      string                     `json:"completed_at,omitempty" yaml:"completed_at,omitempty"`
	DurationMS       int32                      `json:"duration_ms" yaml:"duration_ms"`
	Model            string                     `json:"model,omitempty" yaml:"model,omitempty"`
	Provider         string                     `json:"provider,omitempty" yaml:"provider,omitempty"`
	PromptTokens     int32                      `json:"prompt_tokens" yaml:"prompt_tokens"`
	CompletionTokens int32                      `json:"completion_tokens" yaml:"completion_tokens"`
	TotalTokens      int32                      `json:"total_tokens" yaml:"total_tokens"`
	InputMessages    []*workflowsv1.ChatMessage `json:"input_messages" yaml:"input_messages"`
	OutputContent    string                     `json:"output_content,omitempty" yaml:"output_content,omitempty"`
	Error            string                     `json:"error,omitempty" yaml:"error,omitempty"`
}

func newRunsCmd() *cobra.Command {
	var status string
	var limit int32
	var verbose bool
	cmd := &cobra.Command{
		Use:   "runs <name|id>",
		Short: "List a workflow's recent runs",
		Long:  "List recent executions for one workflow, optionally filtered by status.",
		Example: "  " + strings.TrimSpace(`
  evs workflows runs support
  evs workflows runs support --status failed --limit 50
  evs workflows runs wf_123 -o json`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateWorkflowRunStatus(status); err != nil {
				return err
			}
			if limit < 1 {
				return fmt.Errorf("--limit must be greater than zero")
			}
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			workflow, err := resolveWorkflow(cmd.Context(), factory, args[0])
			if err != nil {
				return err
			}
			executions, err := listWorkflowExecutions(cmd.Context(), factory, workflow.GetId(), status, limit)
			if err != nil {
				return err
			}
			if verbose {
				executions, err = hydrateWorkflowExecutions(cmd.Context(), factory, executions)
				if err != nil {
					return err
				}
			}
			objects, convertErr := workflowExecutionObjects(executions, verbose)
			if convertErr != nil {
				return convertErr
			}
			if handled, printErr := cmdutil.PrintStructured(cmd, map[string]any{"runs": objects}); handled || printErr != nil {
				return printErr
			}
			if len(executions) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No workflow runs found.")
				return nil
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(executions))
			for _, execution := range executions {
				rows = append(rows, []string{
					execution.GetId(), execution.GetStatus(), execution.GetTriggerType(),
					localExecutionTime(execution.GetStartedAt()), formatExecutionDuration(execution.GetDurationMs()),
					fmt.Sprint(execution.GetTotalTokens()), truncateExecutionError(execution.GetErrorMessage()),
				})
			}
			printer.Table([]string{"RUN ID", "STATUS", "TRIGGER", "STARTED", "DURATION", "TOKENS", "ERROR"}, rows)
			return nil
		},
	}
	cmd.Flags().StringVar(&status, "status", "", "filter by status: running, completed, or failed")
	cmd.Flags().Int32Var(&limit, "limit", 20, "maximum number of runs")
	cmd.Flags().BoolVar(&verbose, "verbose", false, "include execution events and ledger in structured output")
	cmd.AddCommand(newRunsGetCmd())
	return cmd
}

func newRunsGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get <run-id>",
		Short: "Show a workflow run",
		Long:  "Show the status, timing, model, tokens, input, output, and error for one workflow run.",
		Example: "  " + strings.TrimSpace(`
  evs workflows runs get run_123
  evs workflows runs get run_123 -o json`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			resp, err := factory.Workflows().GetWorkflowExecution(cmd.Context(), connect.NewRequest(&workflowsv1.GetWorkflowExecutionRequest{ExecutionId: args[0]}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			execution := resp.Msg.GetExecution()
			if execution == nil {
				return fmt.Errorf("Everstack returned an empty workflow run")
			}
			view := makeWorkflowExecutionDetailView(execution)
			if handled, printErr := cmdutil.PrintStructured(cmd, view); handled || printErr != nil {
				return printErr
			}
			input, err := json.Marshal(view.InputMessages)
			if err != nil {
				return fmt.Errorf("encode workflow run input: %w", err)
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			printer.Table([]string{"FIELD", "VALUE"}, [][]string{
				{"Run ID", view.ID}, {"Workflow ID", view.WorkflowID}, {"Status", view.Status}, {"Trigger", view.Trigger},
				{"Started", view.StartedAt}, {"Completed", view.CompletedAt}, {"Duration", formatExecutionDuration(view.DurationMS)},
				{"Model", view.Model}, {"Provider", view.Provider}, {"Tokens", fmt.Sprint(view.TotalTokens)},
				{"Input messages", string(input)}, {"Output", view.OutputContent}, {"Error", view.Error},
			})
			return nil
		},
	}
}

func validateWorkflowRunStatus(status string) error {
	switch status {
	case "", "running", "completed", "failed":
		return nil
	default:
		return fmt.Errorf("--status must be running, completed, or failed")
	}
}

func listWorkflowExecutions(ctx context.Context, factory *client.Factory, workflowID, status string, limit int32) ([]*workflowsv1.WorkflowExecution, error) {
	executions := make([]*workflowsv1.WorkflowExecution, 0, limit)
	offset := int32(0)
	for int32(len(executions)) < limit {
		pageSize := min(limit-int32(len(executions)), workflowExecutionPageSize)
		resp, err := factory.Workflows().ListWorkflowExecutions(ctx, connect.NewRequest(&workflowsv1.ListWorkflowExecutionsRequest{
			WorkflowId: workflowID, PageSize: pageSize, Offset: offset, StatusFilter: status,
		}))
		if err != nil {
			return nil, cmdutil.MapError(err)
		}
		page := resp.Msg.GetExecutions()
		for _, execution := range page {
			executions = append(executions, execution)
			if int32(len(executions)) == limit {
				break
			}
		}
		if len(page) == 0 {
			break
		}
		offset += int32(len(page))
		if resp.Msg.GetTotal() > 0 && offset >= resp.Msg.GetTotal() {
			break
		}
		if resp.Msg.GetTotal() == 0 && len(page) < int(pageSize) {
			break
		}
	}
	return executions, nil
}

func workflowExecutionObjects(executions []*workflowsv1.WorkflowExecution, verbose bool) ([]map[string]any, error) {
	objects := make([]map[string]any, 0, len(executions))
	for _, execution := range executions {
		data, err := (protojson.MarshalOptions{UseProtoNames: true}).Marshal(execution)
		if err != nil {
			return nil, fmt.Errorf("encode workflow run: %w", err)
		}
		var object map[string]any
		if err := json.Unmarshal(data, &object); err != nil {
			return nil, fmt.Errorf("decode workflow run output: %w", err)
		}
		if !verbose {
			delete(object, "events_json")
			delete(object, "ledger_json")
		}
		objects = append(objects, redactMap(object))
	}
	return objects, nil
}

func hydrateWorkflowExecutions(ctx context.Context, factory *client.Factory, executions []*workflowsv1.WorkflowExecution) ([]*workflowsv1.WorkflowExecution, error) {
	hydrated := make([]*workflowsv1.WorkflowExecution, 0, len(executions))
	for _, execution := range executions {
		resp, err := factory.Workflows().GetWorkflowExecution(ctx, connect.NewRequest(&workflowsv1.GetWorkflowExecutionRequest{ExecutionId: execution.GetId()}))
		if err != nil {
			return nil, cmdutil.MapError(err)
		}
		if resp.Msg.GetExecution() == nil {
			return nil, fmt.Errorf("Everstack returned an empty workflow run for %q", execution.GetId())
		}
		hydrated = append(hydrated, resp.Msg.GetExecution())
	}
	return hydrated, nil
}

func makeWorkflowExecutionDetailView(execution *workflowsv1.WorkflowExecution) workflowExecutionDetailView {
	return workflowExecutionDetailView{
		ID: execution.GetId(), WorkflowID: execution.GetWorkflowId(), Status: execution.GetStatus(), Trigger: execution.GetTriggerType(),
		StartedAt: localExecutionTime(execution.GetStartedAt()), CompletedAt: localExecutionTime(execution.GetCompletedAt()), DurationMS: execution.GetDurationMs(),
		Model: execution.GetResolvedModel(), Provider: execution.GetResolvedProvider(), PromptTokens: execution.GetPromptTokens(),
		CompletionTokens: execution.GetCompletionTokens(), TotalTokens: execution.GetTotalTokens(), InputMessages: execution.GetInputMessages(),
		OutputContent: execution.GetOutputContent(), Error: execution.GetErrorMessage(),
	}
}

func localExecutionTime(milliseconds int64) string {
	if milliseconds == 0 {
		return ""
	}
	return time.UnixMilli(milliseconds).Local().Format("2006-01-02 15:04:05 MST")
}

func formatExecutionDuration(milliseconds int32) string {
	return (time.Duration(milliseconds) * time.Millisecond).String()
}

func truncateExecutionError(message string) string {
	runes := []rune(message)
	if len(runes) <= 60 {
		return message
	}
	return string(runes[:57]) + "..."
}
