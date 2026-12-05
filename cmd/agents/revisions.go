package agents

import (
	"fmt"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	agentsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/spf13/cobra"
)

type revisionView struct {
	ID        string `json:"id" yaml:"id"`
	AgentID   string `json:"agent_id" yaml:"agent_id"`
	Number    int32  `json:"number" yaml:"number"`
	Digest    string `json:"digest" yaml:"digest"`
	Files     int    `json:"files" yaml:"files"`
	Functions int    `json:"functions" yaml:"functions"`
	CreatedBy string `json:"created_by" yaml:"created_by"`
	CreatedAt string `json:"created_at,omitempty" yaml:"created_at,omitempty"`
}

func newRevisionsCmd(options *connectionOptions) *cobra.Command {
	group := &cobra.Command{Use: "revisions", Short: "Inspect agent source revisions"}
	group.AddCommand(newRevisionGetCmd(options))
	return group
}

func newRevisionGetCmd(options *connectionOptions) *cobra.Command {
	var active bool
	command := &cobra.Command{
		Use: "get <agent>", Short: "Get an agent source revision", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := requireFactory(*options)
			if err != nil {
				return err
			}
			agent, err := resolveAgent(cmd.Context(), factory, args[0])
			if err != nil {
				return err
			}
			var revision *agentsv1.AgentRevision
			if active {
				resp, callErr := factory.Agents().GetActiveAgentRevision(cmd.Context(), connect.NewRequest(&agentsv1.GetActiveAgentRevisionRequest{AgentId: agent.GetId()}))
				if callErr != nil {
					return cmdutil.MapError(callErr)
				}
				revision = resp.Msg.GetRevision()
			} else {
				revisionID := agent.GetActiveRevisionId()
				if revisionID == "" {
					return fmt.Errorf("agent %q has no active revision", agent.GetName())
				}
				resp, callErr := factory.Agents().GetAgentRevision(cmd.Context(), connect.NewRequest(&agentsv1.GetAgentRevisionRequest{RevisionId: revisionID}))
				if callErr != nil {
					return cmdutil.MapError(callErr)
				}
				revision = resp.Msg.GetRevision()
			}
			view := revisionView{ID: revision.GetId(), AgentID: revision.GetAgentId(), Number: revision.GetNumber(), Digest: revision.GetDigest(), Files: len(revision.GetFiles()), Functions: len(revision.GetFunctions()), CreatedBy: revision.GetCreatedBy(), CreatedAt: timestamp(revision.GetCreatedAt())}
			if printed, err := cmdutil.PrintStructured(cmd, view); printed {
				return err
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			printer.Table([]string{"ID", "NUMBER", "DIGEST", "FILES", "FUNCTIONS", "CREATED"}, [][]string{{view.ID, fmt.Sprint(view.Number), view.Digest, fmt.Sprint(view.Files), fmt.Sprint(view.Functions), view.CreatedAt}})
			return nil
		},
	}
	command.Flags().BoolVar(&active, "active", false, "read the server's active revision directly")
	return command
}
