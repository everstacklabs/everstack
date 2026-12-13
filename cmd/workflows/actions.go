package workflows

import (
	"encoding/json"
	"strings"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/workflows/v1"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/encoding/protojson"
)

func newActionsCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "actions [search]",
		Short:   "Find gateway actions for workflow steps and agent tools",
		Long:    "List workspace actions on the active gateway. JSON and YAML output include typed inputs, outputs, enum choices and required permissions.",
		Example: "  evs workflows actions memory -o json",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			response, err := factory.Workflows().ListWorkflowActions(cmd.Context(), connect.NewRequest(&pb.ListWorkflowActionsRequest{}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			search := strings.ToLower(strings.Join(args, ""))
			actions := &pb.ListWorkflowActionsResponse{}
			rows := [][]string{}
			for _, a := range response.Msg.Actions {
				if !strings.Contains(strings.ToLower(a.Category+" "+a.Id+" "+a.Permission), search) {
					continue
				}
				actions.Actions = append(actions.Actions, a)
				rows = append(rows, []string{a.Category, a.Method, a.Permission, a.Id})
			}
			if cmdutil.OutputFlagSet(cmd) {
				data, err := (protojson.MarshalOptions{EmitUnpopulated: true}).Marshal(actions)
				if err != nil {
					return err
				}
				var fields map[string]any
				if err = json.Unmarshal(data, &fields); err != nil {
					return err
				}
				if handled, err := cmdutil.PrintStructured(cmd, fields); handled || err != nil {
					return err
				}
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			printer.Table([]string{"CATEGORY", "ACTION", "PERMISSION", "ID"}, rows)
			return nil
		},
	}
}
