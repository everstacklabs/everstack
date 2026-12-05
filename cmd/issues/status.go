package issues

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	cliruntime "github.com/everstacklabs/everstack/internal/cli/runtime"
	issuesv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/issues/v1"
	"github.com/spf13/cobra"
)

func newStatusCmd(action string, status issuesv1.IssueStatus) *cobra.Command {
	return &cobra.Command{
		Use:   action + " <fingerprint>",
		Short: statusShort(action),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, _, err := cmdutil.NewFactory(cmd, cliruntime.Overrides{}, 0)
			if err != nil {
				return err
			}
			fingerprint, err := resolveIssueFingerprint(cmd.Context(), factory.Issues(), args[0])
			if err != nil {
				return err
			}
			resp, err := factory.Issues().UpdateIssueStatus(cmd.Context(), connect.NewRequest(&issuesv1.UpdateIssueStatusRequest{
				Fingerprint: fingerprint,
				Status:      status,
			}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			item := makeIssueView(resp.Msg.GetIssue())
			if handled, err := cmdutil.PrintStructured(cmd, item); handled || err != nil {
				return err
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			printer.Table([]string{"FINGERPRINT", "STATUS", "ERROR"}, [][]string{{item.Fingerprint, item.Status, item.Title}})
			return nil
		},
	}
}

type issueStatusClient interface {
	ListIssues(context.Context, *connect.Request[issuesv1.ListIssuesRequest]) (*connect.Response[issuesv1.ListIssuesResponse], error)
}

func resolveIssueFingerprint(ctx context.Context, client issueStatusClient, reference string) (string, error) {
	reference = strings.TrimSpace(reference)
	if reference == "" {
		return "", fmt.Errorf("issue fingerprint is required")
	}
	var exact string
	matches := make(map[string]struct{})
	offset := int32(0)
	for {
		resp, err := client.ListIssues(ctx, connect.NewRequest(&issuesv1.ListIssuesRequest{Limit: issuePageSize, Offset: offset}))
		if err != nil {
			return "", cmdutil.MapError(err)
		}
		page := resp.Msg.GetIssues()
		for _, issue := range page {
			fingerprint := issue.GetFingerprint()
			if fingerprint == reference {
				exact = fingerprint
			}
			if strings.HasPrefix(fingerprint, reference) {
				matches[fingerprint] = struct{}{}
			}
		}
		offset += int32(len(page))
		if len(page) == 0 || len(page) < int(issuePageSize) || resp.Msg.GetTotal() > 0 && offset >= resp.Msg.GetTotal() {
			break
		}
	}
	if exact != "" {
		return exact, nil
	}
	candidates := make([]string, 0, len(matches))
	for fingerprint := range matches {
		candidates = append(candidates, fingerprint)
	}
	sort.Strings(candidates)
	switch len(candidates) {
	case 0:
		return "", fmt.Errorf("issue fingerprint %q was not found", reference)
	case 1:
		return candidates[0], nil
	default:
		return "", fmt.Errorf("issue fingerprint %q is ambiguous; candidates: %s", reference, strings.Join(candidates, ", "))
	}
}

func statusShort(action string) string {
	switch action {
	case "resolve":
		return "Mark an issue as resolved"
	case "ignore":
		return "Mark an issue as ignored"
	default:
		return "Reopen an issue"
	}
}
