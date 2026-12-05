package workflows

import (
	"fmt"
	"strings"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	workflowsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/workflows/v1"
	"github.com/spf13/cobra"
)

type workflowPublishedView struct {
	ID        string `json:"id" yaml:"id"`
	Name      string `json:"name" yaml:"name"`
	Published bool   `json:"published" yaml:"published"`
}

func newPublishCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "publish <name|id>",
		Short: "Publish a workflow so its triggers and API run the latest version",
		Long:  "Publish the current workflow draft and make its latest version available to triggers and API calls.",
		Example: "  " + strings.TrimSpace(`
  evs workflows publish support
  evs workflows publish wf_123 -o json`),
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
			resp, err := factory.Workflows().PublishWorkflow(cmd.Context(), connect.NewRequest(&workflowsv1.PublishWorkflowRequest{Id: workflow.GetId()}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			return printWorkflowPublished(cmd, resp.Msg.GetWorkflow(), workflow)
		},
	}
}

func newUnpublishCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "unpublish <name|id>",
		Short: "Stop serving a published workflow",
		Long:  "Unpublish a workflow so its triggers and API stop serving it.",
		Example: "  " + strings.TrimSpace(`
  evs workflows unpublish support
  evs workflows unpublish wf_123 --yes`),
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
			if !cmdutil.Confirm(cmd, fmt.Sprintf("Unpublish workflow %q (%s)?", workflow.GetName(), workflow.GetId())) {
				return fmt.Errorf("workflow unpublish cancelled")
			}
			resp, err := factory.Workflows().UnpublishWorkflow(cmd.Context(), connect.NewRequest(&workflowsv1.UnpublishWorkflowRequest{Id: workflow.GetId()}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			return printWorkflowPublished(cmd, resp.Msg.GetWorkflow(), workflow)
		},
	}
}

func printWorkflowPublished(cmd *cobra.Command, workflow, resolved *workflowsv1.Workflow) error {
	if workflow == nil || resolved == nil {
		return fmt.Errorf("Everstack returned an empty workflow")
	}
	id := workflow.GetId()
	if id == "" {
		id = resolved.GetId()
	}
	name := workflow.GetName()
	if name == "" {
		name = resolved.GetName()
	}
	view := workflowPublishedView{ID: id, Name: name, Published: workflow.GetEnabled()}
	if handled, err := cmdutil.PrintStructured(cmd, view); handled || err != nil {
		return err
	}
	printer, err := cmdutil.Printer(cmd)
	if err != nil {
		return err
	}
	printer.Table([]string{"NAME", "ID", "PUBLISHED"}, [][]string{{view.Name, view.ID, fmt.Sprint(view.Published)}})
	return nil
}
