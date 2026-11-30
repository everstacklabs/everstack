package agents

import (
	"encoding/json"
	"fmt"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	agentsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/structpb"
)

type triggerView struct {
	ID      string `json:"id" yaml:"id"`
	Name    string `json:"name" yaml:"name"`
	Type    string `json:"type" yaml:"type"`
	Enabled bool   `json:"enabled" yaml:"enabled"`
	State   string `json:"circuit_state" yaml:"circuit_state"`
}

func newTriggersCmd(options *connectionOptions) *cobra.Command {
	group := &cobra.Command{Use: "triggers", Short: "Manage agent triggers"}
	group.AddCommand(newTriggersListCmd(options), newTriggerDeleteCmd(options), newTriggerTestCmd(options))
	return group
}

func newTriggersListCmd(options *connectionOptions) *cobra.Command {
	return &cobra.Command{
		Use: "list <agent>", Short: "List triggers for an agent", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := requireFactory(*options)
			if err != nil {
				return err
			}
			agent, err := resolveAgent(cmd.Context(), factory, args[0])
			if err != nil {
				return err
			}
			resp, err := factory.Agents().ListAgentTriggers(cmd.Context(), connect.NewRequest(&agentsv1.ListAgentTriggersRequest{AgentId: agent.GetId()}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			items := make([]triggerView, 0, len(resp.Msg.GetTriggers()))
			for _, trigger := range resp.Msg.GetTriggers() {
				items = append(items, makeTriggerView(trigger))
			}
			if printed, err := cmdutil.PrintStructured(cmd, items); printed {
				return err
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(items))
			for _, item := range items {
				rows = append(rows, []string{item.ID, item.Name, item.Type, fmt.Sprint(item.Enabled), item.State})
			}
			printer.Table([]string{"ID", "NAME", "TYPE", "ENABLED", "CIRCUIT"}, rows)
			return nil
		},
	}
}

func newTriggerDeleteCmd(options *connectionOptions) *cobra.Command {
	return &cobra.Command{
		Use: "delete <trigger-id>", Short: "Delete an agent trigger", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmdutil.Confirm(cmd, fmt.Sprintf("Delete trigger %q?", args[0])) {
				return nil
			}
			factory, err := requireFactory(*options)
			if err != nil {
				return err
			}
			_, err = factory.Agents().DeleteAgentTrigger(cmd.Context(), connect.NewRequest(&agentsv1.DeleteAgentTriggerRequest{Id: args[0]}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			result := map[string]any{"id": args[0], "deleted": true}
			if printed, err := cmdutil.PrintStructured(cmd, result); printed {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Deleted trigger %s\n", args[0])
			return nil
		},
	}
}

func newTriggerTestCmd(options *connectionOptions) *cobra.Command {
	var payload string
	command := &cobra.Command{
		Use: "test <trigger-id>", Short: "Test an agent trigger", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			values := map[string]any{}
			if payload != "" {
				if err := json.Unmarshal([]byte(payload), &values); err != nil {
					return fmt.Errorf("parse --payload: %w", err)
				}
			}
			structured, err := structpb.NewStruct(values)
			if err != nil {
				return fmt.Errorf("parse --payload: %w", err)
			}
			factory, err := requireFactory(*options)
			if err != nil {
				return err
			}
			resp, err := factory.Agents().TestAgentTrigger(cmd.Context(), connect.NewRequest(&agentsv1.TestAgentTriggerRequest{Id: args[0], TestPayload: structured}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			execution := resp.Msg.GetExecution()
			result := map[string]any{"id": execution.GetId(), "trigger_id": execution.GetTriggerId(), "session_id": execution.GetSessionId(), "status": execution.GetStatus(), "error": execution.GetErrorMessage()}
			if printed, err := cmdutil.PrintStructured(cmd, result); printed {
				return err
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			printer.Table([]string{"ID", "STATUS", "SESSION", "ERROR"}, [][]string{{execution.GetId(), execution.GetStatus(), execution.GetSessionId(), execution.GetErrorMessage()}})
			return nil
		},
	}
	command.Flags().StringVar(&payload, "payload", "", "JSON payload for the trigger test")
	return command
}

func makeTriggerView(trigger *agentsv1.AgentTrigger) triggerView {
	return triggerView{ID: trigger.GetId(), Name: trigger.GetName(), Type: trigger.GetTriggerType(), Enabled: trigger.GetEnabled(), State: trigger.GetCircuitState()}
}
