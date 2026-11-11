package agents

import (
	"fmt"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	agentsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/spf13/cobra"
)

type sessionView struct {
	ID        string `json:"id" yaml:"id"`
	AgentID   string `json:"agent_id" yaml:"agent_id"`
	Status    string `json:"status" yaml:"status"`
	Turns     int32  `json:"turns" yaml:"turns"`
	Tokens    int32  `json:"tokens" yaml:"tokens"`
	Summary   string `json:"summary" yaml:"summary"`
	CreatedAt string `json:"created_at,omitempty" yaml:"created_at,omitempty"`
}

func newSessionsCmd(options *connectionOptions) *cobra.Command {
	group := &cobra.Command{Use: "sessions", Short: "Manage agent sessions"}
	group.AddCommand(newSessionsListCmd(options), newSessionGetCmd(options), newSessionCancelCmd(options))
	return group
}

func newSessionsListCmd(options *connectionOptions) *cobra.Command {
	return &cobra.Command{
		Use: "list <agent>", Short: "List sessions for an agent", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := requireFactory(*options)
			if err != nil {
				return err
			}
			agent, err := resolveAgent(cmd.Context(), factory, args[0])
			if err != nil {
				return err
			}
			items := make([]sessionView, 0)
			err = cmdutil.Paginate(managementPageSize, func(limit, offset int32) ([]*agentsv1.AgentSession, error) {
				resp, callErr := factory.Agents().ListSessions(cmd.Context(), connect.NewRequest(&agentsv1.ListSessionsRequest{AgentId: ptr(agent.GetId()), Limit: &limit, Offset: &offset}))
				if callErr != nil {
					return nil, callErr
				}
				return resp.Msg.GetSessions(), nil
			}, func(session *agentsv1.AgentSession) bool {
				items = append(items, makeSessionView(session))
				return true
			})
			if err != nil {
				return err
			}
			return printSessions(cmd, items)
		},
	}
}

func newSessionGetCmd(options *connectionOptions) *cobra.Command {
	return &cobra.Command{
		Use: "get <session-id>", Short: "Get an agent session", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := requireFactory(*options)
			if err != nil {
				return err
			}
			resp, err := factory.Agents().GetSession(cmd.Context(), connect.NewRequest(&agentsv1.GetSessionRequest{Id: args[0]}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			item := makeSessionView(resp.Msg.GetSession())
			if printed, err := cmdutil.PrintStructured(cmd, item); printed {
				return err
			}
			return printSessions(cmd, []sessionView{item})
		},
	}
}

func newSessionCancelCmd(options *connectionOptions) *cobra.Command {
	return &cobra.Command{
		Use: "cancel <session-id>", Short: "Cancel an agent session", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmdutil.Confirm(cmd, fmt.Sprintf("Cancel session %q?", args[0])) {
				return nil
			}
			factory, err := requireFactory(*options)
			if err != nil {
				return err
			}
			resp, err := factory.Agents().CancelSession(cmd.Context(), connect.NewRequest(&agentsv1.CancelSessionRequest{SessionId: args[0]}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			result := map[string]any{"id": args[0], "cancelled": resp.Msg.GetSuccess(), "message": resp.Msg.GetMessage()}
			if printed, err := cmdutil.PrintStructured(cmd, result); printed {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Cancelled session %s\n", args[0])
			return nil
		},
	}
}

func makeSessionView(session *agentsv1.AgentSession) sessionView {
	created := ""
	if session.GetCreatedAt() != nil {
		created = session.GetCreatedAt().AsTime().Format("2006-01-02T15:04:05Z07:00")
	}
	return sessionView{ID: session.GetId(), AgentID: session.GetAgentId(), Status: enumLabel(session.GetStatus().String(), "SESSION_STATUS_"), Turns: session.GetTurnCount(), Tokens: session.GetTotalTokens(), Summary: session.GetSummary(), CreatedAt: created}
}

func printSessions(cmd *cobra.Command, items []sessionView) error {
	if printed, err := cmdutil.PrintStructured(cmd, items); printed {
		return err
	}
	printer, err := cmdutil.Printer(cmd)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(items))
	for _, item := range items {
		rows = append(rows, []string{item.ID, item.Status, fmt.Sprint(item.Turns), fmt.Sprint(item.Tokens), item.Summary})
	}
	printer.Table([]string{"ID", "STATUS", "TURNS", "TOKENS", "SUMMARY"}, rows)
	return nil
}

func ptr[T any](value T) *T { return &value }
