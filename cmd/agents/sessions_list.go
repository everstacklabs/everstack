package agents

import (
	"fmt"
	"strconv"
	"time"

	"github.com/everstacklabs/everstack/internal/cli/output"
	"github.com/spf13/cobra"
)

// sessionRow is the --json shape of one listed session.
type sessionRow struct {
	ID        string `json:"id"`
	Status    string `json:"status"`
	Turns     int32  `json:"turns"`
	Tokens    int32  `json:"total_tokens"`
	CreatedAt string `json:"created_at,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
	Summary   string `json:"summary,omitempty"`
}

func newSessionsListCmd(options *connectionOptions) *cobra.Command {
	var (
		limit      int32
		outputJSON bool
	)
	cmd := &cobra.Command{
		Use:   "list <name|id>",
		Short: "List an agent's recent sessions",
		Long: `List an agent's sessions, most recent first.

Continue one with ` + "`evs agents run <name> --session <id>`" + `, or pick up the
latest with ` + "`evs agents run <name> --continue`" + `.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if limit < 1 || limit > 200 {
				return fmt.Errorf("--limit must be between 1 and 200")
			}
			connection := *options
			connection.command = cmd
			factory, err := requireFactory(connection)
			if err != nil {
				return err
			}
			api := newPlatformAPI(factory)
			ctx := cmd.Context()

			agent, known, err := api.ResolveAgent(ctx, args[0])
			if err != nil {
				return err
			}
			if agent == nil {
				return unknownAgentError(args[0], known)
			}
			sessions, _, err := api.ListSessions(ctx, agent.GetId(), limit)
			if err != nil {
				return err
			}

			rows := make([]sessionRow, 0, len(sessions))
			for _, s := range sessions {
				row := sessionRow{
					ID:      s.GetId(),
					Status:  sessionStatusText(s.GetStatus()),
					Turns:   s.GetTurnCount(),
					Tokens:  s.GetTotalTokens(),
					Summary: oneLine(s.GetSummary()),
				}
				if t := s.GetCreatedAt(); t != nil {
					row.CreatedAt = t.AsTime().UTC().Format(time.RFC3339)
				}
				if t := s.GetUpdatedAt(); t != nil {
					row.UpdatedAt = t.AsTime().UTC().Format(time.RFC3339)
				}
				rows = append(rows, row)
			}

			printer := &output.Printer{Out: cmd.OutOrStdout()}
			if outputJSON {
				return printer.JSON(rows)
			}
			if len(rows) == 0 {
				fmt.Fprintf(cmd.ErrOrStderr(), "No sessions yet. Start one with `evs agents run %s`.\n", agent.GetName())
				return nil
			}
			now := time.Now()
			table := make([][]string, 0, len(rows))
			for i, row := range rows {
				table = append(table, []string{
					row.ID,
					row.Status,
					strconv.Itoa(int(row.Turns)),
					formatCount(int64(row.Tokens)),
					relativeTime(sessions[i].GetUpdatedAt().AsTime(), now),
					truncate(row.Summary, 48, "..."),
				})
			}
			printer.Table([]string{"SESSION", "STATUS", "TURNS", "TOKENS", "UPDATED", "SUMMARY"}, table)
			return nil
		},
	}
	cmd.Flags().Int32Var(&limit, "limit", 20, "how many sessions to list")
	cmd.Flags().BoolVar(&outputJSON, "json", false, "output JSON")
	return cmd
}
