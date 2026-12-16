// Package workflows implements workflow commands for the Everstack CLI.
package workflows

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/client"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	cliruntime "github.com/everstacklabs/everstack/internal/cli/runtime"
	workflowsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/workflows/v1"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"
	"gopkg.in/yaml.v3"
)

const workflowPageSize = int32(100)

var errWorkflowInterrupted = errors.New("workflow wait interrupted")
var workflowExit = os.Exit

type workflowSummary struct {
	ID          string `json:"id" yaml:"id"`
	Name        string `json:"name" yaml:"name"`
	Description string `json:"description,omitempty" yaml:"description,omitempty"`
	Enabled     bool   `json:"enabled" yaml:"enabled"`
	Version     int32  `json:"version" yaml:"version"`
	NodeCount   int    `json:"node_count" yaml:"node_count"`
	EdgeCount   int    `json:"edge_count" yaml:"edge_count"`
	CreatedAt   string `json:"created_at,omitempty" yaml:"created_at,omitempty"`
	UpdatedAt   string `json:"updated_at,omitempty" yaml:"updated_at,omitempty"`
}

type workflowRunInput struct {
	Messages []*workflowsv1.ChatMessage `json:"messages"`
	Metadata map[string]string          `json:"metadata,omitempty"`
}

type workflowRunResult struct {
	ExecutionID string            `json:"execution_id,omitempty" yaml:"execution_id,omitempty"`
	WorkflowID  string            `json:"workflow_id" yaml:"workflow_id"`
	Status      string            `json:"status" yaml:"status"`
	Output      string            `json:"output,omitempty" yaml:"output,omitempty"`
	Error       string            `json:"error,omitempty" yaml:"error,omitempty"`
	Events      int               `json:"events" yaml:"events"`
	Data        map[string]string `json:"data,omitempty" yaml:"data,omitempty"`
}

type versionView struct {
	Version   int32    `json:"version" yaml:"version"`
	EventType string   `json:"event_type" yaml:"event_type"`
	Timestamp string   `json:"timestamp,omitempty" yaml:"timestamp,omitempty"`
	Changes   []string `json:"changes,omitempty" yaml:"changes,omitempty"`
}

// New creates the `evs workflows` command group.
func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "workflows",
		Short: "Manage workflows in Everstack",
		Long:  "Workflows are versioned graph pipelines that coordinate models, tools, functions, and agents in Everstack.",
		Example: "  " + strings.TrimSpace(`
  evs workflows list
  evs workflows push support -f workflow.yaml
  evs workflows run support -d '{"messages":[{"role":"user","content":"Help me"}]}'`),
	}
	cmd.AddCommand(newListCmd(), newGetCmd(), newPushCmd(), newRunCmd(), newTestCmd(), newActionsCmd(), newDeleteCmd(), newVersionsCmd(), newPublishCmd(), newUnpublishCmd(), newRunsCmd(), newReplayCmd())
	quiet(cmd)
	return cmd
}

func newListCmd() *cobra.Command {
	var enabled bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List workflows",
		Long:  "List the workflow pipelines registered with Everstack.",
		Example: "  " + strings.TrimSpace(`
  evs workflows list
  evs workflows list --enabled
  evs workflows list -o json`),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			var enabledFilter *bool
			if cmd.Flags().Changed("enabled") {
				enabledFilter = &enabled
			}
			items := make([]*workflowsv1.Workflow, 0)
			err = cmdutil.Paginate(workflowPageSize, func(limit, offset int32) ([]*workflowsv1.Workflow, error) {
				resp, callErr := factory.Workflows().ListWorkflows(cmd.Context(), connect.NewRequest(&workflowsv1.ListWorkflowsRequest{Enabled: enabledFilter, Limit: &limit, Offset: &offset}))
				if callErr != nil {
					return nil, callErr
				}
				return resp.Msg.GetWorkflows(), nil
			}, func(item *workflowsv1.Workflow) bool {
				items = append(items, item)
				return true
			})
			if err != nil {
				return err
			}
			if cmdutil.OutputFlagSet(cmd) {
				objects, convertErr := workflowObjects(items)
				if convertErr != nil {
					return convertErr
				}
				if handled, printErr := cmdutil.PrintStructured(cmd, map[string]any{"workflows": objects}); handled || printErr != nil {
					return printErr
				}
			} else if handled, printErr := cmdutil.PrintStructured(cmd, map[string]any{"workflows": workflowSummaries(items)}); handled || printErr != nil {
				return printErr
			}
			if len(items) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No workflows yet. Push one with `evs workflows push <name> -f <file>`.")
				return nil
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(items))
			for _, item := range workflowSummaries(items) {
				rows = append(rows, []string{item.ID, item.Name, fmt.Sprint(item.Enabled), strconv.Itoa(int(item.Version)), strconv.Itoa(item.NodeCount), item.UpdatedAt})
			}
			printer.Table([]string{"ID", "NAME", "ENABLED", "VERSION", "NODES", "UPDATED"}, rows)
			return nil
		},
	}
	cmd.Flags().BoolVar(&enabled, "enabled", true, "filter by enabled state")
	return cmd
}

func newGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get <name|id>",
		Short: "Get a workflow",
		Long:  "Get one Everstack workflow by name or ID.",
		Example: "  " + strings.TrimSpace(`
  evs workflows get support
  evs workflows get wf_123
  evs workflows get support -o yaml`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			item, err := resolveWorkflow(cmd.Context(), factory, args[0])
			if err != nil {
				return err
			}
			if cmdutil.OutputFlagSet(cmd) {
				object, convertErr := workflowObject(item)
				if convertErr != nil {
					return convertErr
				}
				if handled, printErr := cmdutil.PrintStructured(cmd, object); handled || printErr != nil {
					return printErr
				}
			}
			return printWorkflow(cmd, summarizeWorkflow(item))
		},
	}
}

func newPushCmd() *cobra.Command {
	var file string
	cmd := &cobra.Command{
		Use:   "push <name>",
		Short: "Push a workflow definition",
		Long:  "Create or update an Everstack workflow from a JSON or YAML graph definition.",
		Example: "  " + strings.TrimSpace(`
  evs workflows push support -f workflow.yaml
  evs workflows push support -f workflow.json -o json
  cat workflow.yaml | evs workflows push support -f -`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			data, err := readFile(cmd, file)
			if err != nil {
				return err
			}
			definition, err := parseWorkflowDefinition(data)
			if err != nil {
				return err
			}
			definition.Name = args[0]
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			existing, err := findWorkflowByName(cmd.Context(), factory, args[0])
			if err != nil {
				return err
			}
			var item *workflowsv1.Workflow
			created := existing == nil
			if created {
				resp, callErr := factory.Workflows().CreateWorkflow(cmd.Context(), connect.NewRequest(definition))
				if callErr != nil {
					return cmdutil.MapError(callErr)
				}
				item = resp.Msg.GetWorkflow()
			} else {
				req := &workflowsv1.UpdateWorkflowRequest{Id: existing.GetId(), Name: &definition.Name, Description: definition.Description, Nodes: definition.GetNodes(), Edges: definition.GetEdges(), Viewport: definition.GetViewport()}
				resp, callErr := factory.Workflows().UpdateWorkflow(cmd.Context(), connect.NewRequest(req))
				if callErr != nil {
					return cmdutil.MapError(callErr)
				}
				item = resp.Msg.GetWorkflow()
			}
			object, err := workflowObject(item)
			if err != nil {
				return err
			}
			if handled, printErr := cmdutil.PrintStructured(cmd, object); handled || printErr != nil {
				return printErr
			}
			action := "Updated"
			if created {
				action = "Created"
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s workflow %q (%s).\n", action, item.GetName(), item.GetId())
			cmdutil.Next(cmd, "workflows", "get", item.GetId())
			return nil
		},
	}
	cmd.Flags().StringVarP(&file, "file", "f", "", "workflow definition file, or - for stdin")
	_ = cmd.MarkFlagRequired("file")
	return cmd
}

func newRunCmd() *cobra.Command {
	var data string
	var wait bool
	var waitTimeout time.Duration
	cmd := &cobra.Command{
		Use:   "run <name|id>",
		Short: "Run a workflow",
		Long:  "Start an Everstack workflow execution with chat messages and optional metadata.",
		Example: "  " + strings.TrimSpace(`
  evs workflows run support -d '{"messages":[{"role":"user","content":"Help me"}]}'
  evs workflows run wf_123 -d @input.json --wait
  cat input.json | evs workflows run support -d @- --wait`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			workflow, err := resolveWorkflow(cmd.Context(), factory, args[0])
			if err != nil {
				return err
			}
			input, err := parseRunInput(cmd, data)
			if err != nil {
				return err
			}
			progress := cmdutil.StartProgress(cmd, "Starting workflow")
			defer progress.Stop()
			stream, err := factory.WorkflowsStreaming().ExecuteWorkflow(cmd.Context(), connect.NewRequest(&workflowsv1.ExecuteWorkflowRequest{WorkflowId: workflow.GetId(), Messages: input.Messages, Metadata: input.Metadata}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			defer stream.Close()
			result := workflowRunResult{WorkflowID: workflow.GetId(), Status: "running"}
			for stream.Receive() {
				event := stream.Msg()
				result.Events++
				progress.Update(fmt.Sprintf("Running workflow (%d events)", result.Events))
				if result.ExecutionID == "" {
					result.ExecutionID = event.GetData()["execution_id"]
				}
				if event.GetChunkContent() != "" {
					result.Output += event.GetChunkContent()
				}
				if event.GetError() != "" {
					result.Error = event.GetError()
					result.Status = "failed"
				}
				result.Data = redactStringMap(event.GetData())
				if event.GetType() == "done" && result.Status != "failed" {
					result.Status = "completed"
				}
			}
			if err := stream.Err(); err != nil {
				return cmdutil.MapError(err)
			}
			if result.Status == "running" {
				result.Status = "completed"
			}
			if wait {
				if result.ExecutionID == "" {
					return fmt.Errorf("workflow execution did not return an execution ID")
				}
				waitContext, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
				progress.Update("Waiting for workflow completion")
				execution, waitErr := waitForExecution(waitContext, factory, result.ExecutionID, waitTimeout)
				progress.Stop()
				stop()
				if waitErr != nil {
					if errors.Is(waitErr, errWorkflowInterrupted) {
						fmt.Fprintf(cmd.ErrOrStderr(), "interrupted; run %s is still running\n", result.ExecutionID)
						workflowExit(130)
					}
					return waitErr
				}
				result.Status, result.Output, result.Error = execution.GetStatus(), execution.GetOutputContent(), execution.GetErrorMessage()
			}
			progress.Stop()
			handled, printErr := cmdutil.PrintStructured(cmd, result)
			if printErr != nil {
				return printErr
			}
			if !handled {
				printer, err := cmdutil.Printer(cmd)
				if err != nil {
					return err
				}
				printer.Table([]string{"FIELD", "VALUE"}, [][]string{{"Execution ID", result.ExecutionID}, {"Status", result.Status}, {"Output", result.Output}, {"Error", result.Error}})
			}
			if wait && result.Status == "failed" {
				return &cmdutil.ExitCodeError{Code: 1}
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&data, "data", "d", `{"messages":[]}`, "run input as JSON, @file, or @- for stdin")
	cmd.Flags().BoolVar(&wait, "wait", false, "wait for persisted execution status")
	cmd.Flags().DurationVar(&waitTimeout, "wait-timeout", 2*time.Minute, "maximum time to wait for execution status")
	return cmd
}

func newDeleteCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "delete <name|id>",
		Aliases: []string{"remove"},
		Short:   "Delete a workflow",
		Long:    "Delete one workflow pipeline from Everstack.",
		Example: "  " + strings.TrimSpace(`
  evs workflows delete support
  evs workflows delete wf_123 --yes
  evs workflows remove support --yes`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			item, err := resolveWorkflow(cmd.Context(), factory, args[0])
			if err != nil {
				return err
			}
			if !cmdutil.Confirm(cmd, fmt.Sprintf("Delete workflow %q (%s)?", item.GetName(), item.GetId())) {
				return fmt.Errorf("workflow deletion cancelled")
			}
			resp, err := factory.Workflows().DeleteWorkflow(cmd.Context(), connect.NewRequest(&workflowsv1.DeleteWorkflowRequest{Id: item.GetId()}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			if !resp.Msg.GetSuccess() {
				return fmt.Errorf("Everstack did not delete workflow %q: %s", item.GetName(), resp.Msg.GetMessage())
			}
			result := map[string]any{"id": item.GetId(), "name": item.GetName(), "deleted": true}
			if handled, printErr := cmdutil.PrintStructured(cmd, result); handled || printErr != nil {
				return printErr
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Deleted workflow %q (%s).\n", item.GetName(), item.GetId())
			return nil
		},
	}
}

func newVersionsCmd() *cobra.Command {
	var version int32
	cmd := &cobra.Command{
		Use:   "versions <name|id>",
		Short: "List workflow versions",
		Long:  "List the published version history for an Everstack workflow or inspect one version.",
		Example: "  " + strings.TrimSpace(`
  evs workflows versions support
  evs workflows versions wf_123 --version 3
  evs workflows versions support -o json`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			workflow, err := resolveWorkflow(cmd.Context(), factory, args[0])
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("version") {
				if version < 1 {
					return fmt.Errorf("--version must be greater than zero")
				}
				resp, callErr := factory.Workflows().GetWorkflowAtVersion(cmd.Context(), connect.NewRequest(&workflowsv1.GetWorkflowAtVersionRequest{Id: workflow.GetId(), Version: version}))
				if callErr != nil {
					return cmdutil.MapError(callErr)
				}
				object, convertErr := workflowObject(resp.Msg.GetWorkflow())
				if convertErr != nil {
					return convertErr
				}
				result := map[string]any{"workflow": object, "changes": resp.Msg.GetChanges(), "details": resp.Msg.GetDetails()}
				if handled, printErr := cmdutil.PrintStructured(cmd, result); handled || printErr != nil {
					return printErr
				}
				return printWorkflow(cmd, summarizeWorkflow(resp.Msg.GetWorkflow()))
			}
			resp, err := factory.Workflows().GetWorkflowVersionHistory(cmd.Context(), connect.NewRequest(&workflowsv1.GetWorkflowVersionHistoryRequest{Id: workflow.GetId()}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			items := make([]versionView, 0, len(resp.Msg.GetVersions()))
			for _, item := range resp.Msg.GetVersions() {
				items = append(items, versionView{Version: item.GetVersion(), EventType: item.GetEventType(), Timestamp: timestamp(item.GetTimestamp()), Changes: item.GetChanges()})
			}
			if handled, printErr := cmdutil.PrintStructured(cmd, map[string]any{"workflow_id": workflow.GetId(), "versions": items}); handled || printErr != nil {
				return printErr
			}
			if len(items) == 0 {
				fmt.Fprintf(cmd.OutOrStdout(), "Workflow %q has no published versions yet.\n", workflow.GetName())
				return nil
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(items))
			for _, item := range items {
				rows = append(rows, []string{strconv.Itoa(int(item.Version)), item.EventType, strings.Join(item.Changes, "; "), item.Timestamp})
			}
			printer.Table([]string{"VERSION", "EVENT", "CHANGES", "TIME"}, rows)
			return nil
		},
	}
	cmd.Flags().Int32Var(&version, "version", 0, "inspect one workflow version")
	return cmd
}

func newFactory(cmd *cobra.Command) (*client.Factory, error) {
	factory, _, err := cmdutil.NewFactory(cmd, cliruntime.Overrides{}, 0)
	return factory, err
}

func resolveWorkflow(ctx context.Context, factory *client.Factory, value string) (*workflowsv1.Workflow, error) {
	items, err := listWorkflows(ctx, factory)
	if err != nil {
		return nil, err
	}
	var named *workflowsv1.Workflow
	for _, item := range items {
		if item.GetId() == value {
			return getWorkflow(ctx, factory, item.GetId())
		}
		if item.GetName() == value {
			if named != nil {
				return nil, fmt.Errorf("more than one workflow is named %q; use an ID", value)
			}
			named = item
		}
	}
	if named != nil {
		return getWorkflow(ctx, factory, named.GetId())
	}
	return nil, fmt.Errorf("workflow %q not found", value)
}

func findWorkflowByName(ctx context.Context, factory *client.Factory, name string) (*workflowsv1.Workflow, error) {
	items, err := listWorkflows(ctx, factory)
	if err != nil {
		return nil, err
	}
	var match *workflowsv1.Workflow
	for _, item := range items {
		if item.GetName() != name {
			continue
		}
		if match != nil {
			return nil, fmt.Errorf("more than one workflow is named %q; use unique workflow names", name)
		}
		match = item
	}
	return match, nil
}

func listWorkflows(ctx context.Context, factory *client.Factory) ([]*workflowsv1.Workflow, error) {
	items := make([]*workflowsv1.Workflow, 0)
	err := cmdutil.Paginate(workflowPageSize, func(limit, offset int32) ([]*workflowsv1.Workflow, error) {
		resp, callErr := factory.Workflows().ListWorkflows(ctx, connect.NewRequest(&workflowsv1.ListWorkflowsRequest{Limit: &limit, Offset: &offset}))
		if callErr != nil {
			return nil, callErr
		}
		return resp.Msg.GetWorkflows(), nil
	}, func(item *workflowsv1.Workflow) bool {
		items = append(items, item)
		return true
	})
	return items, err
}

func getWorkflow(ctx context.Context, factory *client.Factory, id string) (*workflowsv1.Workflow, error) {
	resp, err := factory.Workflows().GetWorkflow(ctx, connect.NewRequest(&workflowsv1.GetWorkflowRequest{Id: id}))
	if err != nil {
		return nil, cmdutil.MapError(err)
	}
	if resp.Msg.GetWorkflow() == nil {
		return nil, fmt.Errorf("workflow %q not found", id)
	}
	return resp.Msg.GetWorkflow(), nil
}

func parseWorkflowDefinition(data []byte) (*workflowsv1.CreateWorkflowRequest, error) {
	jsonData := data
	if !json.Valid(data) {
		var decoded any
		if err := yaml.Unmarshal(data, &decoded); err != nil {
			return nil, fmt.Errorf("parse workflow definition as JSON or YAML: %w", err)
		}
		var err error
		jsonData, err = json.Marshal(decoded)
		if err != nil {
			return nil, fmt.Errorf("convert workflow YAML to JSON: %w", err)
		}
	}
	request := &workflowsv1.CreateWorkflowRequest{}
	if err := (protojson.UnmarshalOptions{DiscardUnknown: false}).Unmarshal(jsonData, request); err != nil {
		return nil, fmt.Errorf("parse workflow definition: %w", err)
	}
	return request, nil
}

func parseRunInput(cmd *cobra.Command, value string) (workflowRunInput, error) {
	data := []byte(value)
	if strings.HasPrefix(value, "@") {
		var err error
		data, err = readFile(cmd, strings.TrimPrefix(value, "@"))
		if err != nil {
			return workflowRunInput{}, err
		}
	}
	var input workflowRunInput
	if err := json.Unmarshal(data, &input); err != nil {
		return workflowRunInput{}, fmt.Errorf("parse workflow input JSON: %w", err)
	}
	return input, nil
}

func waitForExecution(ctx context.Context, factory *client.Factory, id string, timeout time.Duration) (*workflowsv1.WorkflowExecution, error) {
	parent := ctx
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			if parent.Err() != nil {
				return nil, fmt.Errorf("%w; run %s is still running", errWorkflowInterrupted, id)
			}
			return nil, fmt.Errorf("timed out waiting for workflow execution %q", id)
		default:
		}
		resp, err := factory.Workflows().GetWorkflowExecution(ctx, connect.NewRequest(&workflowsv1.GetWorkflowExecutionRequest{ExecutionId: id}))
		if err == nil && resp.Msg.GetExecution() != nil {
			execution := resp.Msg.GetExecution()
			if execution.GetStatus() == "completed" || execution.GetStatus() == "failed" {
				return execution, nil
			}
		} else if err != nil && connect.CodeOf(err) != connect.CodeNotFound {
			return nil, cmdutil.MapError(err)
		}
		select {
		case <-ctx.Done():
			if parent.Err() != nil {
				return nil, fmt.Errorf("%w; run %s is still running", errWorkflowInterrupted, id)
			}
			return nil, fmt.Errorf("timed out waiting for workflow execution %q", id)
		case <-ticker.C:
		}
	}
}

func readFile(cmd *cobra.Command, path string) ([]byte, error) {
	if path == "" {
		return nil, fmt.Errorf("-f/--file is required")
	}
	if path == "-" {
		data, err := io.ReadAll(cmd.InOrStdin())
		if err != nil {
			return nil, fmt.Errorf("read workflow data from stdin: %w", err)
		}
		return data, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read workflow file %q: %w", path, err)
	}
	return data, nil
}

func workflowObject(item *workflowsv1.Workflow) (map[string]any, error) {
	if item == nil {
		return map[string]any{}, nil
	}
	data, err := (protojson.MarshalOptions{UseProtoNames: true}).Marshal(item)
	if err != nil {
		return nil, fmt.Errorf("encode workflow: %w", err)
	}
	var object map[string]any
	if err := json.Unmarshal(data, &object); err != nil {
		return nil, fmt.Errorf("decode workflow output: %w", err)
	}
	return redactMap(object), nil
}

func workflowObjects(items []*workflowsv1.Workflow) ([]map[string]any, error) {
	objects := make([]map[string]any, 0, len(items))
	for _, item := range items {
		object, err := workflowObject(item)
		if err != nil {
			return nil, err
		}
		objects = append(objects, object)
	}
	return objects, nil
}

func summarizeWorkflow(item *workflowsv1.Workflow) workflowSummary {
	if item == nil {
		return workflowSummary{}
	}
	return workflowSummary{ID: item.GetId(), Name: item.GetName(), Description: item.GetDescription(), Enabled: item.GetEnabled(), Version: item.GetVersion(), NodeCount: len(item.GetNodes()), EdgeCount: len(item.GetEdges()), CreatedAt: timestamp(item.GetCreatedAt()), UpdatedAt: timestamp(item.GetUpdatedAt())}
}

func workflowSummaries(items []*workflowsv1.Workflow) []workflowSummary {
	result := make([]workflowSummary, 0, len(items))
	for _, item := range items {
		result = append(result, summarizeWorkflow(item))
	}
	return result
}

func printWorkflow(cmd *cobra.Command, item workflowSummary) error {
	if handled, err := cmdutil.PrintStructured(cmd, item); handled || err != nil {
		return err
	}
	printer, err := cmdutil.Printer(cmd)
	if err != nil {
		return err
	}
	printer.Table([]string{"FIELD", "VALUE"}, [][]string{{"ID", item.ID}, {"Name", item.Name}, {"Description", item.Description}, {"Enabled", fmt.Sprint(item.Enabled)}, {"Version", fmt.Sprint(item.Version)}, {"Nodes", fmt.Sprint(item.NodeCount)}, {"Edges", fmt.Sprint(item.EdgeCount)}, {"Created", item.CreatedAt}, {"Updated", item.UpdatedAt}})
	return nil
}

func timestamp(value *timestamppb.Timestamp) string {
	if value == nil {
		return ""
	}
	return value.AsTime().UTC().Format("2006-01-02T15:04:05Z")
}

func redactMap(values map[string]any) map[string]any {
	redacted := make(map[string]any, len(values))
	for key, value := range values {
		if looksSecret(key) {
			redacted[key] = "[REDACTED]"
			continue
		}
		switch typed := value.(type) {
		case map[string]any:
			redacted[key] = redactMap(typed)
		case []any:
			items := make([]any, 0, len(typed))
			for _, item := range typed {
				if nested, ok := item.(map[string]any); ok {
					items = append(items, redactMap(nested))
				} else {
					items = append(items, item)
				}
			}
			redacted[key] = items
		default:
			redacted[key] = value
		}
	}
	return redacted
}

func looksSecret(key string) bool {
	lower := strings.ToLower(key)
	switch lower {
	case "prompt_tokens", "completion_tokens", "total_tokens":
		return false
	}
	return strings.Contains(lower, "authorization") || strings.Contains(lower, "api-key") || strings.Contains(lower, "api_key") || strings.Contains(lower, "token") || strings.Contains(lower, "secret") || strings.Contains(lower, "password")
}

func redactStringMap(values map[string]string) map[string]string {
	if values == nil {
		return nil
	}
	redacted := make(map[string]string, len(values))
	for key, value := range values {
		if looksSecret(key) {
			redacted[key] = "[REDACTED]"
		} else {
			redacted[key] = value
		}
	}
	return redacted
}

func quiet(parent *cobra.Command) {
	for _, child := range parent.Commands() {
		child.SilenceUsage = true
		child.SilenceErrors = true
		quiet(child)
	}
}
