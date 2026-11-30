// Package logs implements gateway log commands for the Everstack CLI.
package logs

import (
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	"github.com/everstacklabs/everstack/internal/cli/recentset"
	cliruntime "github.com/everstacklabs/everstack/internal/cli/runtime"
	logsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/logs/v1"
	"github.com/spf13/cobra"
)

type logView struct {
	Time    string `json:"time" yaml:"time"`
	Level   string `json:"level" yaml:"level"`
	Source  string `json:"source" yaml:"source"`
	Message string `json:"message" yaml:"message"`
	ID      string `json:"id" yaml:"id"`
}

const followDedupLimit = 10_000

// New creates the `evs logs` command.
func New() *cobra.Command {
	var (
		since  string
		limit  int32
		follow bool
	)
	cmd := &cobra.Command{
		Use:   "logs",
		Short: "Read gateway request logs from Everstack",
		Long:  "Logs show one line per gateway request with its time, severity, source, and event message.",
		Example: "  evs logs --since 30m\n" +
			"  evs logs --limit 200 -o json\n" +
			"  evs logs --follow --since 5m",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if limit <= 0 {
				return fmt.Errorf("--limit must be greater than zero")
			}
			from, err := parseTimeValue(time.Now(), since)
			if err != nil {
				return fmt.Errorf("invalid --since: %w", err)
			}
			factory, _, err := cmdutil.NewFactory(cmd, cliruntime.Overrides{}, 0)
			if err != nil {
				return err
			}
			req := &logsv1.ListLogsRequest{From: from.UTC().Format(time.RFC3339), PageSize: limit}
			if !follow {
				req.To = time.Now().UTC().Format(time.RFC3339)
			}
			api := factory.Logs()
			if follow {
				api = factory.LogsStreaming()
			}
			stream, err := api.ListLogs(cmd.Context(), connect.NewRequest(req))
			if err != nil {
				return cmdutil.MapError(err)
			}
			seen := recentset.New(followDedupLimit)
			items := make([]logView, 0, limit)
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			for stream.Receive() {
				for _, entry := range stream.Msg().GetLogs() {
					key := entry.GetCorrelationId()
					if key == "" {
						key = entry.GetTraceId() + "\x00" + entry.GetFirstTimestamp()
					}
					if !seen.Add(key) {
						continue
					}
					view := makeLogView(entry)
					if follow {
						if printer.Format == "json" {
							if err := printer.LineJSON(view); err != nil {
								return err
							}
						} else {
							fmt.Fprintln(cmd.OutOrStdout(), formatLogLine(view))
						}
					} else {
						items = append(items, view)
						if int32(len(items)) >= limit {
							break
						}
					}
				}
				if !follow && int32(len(items)) >= limit {
					break
				}
			}
			if err := stream.Err(); err != nil && cmd.Context().Err() == nil {
				return cmdutil.MapError(err)
			}
			if follow {
				return nil
			}
			return printLogs(cmd, items)
		},
	}
	cmd.Flags().StringVar(&since, "since", "1h", "start at a relative duration such as 1h or an RFC3339 timestamp")
	cmd.Flags().Int32Var(&limit, "limit", 100, "maximum number of log entries")
	cmd.Flags().BoolVar(&follow, "follow", false, "keep streaming new log entries until interrupted")
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	return cmd
}

func makeLogView(entry *logsv1.RequestLog) logView {
	when := entry.GetFirstTimestamp()
	if entry.GetTimestamp() != nil {
		when = entry.GetTimestamp().AsTime().UTC().Format(time.RFC3339)
	}
	source := entry.GetCommandType()
	if source == "" {
		source = entry.GetProvider()
	}
	message := entry.GetLogEvent()
	if message == "" {
		message = entry.GetStatus()
	}
	return logView{Time: when, Level: entry.GetSeverity(), Source: source, Message: oneLine(message), ID: entry.GetCorrelationId()}
}

func printLogs(cmd *cobra.Command, items []logView) error {
	if handled, err := cmdutil.PrintStructured(cmd, map[string]any{"logs": items}); handled || err != nil {
		return err
	}
	if len(items) == 0 {
		fmt.Fprintln(cmd.OutOrStdout(), "No logs found. Send a gateway request, then try `evs logs --since 1h`.")
		return nil
	}
	for _, item := range items {
		fmt.Fprintln(cmd.OutOrStdout(), formatLogLine(item))
	}
	return nil
}

func formatLogLine(item logView) string {
	return fmt.Sprintf("%s  %-7s  %-18s  %s", item.Time, strings.ToUpper(item.Level), item.Source, item.Message)
}

func oneLine(value string) string {
	return strings.Join(strings.Fields(value), " ")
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
		return time.Time{}, fmt.Errorf("use a duration such as 1h or an RFC3339 timestamp")
	}
	return parsed, nil
}
