// Package traces implements distributed trace inspection commands for the Everstack CLI.
package traces

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	"github.com/everstacklabs/everstack/internal/cli/recentset"
	cliruntime "github.com/everstacklabs/everstack/internal/cli/runtime"
	tracesv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/traces/v1"
	"github.com/spf13/cobra"
	"golang.org/x/term"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const tracePageSize = int32(100)
const tailDedupLimit = 10_000

type listOptions struct {
	since       string
	from        string
	until       string
	status      string
	model       string
	agent       string
	session     string
	minDuration time.Duration
	query       string
	limit       int32
}

type traceView struct {
	Time              string   `json:"time" yaml:"time"`
	TraceID           string   `json:"trace_id" yaml:"trace_id"`
	Name              string   `json:"name,omitempty" yaml:"name,omitempty"`
	Status            string   `json:"status" yaml:"status"`
	DurationMS        float64  `json:"duration_ms" yaml:"duration_ms"`
	Tokens            int64    `json:"tokens,omitempty" yaml:"tokens,omitempty"`
	Cost              *float64 `json:"cost,omitempty" yaml:"cost,omitempty"`
	CostStatus        string   `json:"cost_status" yaml:"cost_status"`
	PricedSpanCount   uint32   `json:"priced_span_count,omitempty" yaml:"priced_span_count,omitempty"`
	UnpricedSpanCount uint32   `json:"unpriced_span_count,omitempty" yaml:"unpriced_span_count,omitempty"`
}

// New creates the `evs traces` command group.
func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "traces",
		Short: "Inspect distributed traces in Everstack",
		Long:  "Traces show the spans, timing, status, token use, and cost of work executed through Everstack.",
		Example: "  evs traces list --since 1h\n" +
			"  evs traces get 4f82c9a1\n" +
			"  evs traces tail --model gpt-5",
	}
	cmd.AddCommand(newListCmd(), newGetCmd(), newTailCmd())
	silenceSubcommands(cmd)
	return cmd
}

func newListCmd() *cobra.Command {
	options := listOptions{since: "1h", limit: 100}
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List traces in a time range",
		Long: "List trace summaries and filter them by time, status, model, agent, session, duration, or text found in trace input and output. " +
			"Estimated cost is in USD. A partial amount includes only priced calls. Check Billing for wallet charges.",
		Example: "  evs traces list --since 30m --status error\n" +
			"  evs traces list --from 2026-11-12T09:00:00Z --until 2026-11-12T10:00:00Z\n" +
			"  evs traces list --agent researcher --min-duration 2s -o json",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			from, until, err := resolveTimeRange(time.Now(), options.since, options.from, options.until)
			if err != nil {
				return err
			}
			if options.limit <= 0 {
				return fmt.Errorf("--limit must be greater than zero")
			}
			factory, _, err := cmdutil.NewFactory(cmd, cliruntime.Overrides{}, 0)
			if err != nil {
				return err
			}
			items, err := listTraces(cmd.Context(), factory.Traces(), makeListRequest(options, from, until), options.limit)
			if err != nil {
				return err
			}
			return printTraceList(cmd, items)
		},
	}
	addListFlags(cmd, &options, true)
	return cmd
}

func newGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get <trace-id>",
		Short: "Show one trace and its span tree",
		Long:  "Get a trace and render its spans as a readable tree with timing and status information.",
		Example: "  evs traces get 4f82c9a1\n" +
			"  evs traces get 4f82c9a1 -o json\n" +
			"  evs --no-color traces get 4f82c9a1",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, _, err := cmdutil.NewFactory(cmd, cliruntime.Overrides{}, 0)
			if err != nil {
				return err
			}
			traceResp, err := factory.Traces().GetTrace(cmd.Context(), connect.NewRequest(&tracesv1.GetTraceRequest{TraceId: args[0]}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			treeResp, err := factory.Traces().GetTraceTree(cmd.Context(), connect.NewRequest(&tracesv1.GetTraceTreeRequest{TraceId: args[0]}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			out := map[string]any{"trace": traceResp.Msg.GetTrace(), "span_tree": treeResp.Msg.GetRoot()}
			if handled, err := cmdutil.PrintStructured(cmd, out); handled || err != nil {
				return err
			}
			trace := traceResp.Msg.GetTrace()
			if trace != nil {
				fmt.Fprintf(cmd.OutOrStdout(), "Trace %s  %s  %s  Est. cost %s\n", trace.GetTraceId(), trace.GetStatus(), formatDuration(trace.GetTotalDuration()), makeTraceView(trace).costLabel())
			}
			if treeResp.Msg.GetRoot() == nil {
				fmt.Fprintln(cmd.OutOrStdout(), "No spans were returned for this trace.")
				return nil
			}
			color := !cmdutil.NoColor(cmd) && writerIsTTY(cmd.OutOrStdout())
			printSpanTree(cmd, treeResp.Msg.GetRoot(), "", color)
			return nil
		},
	}
}

func newTailCmd() *cobra.Command {
	options := listOptions{since: "5m", limit: 100}
	cmd := &cobra.Command{
		Use:   "tail",
		Short: "Stream new and updated traces",
		Long:  "Tail streams traces from a start time and prints each trace once as it first appears until interrupted.",
		Example: "  evs traces tail\n" +
			"  evs traces tail --since 10m --status error\n" +
			"  evs traces tail --session session-123",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			from, _, err := resolveTimeRange(time.Now(), options.since, options.from, "")
			if err != nil {
				return err
			}
			factory, _, err := cmdutil.NewFactory(cmd, cliruntime.Overrides{}, 0)
			if err != nil {
				return err
			}
			req := makeListRequest(options, from, time.Time{})
			req.Limit = options.limit
			stream, err := factory.TracesStreaming().ListTraces(cmd.Context(), connect.NewRequest(req))
			if err != nil {
				return cmdutil.MapError(err)
			}
			seen := recentset.New(tailDedupLimit)
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			for stream.Receive() {
				trace := stream.Msg()
				if !matchesTailFilters(trace, options, from) {
					continue
				}
				if !seen.Add(trace.GetTraceId()) {
					continue
				}
				view := makeTraceView(trace)
				if printer.Format == "json" {
					if err := printer.LineJSON(view); err != nil {
						return err
					}
					continue
				}
				fmt.Fprintln(cmd.OutOrStdout(), formatTraceLine(view))
			}
			if err := stream.Err(); err != nil && cmd.Context().Err() == nil {
				return cmdutil.MapError(err)
			}
			return nil
		},
	}
	addListFlags(cmd, &options, false)
	return cmd
}

func matchesTailFilters(trace *tracesv1.Trace, options listOptions, from time.Time) bool {
	if trace == nil {
		return false
	}
	if trace.GetStartTime() != nil && trace.GetStartTime().AsTime().Before(from) {
		return false
	}
	if options.session != "" && trace.GetSessionId() != options.session {
		return false
	}
	if options.query != "" && !strings.Contains(trace.GetTraceInput(), options.query) && !strings.Contains(trace.GetTraceOutput(), options.query) {
		return false
	}
	if options.minDuration > 0 && trace.GetTotalDuration() < options.minDuration.Nanoseconds() {
		return false
	}
	if options.status != "" && normalizeStatus(trace.GetStatus()) != normalizeStatus(options.status) {
		return false
	}
	if options.model != "" && trace.GetRequestedModel() != options.model && trace.GetServedModel() != options.model && trace.GetLlmModel() != options.model {
		return false
	}
	if options.agent != "" && !traceMatchesAgent(trace, options.agent) {
		return false
	}
	return true
}

func traceMatchesAgent(trace *tracesv1.Trace, agent string) bool {
	for _, key := range []string{"agent", "agent.name"} {
		if trace.GetMetadata()[key] == agent || trace.GetCustomColumns()[key] == agent {
			return true
		}
	}
	return trace.GetCustomColumns()["__everstack_trace_name"] == agent
}

func addListFlags(cmd *cobra.Command, options *listOptions, includeUntil bool) {
	cmd.Flags().StringVar(&options.since, "since", options.since, "start at a relative duration such as 1h or an RFC3339 timestamp")
	cmd.Flags().StringVar(&options.from, "from", "", "start time as a relative duration or RFC3339 timestamp")
	if includeUntil {
		cmd.Flags().StringVar(&options.until, "until", "", "end time as a relative duration or RFC3339 timestamp")
	}
	cmd.Flags().StringVar(&options.status, "status", "", "trace status: success, error, OK, ERROR, or UNSET")
	cmd.Flags().StringVar(&options.model, "model", "", "filter by model")
	cmd.Flags().StringVar(&options.agent, "agent", "", "filter by agent ID or name")
	cmd.Flags().StringVar(&options.session, "session", "", "filter by session ID")
	cmd.Flags().DurationVar(&options.minDuration, "min-duration", 0, "minimum trace duration")
	cmd.Flags().StringVar(&options.query, "query", "", "substring to find in trace input or output")
	cmd.Flags().Int32Var(&options.limit, "limit", options.limit, "maximum number of traces")
}

func makeListRequest(options listOptions, from, until time.Time) *tracesv1.ListTracesRequest {
	req := &tracesv1.ListTracesRequest{
		From:   timestamppb.New(from),
		Model:  options.model,
		Limit:  min(options.limit, tracePageSize),
		Offset: 0,
	}
	if !until.IsZero() {
		req.To = timestamppb.New(until)
	}
	if options.status != "" {
		req.StatusCode = normalizeStatus(options.status)
	}
	if options.agent != "" {
		req.Filters = append(req.Filters, &tracesv1.TraceFilterClause{Scope: "any", Field: "agent", Op: "=", Value: options.agent})
	}
	if options.session != "" {
		req.SessionId = ptr(options.session)
	}
	if options.minDuration > 0 {
		ns := options.minDuration.Nanoseconds()
		req.MinDurationNs = &ns
	}
	if options.query != "" {
		req.Query = ptr(options.query)
	}
	return req
}

type traceLister interface {
	ListTraces(context.Context, *connect.Request[tracesv1.ListTracesRequest]) (*connect.ServerStreamForClient[tracesv1.Trace], error)
}

func listTraces(ctx context.Context, api traceLister, base *tracesv1.ListTracesRequest, maxItems int32) ([]traceView, error) {
	items := make([]traceView, 0, maxItems)
	err := cmdutil.Paginate(tracePageSize, func(limit, offset int32) ([]traceView, error) {
		remaining := maxItems - int32(len(items))
		if remaining <= 0 {
			return nil, nil
		}
		if limit > remaining {
			limit = remaining
		}
		req := proto.Clone(base).(*tracesv1.ListTracesRequest)
		req.Limit = limit
		req.Offset = offset
		stream, err := api.ListTraces(ctx, connect.NewRequest(req))
		if err != nil {
			return nil, err
		}
		page := make([]traceView, 0, limit)
		for stream.Receive() {
			page = append(page, makeTraceView(stream.Msg()))
		}
		if err := stream.Err(); err != nil {
			return nil, err
		}
		return page, nil
	}, func(item traceView) bool {
		items = append(items, item)
		return int32(len(items)) < maxItems
	})
	return items, err
}

func printTraceList(cmd *cobra.Command, items []traceView) error {
	if handled, err := cmdutil.PrintStructured(cmd, map[string]any{"traces": items}); handled || err != nil {
		return err
	}
	if len(items) == 0 {
		fmt.Fprintln(cmd.OutOrStdout(), "No traces found. Run an agent or send a gateway request, then try `evs traces list --since 1h`.")
		return nil
	}
	printer, err := cmdutil.Printer(cmd)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(items))
	for _, item := range items {
		rows = append(rows, []string{item.Time, shortID(item.TraceID), item.Name, item.Status, fmt.Sprintf("%.1fms", item.DurationMS), strconv.FormatInt(item.Tokens, 10), item.costLabel()})
	}
	printer.Table([]string{"TIME", "TRACE", "NAME", "STATUS", "DURATION", "TOKENS", "EST. COST"}, rows)
	return nil
}

func makeTraceView(trace *tracesv1.Trace) traceView {
	name := trace.GetRequestedModel()
	if name == "" {
		name = trace.GetServedModel()
	}
	if name == "" && len(trace.GetTraceKinds()) > 0 {
		name = strings.Join(trace.GetTraceKinds(), ",")
	}
	when := ""
	if trace.GetStartTime() != nil {
		when = trace.GetStartTime().AsTime().UTC().Format(time.RFC3339)
	}
	view := traceView{
		Time: when, TraceID: trace.GetTraceId(), Name: name, Status: trace.GetStatus(),
		DurationMS:      float64(trace.GetTotalDuration()) / float64(time.Millisecond),
		Tokens:          trace.GetTokenBreakdown().GetTotalTokens(),
		PricedSpanCount: trace.GetPricedSpanCount(), UnpricedSpanCount: trace.GetUnpricedSpanCount(),
		CostStatus: "unavailable",
	}
	// Older gateways have no coverage fields. Only a positive total is
	// evidence of a price in that case. Keep an explicit priced zero.
	cost := trace.GetTotalCost()
	switch {
	case cost < 0 || math.IsInf(cost, 0) || math.IsNaN(cost):
	case view.PricedSpanCount > 0 || cost > 0:
		view.Cost, view.CostStatus = &cost, "priced"
		if view.UnpricedSpanCount > 0 {
			view.CostStatus = "partial"
		}
	case view.UnpricedSpanCount > 0:
		view.CostStatus = "unpriced"
	}
	return view
}

func (v traceView) costLabel() string {
	if v.CostStatus == "unpriced" {
		return "Unpriced"
	}
	if v.Cost == nil {
		return "Unavailable"
	}
	cost := *v.Cost
	label := fmt.Sprintf("$%.6f", cost)
	if cost > 0 && cost < 1e-10 {
		label = "<$0.0000000001"
	} else if cost > 0 && cost < 0.001 {
		label = strings.TrimRight(fmt.Sprintf("$%.10f", cost), "0")
	}
	if v.CostStatus == "partial" {
		label += " (partial)"
	}
	return label
}

func printSpanTree(cmd *cobra.Command, node *tracesv1.SpanTreeNode, prefix string, color bool) {
	span := node.GetSpan()
	childPrefix := prefix
	if span.GetSpanId() != "" {
		status := span.GetStatusCode()
		line := fmt.Sprintf("%s%s  %s  %s", prefix, span.GetSpanName(), formatDuration(span.GetDuration()), status)
		if span.GetStatusMessage() != "" {
			line += "  " + span.GetStatusMessage()
		}
		if color && strings.EqualFold(status, "error") {
			line = "\x1b[31m" + line + "\x1b[0m"
		}
		fmt.Fprintln(cmd.OutOrStdout(), line)
		childPrefix += "  "
	}
	children := append([]*tracesv1.SpanTreeNode(nil), node.GetChildren()...)
	sort.SliceStable(children, func(i, j int) bool {
		return children[i].GetSpan().GetTimestamp().AsTime().Before(children[j].GetSpan().GetTimestamp().AsTime())
	})
	for _, child := range children {
		printSpanTree(cmd, child, childPrefix, color)
	}
}

func resolveTimeRange(now time.Time, since, from, until string) (time.Time, time.Time, error) {
	if from != "" && since != "" && since != "1h" && since != "5m" {
		return time.Time{}, time.Time{}, fmt.Errorf("--since and --from cannot be used together")
	}
	startValue := from
	if startValue == "" {
		startValue = since
	}
	start, err := parseTimeValue(now, startValue)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("invalid start time: %w", err)
	}
	end := now
	if until != "" {
		end, err = parseTimeValue(now, until)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("invalid --until: %w", err)
		}
	}
	if !end.After(start) {
		return time.Time{}, time.Time{}, fmt.Errorf("end time must be after start time")
	}
	return start, end, nil
}

func parseTimeValue(now time.Time, value string) (time.Time, error) {
	if value == "" {
		return time.Time{}, fmt.Errorf("a time value is required")
	}
	if duration, err := time.ParseDuration(value); err == nil {
		if duration <= 0 {
			return time.Time{}, fmt.Errorf("duration must be greater than zero")
		}
		return now.Add(-duration), nil
	}
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("use a duration such as 1h or an RFC3339 timestamp")
	}
	return parsed, nil
}

func normalizeStatus(status string) string {
	switch strings.ToLower(status) {
	case "success", "ok":
		return "OK"
	case "error":
		return "ERROR"
	case "unset":
		return "UNSET"
	default:
		return strings.ToUpper(status)
	}
}

func formatTraceLine(item traceView) string {
	return fmt.Sprintf("%s  %-8s  %-7s  %8.1fms  %s  Est. cost %s", item.Time, shortID(item.TraceID), item.Status, item.DurationMS, item.Name, item.costLabel())
}

func formatDuration(nanoseconds int64) string { return time.Duration(nanoseconds).String() }

func shortID(id string) string {
	if len(id) <= 12 {
		return id
	}
	return id[:12]
}

func writerIsTTY(writer any) bool {
	type fdWriter interface{ Fd() uintptr }
	file, ok := writer.(fdWriter)
	return ok && term.IsTerminal(int(file.Fd()))
}

func ptr[T any](value T) *T { return &value }

func silenceSubcommands(parent *cobra.Command) {
	for _, sub := range parent.Commands() {
		sub.SilenceUsage = true
		sub.SilenceErrors = true
		silenceSubcommands(sub)
	}
}
