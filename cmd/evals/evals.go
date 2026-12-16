// Package evals implements evaluation run commands for the Everstack CLI.
package evals

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/client"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	"github.com/everstacklabs/everstack/internal/cli/datasetresolve"
	cliruntime "github.com/everstacklabs/everstack/internal/cli/runtime"
	agentsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	datasetsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/datasets/v1"
	"github.com/spf13/cobra"
)

const evalPageSize = int32(100)

var waitPollInterval = 2 * time.Second
var waitRetryBase = 250 * time.Millisecond

type evalView struct {
	ID             string         `json:"id" yaml:"id"`
	Name           string         `json:"name" yaml:"name"`
	DatasetID      string         `json:"dataset_id" yaml:"dataset_id"`
	Status         string         `json:"status" yaml:"status"`
	TargetType     string         `json:"target_type" yaml:"target_type"`
	TargetID       string         `json:"target_id,omitempty" yaml:"target_id,omitempty"`
	ScorerIDs      []string       `json:"scorer_ids,omitempty" yaml:"scorer_ids,omitempty"`
	TotalItems     int32          `json:"total_items" yaml:"total_items"`
	CompletedItems int32          `json:"completed_items" yaml:"completed_items"`
	FailedItems    int32          `json:"failed_items" yaml:"failed_items"`
	ScoreSummary   map[string]any `json:"score_summary,omitempty" yaml:"score_summary,omitempty"`
	CreatedAt      string         `json:"created_at,omitempty" yaml:"created_at,omitempty"`
}

// New creates the evs evals command group.
func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "evals",
		Short: "Run and inspect evaluations in Everstack",
		Long:  "Evaluations execute every row in a dataset against an agent or model and aggregate configured scorer results.",
		Example: "  evs evals run support-cases --model gpt-5\n" +
			"  evs evals list --status completed\n" +
			"  evs evals get eval-123",
	}
	cmd.AddCommand(newRunCmd(), newListCmd(), newGetCmd())
	silenceSubcommands(cmd)
	return cmd
}

func newRunCmd() *cobra.Command {
	var (
		agent       string
		model       string
		scorers     []string
		name        string
		description string
		wait        bool
		waitTimeout time.Duration
	)
	cmd := &cobra.Command{
		Use:   "run <dataset>",
		Short: "Start an evaluation run",
		Long:  "Run a dataset against exactly one Everstack agent or model using optional scorer configuration IDs.",
		Example: "  evs evals run support-cases --model gpt-5\n" +
			"  evs evals run support-cases --agent support-bot --scorer scorer-123 --wait\n" +
			"  evs evals run dataset-123 --model claude-sonnet-5 --name nightly",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if (agent == "") == (model == "") {
				return fmt.Errorf("exactly one of --agent or --model is required")
			}
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			dataset, err := resolveDataset(cmd.Context(), factory, session.TenantID, args[0])
			if err != nil {
				return err
			}
			targetType, targetID := "model", model
			if agent != "" {
				targetType = "agent"
				targetID, err = resolveAgent(cmd.Context(), factory, session.TenantID, agent)
				if err != nil {
					return err
				}
			}
			if name == "" {
				name = "cli-" + dataset.GetName() + "-" + time.Now().UTC().Format("20060102-150405")
			}
			resp, err := factory.Evals().CreateEvalRun(cmd.Context(), connect.NewRequest(&datasetsv1.CreateEvalRunRequest{
				TenantId: session.TenantID, DatasetId: dataset.GetId(), Name: name, Description: optional(description),
				EvalTargetType: targetType, EvalTargetId: optional(targetID), ScorerConfigIds: scorers,
			}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			run := resp.Msg.GetEvalRun()
			if run == nil || run.GetId() == "" {
				return fmt.Errorf("server returned an empty evaluation run")
			}
			fmt.Fprintf(cmd.ErrOrStderr(), "Run ID: %s\n", run.GetId())
			if !wait {
				if handled, err := cmdutil.PrintStructured(cmd, makeEvalView(run)); handled || err != nil {
					return err
				}
				fmt.Fprintln(cmd.OutOrStdout(), run.GetId())
				cmdutil.Next(cmd, "evals", "get", run.GetId())
				return nil
			}
			if waitTimeout <= 0 {
				return fmt.Errorf("--timeout must be greater than zero")
			}
			waitContext, cancel := context.WithTimeout(cmd.Context(), waitTimeout)
			defer cancel()
			progress := cmdutil.StartProgress(cmd, "Waiting for evaluation results")
			completed, summary, err := waitForRun(waitContext, factory, session.TenantID, run.GetId(), progress)
			progress.Stop()
			if err != nil {
				cmdutil.Next(cmd, "evals", "get", run.GetId())
				return fmt.Errorf("evaluation run %s: %w", run.GetId(), err)
			}
			out := makeEvalView(completed)
			if summary != nil {
				out.ScoreSummary = summary
			}
			if handled, err := cmdutil.PrintStructured(cmd, out); handled || err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Evaluation %s finished with status %s.\n", out.ID, out.Status)
			printScoreSummary(cmd, out.ScoreSummary)
			return nil
		},
	}
	cmd.Flags().StringVar(&agent, "agent", "", "agent name or ID")
	cmd.Flags().StringVar(&model, "model", "", "model ID")
	cmd.Flags().StringSliceVar(&scorers, "scorer", nil, "scorer configuration ID; repeat for more scorers")
	cmd.Flags().StringVar(&name, "name", "", "evaluation run name")
	cmd.Flags().StringVar(&description, "description", "", "evaluation run description")
	cmd.Flags().BoolVar(&wait, "wait", false, "wait for the run to finish and print its score summary")
	cmd.Flags().DurationVar(&waitTimeout, "timeout", 30*time.Minute, "maximum time to wait for the run")
	return cmd
}

func newListCmd() *cobra.Command {
	var (
		dataset string
		status  string
		limit   int32
	)
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List evaluation runs",
		Long:  "List evaluation runs with optional dataset and run-status filters.",
		Example: "  evs evals list\n" +
			"  evs evals list --dataset support-cases --status completed\n" +
			"  evs evals list --limit 50 -o json",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if limit <= 0 {
				return fmt.Errorf("--limit must be greater than zero")
			}
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			var datasetID *string
			if dataset != "" {
				resolved, err := resolveDataset(cmd.Context(), factory, session.TenantID, dataset)
				if err != nil {
					return err
				}
				id := resolved.GetId()
				datasetID = &id
			}
			items := make([]evalView, 0, limit)
			err = cmdutil.Paginate(evalPageSize, func(pageLimit, offset int32) ([]*datasetsv1.EvalRun, error) {
				remaining := limit - int32(len(items))
				if remaining <= 0 {
					return nil, nil
				}
				if pageLimit > remaining {
					pageLimit = remaining
				}
				req := &datasetsv1.ListEvalRunsRequest{TenantId: session.TenantID, DatasetId: datasetID, Limit: &pageLimit, Offset: &offset}
				if status != "" {
					req.Status = &status
				}
				resp, err := factory.Evals().ListEvalRuns(cmd.Context(), connect.NewRequest(req))
				if err != nil {
					return nil, err
				}
				return resp.Msg.GetEvalRuns(), nil
			}, func(run *datasetsv1.EvalRun) bool {
				items = append(items, makeEvalView(run))
				return int32(len(items)) < limit
			})
			if err != nil {
				return err
			}
			return printEvals(cmd, items)
		},
	}
	cmd.Flags().StringVar(&dataset, "dataset", "", "filter by dataset name or ID")
	cmd.Flags().StringVar(&status, "status", "", "filter by run status")
	cmd.Flags().Int32Var(&limit, "limit", 100, "maximum number of runs")
	return cmd
}

func newGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get <run-id>",
		Short: "Show an evaluation run",
		Long:  "Get one evaluation run with progress counts and its current score summary.",
		Example: "  evs evals get eval-123\n" +
			"  evs evals get eval-123 -o json\n" +
			"  evs evals get eval-123 -o yaml",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			resp, err := factory.Evals().GetEvalRun(cmd.Context(), connect.NewRequest(&datasetsv1.GetEvalRunRequest{TenantId: session.TenantID, Id: args[0]}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			return printEval(cmd, makeEvalView(resp.Msg.GetEvalRun()))
		},
	}
}

func waitForRun(ctx context.Context, factory *client.Factory, tenantID, id string, progress *cmdutil.Progress) (*datasetsv1.EvalRun, map[string]any, error) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	retries := 0
	for {
		select {
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case <-timer.C:
			resp, err := factory.Evals().GetEvalRun(ctx, connect.NewRequest(&datasetsv1.GetEvalRunRequest{TenantId: tenantID, Id: id}))
			if err != nil {
				if transientWaitError(err) && retries < 5 {
					delay := waitRetryBase << retries
					retries++
					timer.Reset(delay)
					continue
				}
				return nil, nil, cmdutil.MapError(err)
			}
			retries = 0
			run := resp.Msg.GetEvalRun()
			if run == nil {
				return nil, nil, fmt.Errorf("server returned an empty evaluation run")
			}
			if run.GetStatus() == "pending" {
				progress.Update("Evaluation pending")
			} else if run.GetStatus() == "running" {
				progress.Update(fmt.Sprintf("Evaluating (%d of %d completed, %d failed)", run.GetCompletedItems(), run.GetTotalItems(), run.GetFailedItems()))
			}
			if terminalStatus(run.GetStatus()) {
				progress.Update("Loading evaluation results")
				summaryResp, err := getRunSummaryWithRetry(ctx, factory, tenantID, id)
				if err != nil {
					return nil, nil, err
				}
				summary := map[string]any(nil)
				if summaryResp.Msg.GetScoreBreakdown() != nil {
					summary = summaryResp.Msg.GetScoreBreakdown().AsMap()
				} else if run.GetScoreSummary() != nil {
					summary = run.GetScoreSummary().AsMap()
				}
				return run, summary, nil
			}
			timer.Reset(waitPollInterval)
		}
	}
}

func getRunSummaryWithRetry(ctx context.Context, factory *client.Factory, tenantID, id string) (*connect.Response[datasetsv1.GetEvalRunSummaryResponse], error) {
	for retry := 0; ; retry++ {
		resp, err := factory.Evals().GetEvalRunSummary(ctx, connect.NewRequest(&datasetsv1.GetEvalRunSummaryRequest{TenantId: tenantID, Id: id}))
		if err == nil {
			return resp, nil
		}
		if !transientWaitError(err) || retry >= 5 {
			return nil, cmdutil.MapError(err)
		}
		timer := time.NewTimer(waitRetryBase << retry)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

func transientWaitError(err error) bool {
	code := connect.CodeOf(err)
	if code == connect.CodeUnavailable || code == connect.CodeDeadlineExceeded {
		return true
	}
	var networkError net.Error
	return errors.As(err, &networkError)
}

func terminalStatus(status string) bool {
	switch strings.ToLower(status) {
	case "completed", "failed", "cancelled":
		return true
	default:
		return false
	}
}

func newFactory(cmd *cobra.Command) (*client.Factory, cliruntime.Session, error) {
	return cmdutil.NewFactory(cmd, cliruntime.Overrides{}, 0)
}

func resolveDataset(ctx context.Context, factory *client.Factory, tenantID, identifier string) (*datasetsv1.Dataset, error) {
	return datasetresolve.Resolve(ctx, factory, tenantID, identifier)
}

func resolveAgent(ctx context.Context, factory *client.Factory, tenantID, identifier string) (string, error) {
	var match string
	err := cmdutil.Paginate(evalPageSize, func(limit, offset int32) ([]*agentsv1.AgentDefinition, error) {
		resp, err := factory.Agents().ListAgents(ctx, connect.NewRequest(&agentsv1.ListAgentsRequest{TenantId: tenantID, Limit: &limit, Offset: &offset}))
		if err != nil {
			return nil, err
		}
		return resp.Msg.GetAgents(), nil
	}, func(agent *agentsv1.AgentDefinition) bool {
		if agent.GetId() == identifier || agent.GetName() == identifier {
			match = agent.GetId()
			return false
		}
		return true
	})
	if err != nil {
		return "", err
	}
	if match == "" {
		return "", fmt.Errorf("agent %q was not found", identifier)
	}
	return match, nil
}

func makeEvalView(run *datasetsv1.EvalRun) evalView {
	if run == nil {
		return evalView{}
	}
	summary := map[string]any(nil)
	if run.GetScoreSummary() != nil {
		summary = run.GetScoreSummary().AsMap()
	}
	created := ""
	if run.GetCreatedAt() != nil {
		created = run.GetCreatedAt().AsTime().UTC().Format(time.RFC3339)
	}
	return evalView{
		ID: run.GetId(), Name: run.GetName(), DatasetID: run.GetDatasetId(), Status: run.GetStatus(),
		TargetType: run.GetEvalTargetType(), TargetID: run.GetEvalTargetId(), ScorerIDs: run.GetScorerConfigIds(),
		TotalItems: run.GetTotalItems(), CompletedItems: run.GetCompletedItems(), FailedItems: run.GetFailedItems(),
		ScoreSummary: summary, CreatedAt: created,
	}
}

func printEvals(cmd *cobra.Command, items []evalView) error {
	if handled, err := cmdutil.PrintStructured(cmd, map[string]any{"evals": items}); handled || err != nil {
		return err
	}
	if len(items) == 0 {
		fmt.Fprintln(cmd.OutOrStdout(), "No evaluation runs found. Start one with evs evals run <dataset> --model <id>.")
		return nil
	}
	printer, err := cmdutil.Printer(cmd)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(items))
	for _, item := range items {
		progress := strconv.Itoa(int(item.CompletedItems)) + "/" + strconv.Itoa(int(item.TotalItems))
		rows = append(rows, []string{item.ID, item.Name, item.Status, item.DatasetID, item.TargetType, item.TargetID, progress})
	}
	printer.Table([]string{"ID", "NAME", "STATUS", "DATASET", "TARGET TYPE", "TARGET", "PROGRESS"}, rows)
	return nil
}

func printEval(cmd *cobra.Command, item evalView) error {
	if handled, err := cmdutil.PrintStructured(cmd, item); handled || err != nil {
		return err
	}
	if err := printEvals(cmd, []evalView{item}); err != nil {
		return err
	}
	printScoreSummary(cmd, item.ScoreSummary)
	return nil
}

func printScoreSummary(cmd *cobra.Command, summary map[string]any) {
	if len(summary) == 0 {
		return
	}
	fmt.Fprintln(cmd.OutOrStdout(), "Scores:")
	names := make([]string, 0, len(summary))
	for name := range summary {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		fmt.Fprintf(cmd.OutOrStdout(), "  %s: %v\n", name, summary[name])
	}
}

func optional[T comparable](value T) *T {
	var zero T
	if value == zero {
		return nil
	}
	return &value
}

func silenceSubcommands(parent *cobra.Command) {
	for _, sub := range parent.Commands() {
		sub.SilenceUsage = true
		sub.SilenceErrors = true
		silenceSubcommands(sub)
	}
}
