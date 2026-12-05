// Package issues implements recurring failure inspection commands for the Everstack CLI.
package issues

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	cliruntime "github.com/everstacklabs/everstack/internal/cli/runtime"
	issuesv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/issues/v1"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const issuePageSize = int32(100)

type timeOptions struct {
	since string
	from  string
	until string
}

type issueView struct {
	Fingerprint string `json:"fingerprint" yaml:"fingerprint"`
	Title       string `json:"title" yaml:"title"`
	Category    string `json:"category" yaml:"category"`
	Status      string `json:"status" yaml:"status"`
	Count       int64  `json:"count" yaml:"count"`
	FirstSeen   string `json:"first_seen,omitempty" yaml:"first_seen,omitempty"`
	LastSeen    string `json:"last_seen,omitempty" yaml:"last_seen,omitempty"`
	Provider    string `json:"provider,omitempty" yaml:"provider,omitempty"`
	Model       string `json:"model,omitempty" yaml:"model,omitempty"`
}

// New creates the evs issues command group.
func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "issues",
		Short: "Inspect recurring failures in Everstack",
		Long:  "Issues group recurring trace failures by a stable fingerprint so their frequency and examples can be investigated.",
		Example: "  evs issues list --status unresolved\n" +
			"  evs issues list --since 24h\n" +
			"  evs issues get a91f32c4",
	}
	cmd.AddCommand(newListCmd(), newGetCmd(), newStatusCmd("resolve", issuesv1.IssueStatus_ISSUE_STATUS_RESOLVED), newStatusCmd("ignore", issuesv1.IssueStatus_ISSUE_STATUS_IGNORED), newStatusCmd("reopen", issuesv1.IssueStatus_ISSUE_STATUS_UNRESOLVED))
	silenceSubcommands(cmd)
	return cmd
}

func newListCmd() *cobra.Command {
	times := timeOptions{since: "24h"}
	var (
		status string
		query  string
		limit  int32
	)
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List recurring failure groups",
		Long:  "List issues in a time range with optional lifecycle status and title or signature search filters.",
		Example: "  evs issues list --status unresolved --since 6h\n" +
			"  evs issues list --query timeout --limit 50\n" +
			"  evs issues list --from 2026-11-11T00:00:00Z --until 2026-11-12T00:00:00Z -o json",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if limit <= 0 {
				return fmt.Errorf("--limit must be greater than zero")
			}
			from, until, err := resolveTimeRange(time.Now(), times)
			if err != nil {
				return err
			}
			statusFilter, err := parseStatus(status)
			if err != nil {
				return err
			}
			factory, _, err := cmdutil.NewFactory(cmd, cliruntime.Overrides{}, 0)
			if err != nil {
				return err
			}
			items := make([]issueView, 0, limit)
			err = cmdutil.Paginate(issuePageSize, func(pageLimit, offset int32) ([]*issuesv1.Issue, error) {
				remaining := limit - int32(len(items))
				if remaining <= 0 {
					return nil, nil
				}
				if pageLimit > remaining {
					pageLimit = remaining
				}
				resp, err := factory.Issues().ListIssues(cmd.Context(), connect.NewRequest(&issuesv1.ListIssuesRequest{
					From: timestamppb.New(from), To: timestamppb.New(until), StatusFilter: statusFilter,
					Query: query, Limit: pageLimit, Offset: offset,
				}))
				if err != nil {
					return nil, err
				}
				return resp.Msg.GetIssues(), nil
			}, func(issue *issuesv1.Issue) bool {
				items = append(items, makeIssueView(issue))
				return int32(len(items)) < limit
			})
			if err != nil {
				return err
			}
			return printIssues(cmd, items)
		},
	}
	addTimeFlags(cmd, &times)
	cmd.Flags().StringVar(&status, "status", "", "lifecycle status: unresolved, resolved, ignored, or regressed")
	cmd.Flags().StringVar(&query, "query", "", "case-insensitive title or signature substring")
	cmd.Flags().Int32Var(&limit, "limit", 100, "maximum number of issues")
	return cmd
}

func newGetCmd() *cobra.Command {
	times := timeOptions{since: "24h"}
	var interval string
	cmd := &cobra.Command{
		Use:   "get <fingerprint>",
		Short: "Show one issue with recent examples",
		Long:  "Get an issue with occurrence counts, first and last seen times, its latest error, and the representative failing span chain.",
		Example: "  evs issues get a91f32c4\n" +
			"  evs issues get a91f32c4 --since 7d --interval day\n" +
			"  evs issues get a91f32c4 -o json",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			from, until, err := resolveTimeRange(time.Now(), times)
			if err != nil {
				return err
			}
			factory, _, err := cmdutil.NewFactory(cmd, cliruntime.Overrides{}, 0)
			if err != nil {
				return err
			}
			resp, err := factory.Issues().GetIssue(cmd.Context(), connect.NewRequest(&issuesv1.GetIssueRequest{
				Fingerprint: args[0], From: timestamppb.New(from), To: timestamppb.New(until), Interval: interval,
			}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			out := map[string]any{
				"issue": makeIssueView(resp.Msg.GetIssue()), "occurrences": resp.Msg.GetOccurrences(),
				"latest_event": resp.Msg.GetLatestEvent(), "breadcrumbs": resp.Msg.GetBreadcrumbs(),
				"trend": resp.Msg.GetTrend(), "tags": resp.Msg.GetTags(), "users": resp.Msg.GetUsers(),
			}
			if handled, err := cmdutil.PrintStructured(cmd, out); handled || err != nil {
				return err
			}
			issue := resp.Msg.GetIssue()
			if issue == nil {
				return fmt.Errorf("server returned an empty issue")
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s\n", issue.GetTitle())
			fmt.Fprintf(cmd.OutOrStdout(), "Fingerprint: %s\nStatus: %s\nCategory: %s\nOccurrences: %d\nFirst seen: %s\nLast seen: %s\nUsers affected: %d\n",
				issue.GetFingerprint(), enumName(issue.GetStatus().String(), "ISSUE_STATUS_"), enumName(issue.GetCategory().String(), "ISSUE_CATEGORY_"),
				issue.GetCount(), formatTimestamp(issue.GetFirstSeen()), formatTimestamp(issue.GetLastSeen()), resp.Msg.GetUsers())
			if latest := resp.Msg.GetLatestEvent(); latest != nil {
				fmt.Fprintf(cmd.OutOrStdout(), "\nLatest error: %s\n", latest.GetMessage())
			}
			if len(resp.Msg.GetBreadcrumbs()) > 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "\nSample span chain:")
				for _, crumb := range resp.Msg.GetBreadcrumbs() {
					fmt.Fprintf(cmd.OutOrStdout(), "  %s  %s  %.1fms", crumb.GetStatusCode(), crumb.GetName(), crumb.GetDurationMs())
					if crumb.GetStatusMessage() != "" {
						fmt.Fprintf(cmd.OutOrStdout(), "  %s", crumb.GetStatusMessage())
					}
					fmt.Fprintln(cmd.OutOrStdout())
				}
			}
			return nil
		},
	}
	addTimeFlags(cmd, &times)
	cmd.Flags().StringVar(&interval, "interval", "", "trend bucket interval, such as hour or day")
	return cmd
}

func addTimeFlags(cmd *cobra.Command, options *timeOptions) {
	cmd.Flags().StringVar(&options.since, "since", options.since, "start at a relative duration such as 24h or an RFC3339 timestamp")
	cmd.Flags().StringVar(&options.from, "from", "", "start time as a relative duration or RFC3339 timestamp")
	cmd.Flags().StringVar(&options.until, "until", "", "end time as a relative duration or RFC3339 timestamp")
}

func resolveTimeRange(now time.Time, options timeOptions) (time.Time, time.Time, error) {
	startValue := options.from
	if startValue == "" {
		startValue = options.since
	}
	from, err := parseTimeValue(now, startValue)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("invalid start time: %w", err)
	}
	until := now
	if options.until != "" {
		until, err = parseTimeValue(now, options.until)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("invalid --until: %w", err)
		}
	}
	if !until.After(from) {
		return time.Time{}, time.Time{}, fmt.Errorf("end time must be after start time")
	}
	return from, until, nil
}

func parseTimeValue(now time.Time, value string) (time.Time, error) {
	if duration, err := time.ParseDuration(value); err == nil {
		if duration <= 0 {
			return time.Time{}, fmt.Errorf("duration must be greater than zero")
		}
		return now.Add(-duration), nil
	}
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("use a duration such as 24h or an RFC3339 timestamp")
	}
	return parsed, nil
}

func parseStatus(value string) (issuesv1.IssueStatus, error) {
	switch strings.ToLower(value) {
	case "":
		return issuesv1.IssueStatus_ISSUE_STATUS_UNSPECIFIED, nil
	case "unresolved":
		return issuesv1.IssueStatus_ISSUE_STATUS_UNRESOLVED, nil
	case "resolved":
		return issuesv1.IssueStatus_ISSUE_STATUS_RESOLVED, nil
	case "ignored":
		return issuesv1.IssueStatus_ISSUE_STATUS_IGNORED, nil
	case "regressed":
		return issuesv1.IssueStatus_ISSUE_STATUS_REGRESSED, nil
	default:
		return 0, fmt.Errorf("--status must be unresolved, resolved, ignored, or regressed")
	}
}

func makeIssueView(issue *issuesv1.Issue) issueView {
	if issue == nil {
		return issueView{}
	}
	return issueView{
		Fingerprint: issue.GetFingerprint(), Title: issue.GetTitle(), Category: enumName(issue.GetCategory().String(), "ISSUE_CATEGORY_"),
		Status: enumName(issue.GetStatus().String(), "ISSUE_STATUS_"), Count: issue.GetCount(),
		FirstSeen: formatTimestamp(issue.GetFirstSeen()), LastSeen: formatTimestamp(issue.GetLastSeen()), Provider: issue.GetProvider(), Model: issue.GetModel(),
	}
}

func printIssues(cmd *cobra.Command, items []issueView) error {
	if handled, err := cmdutil.PrintStructured(cmd, map[string]any{"issues": items}); handled || err != nil {
		return err
	}
	if len(items) == 0 {
		fmt.Fprintln(cmd.OutOrStdout(), "No issues found. Widen the time range or run evs traces list --status error to inspect individual failures.")
		return nil
	}
	printer, err := cmdutil.Printer(cmd)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(items))
	for _, item := range items {
		rows = append(rows, []string{shortID(item.Fingerprint), item.Status, item.Category, strconv.FormatInt(item.Count, 10), item.LastSeen, item.Title})
	}
	printer.Table([]string{"FINGERPRINT", "STATUS", "CATEGORY", "COUNT", "LAST SEEN", "ERROR"}, rows)
	return nil
}

func formatTimestamp(value *timestamppb.Timestamp) string {
	if value == nil {
		return ""
	}
	return value.AsTime().UTC().Format(time.RFC3339)
}

func enumName(value, prefix string) string {
	return strings.ToLower(strings.TrimPrefix(value, prefix))
}

func shortID(id string) string {
	if len(id) <= 12 {
		return id
	}
	return id[:12]
}

func silenceSubcommands(parent *cobra.Command) {
	for _, sub := range parent.Commands() {
		sub.SilenceUsage = true
		sub.SilenceErrors = true
		silenceSubcommands(sub)
	}
}
