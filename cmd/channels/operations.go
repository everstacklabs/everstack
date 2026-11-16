package channels

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	channelsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/channels/v1"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type channelStatusView struct {
	ChannelID        string `json:"channel_id" yaml:"channel_id"`
	Status           string `json:"status" yaml:"status"`
	Error            string `json:"error,omitempty" yaml:"error,omitempty"`
	ConnectedSince   string `json:"connected_since,omitempty" yaml:"connected_since,omitempty"`
	MessagesReceived int64  `json:"messages_received" yaml:"messages_received"`
	MessagesSent     int64  `json:"messages_sent" yaml:"messages_sent"`
	ActiveSessions   int32  `json:"active_sessions" yaml:"active_sessions"`
}

type channelSessionView struct {
	ID                 string `json:"id" yaml:"id"`
	ChannelID          string `json:"channel_id" yaml:"channel_id"`
	PlatformChannelRef string `json:"platform_channel_ref" yaml:"platform_channel_ref"`
	PlatformUserID     string `json:"platform_user_id" yaml:"platform_user_id"`
	PlatformUserName   string `json:"platform_user_name,omitempty" yaml:"platform_user_name,omitempty"`
	PlatformThreadRef  string `json:"platform_thread_ref,omitempty" yaml:"platform_thread_ref,omitempty"`
	AgentSessionID     string `json:"agent_session_id" yaml:"agent_session_id"`
	CreatedAt          string `json:"created_at,omitempty" yaml:"created_at,omitempty"`
	LastMessageAt      string `json:"last_message_at,omitempty" yaml:"last_message_at,omitempty"`
}

func newUpdateCmd() *cobra.Command {
	var name, agentID, sessionMode, credentialsPath, responseFormat, instanceAffinity string
	var platformConfig []string
	var enabled bool
	var maxMessages, maxSessions, maxResponse, idleTTL, coalesce int32
	var maxTokens int64
	cmd := &cobra.Command{
		Use:   "update <channel>",
		Short: "Update a messaging channel",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !anyChannelUpdateFlagChanged(cmd) {
				return fmt.Errorf("provide at least one field flag")
			}
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			item, err := resolveChannel(cmd, factory, session.TenantID, args[0])
			if err != nil {
				return err
			}
			req := &channelsv1.UpdateChannelRequest{Id: item.GetId(), TenantId: session.TenantID}
			if cmd.Flags().Changed("name") {
				req.Name = &name
			}
			if cmd.Flags().Changed("agent-id") {
				req.AgentId = &agentID
			}
			if cmd.Flags().Changed("enabled") {
				req.Enabled = &enabled
			}
			if cmd.Flags().Changed("session-mode") {
				mode, err := parseSessionMode(sessionMode)
				if err != nil {
					return err
				}
				req.SessionMode = &mode
			}
			var credentials map[string]any
			if cmd.Flags().Changed("credentials-file") {
				credentials, err = readSecretObject(cmd, credentialsPath)
				if err != nil {
					return err
				}
				if len(credentials) == 0 {
					return fmt.Errorf("credentials file must contain a non-empty JSON or YAML object")
				}
				req.Credentials, err = structpb.NewStruct(credentials)
				if err != nil {
					return fmt.Errorf("invalid credentials: %w", err)
				}
			}
			if cmd.Flags().Changed("setting") {
				parsedSettings, err := parsePlatformSettings(platformConfig)
				if err != nil {
					return err
				}
				settings := make(map[string]any, len(platformConfig))
				if current := item.GetPlatformConfig(); current != nil {
					for key, value := range current.AsMap() {
						settings[key] = value
					}
				}
				for key, value := range parsedSettings {
					if current, exists := settings[key]; exists && current != nil && value != nil && platformSettingType(current) != platformSettingType(value) {
						return fmt.Errorf("platform setting %q is a %s; provide a typed %s value", key, platformSettingType(current), platformSettingType(current))
					}
					settings[key] = value
				}
				req.PlatformConfig, err = structpb.NewStruct(settings)
				if err != nil {
					return fmt.Errorf("invalid platform config: %w", err)
				}
			}
			if cmd.Flags().Changed("max-messages-per-minute") {
				req.MaxMessagesPerMinute = &maxMessages
			}
			if cmd.Flags().Changed("max-sessions-per-user") {
				req.MaxSessionsPerUser = &maxSessions
			}
			if cmd.Flags().Changed("response-format") {
				req.ResponseFormat = &responseFormat
			}
			if cmd.Flags().Changed("max-response-length") {
				req.MaxResponseLength = &maxResponse
			}
			if cmd.Flags().Changed("max-tokens-per-day") {
				req.MaxTokensPerDay = &maxTokens
			}
			if cmd.Flags().Changed("idle-session-ttl") {
				req.IdleSessionTtlSeconds = &idleTTL
			}
			if cmd.Flags().Changed("coalesce-window") {
				req.CoalesceWindowMs = &coalesce
			}
			if cmd.Flags().Changed("instance-affinity") {
				req.InstanceAffinity = &instanceAffinity
			}
			resp, err := factory.Channels().UpdateChannel(cmd.Context(), connect.NewRequest(req))
			if err != nil {
				return redactError(err, credentials)
			}
			out := view(resp.Msg.GetChannel())
			if handled, err := cmdutil.PrintStructured(cmd, out); handled || err != nil {
				return err
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			printer.Table([]string{"NAME", "ID", "TYPE", "AGENT", "ENABLED", "SESSION"}, [][]string{{out.Name, out.ID, out.Platform, out.AgentID, strconv.FormatBool(out.Enabled), out.SessionMode}})
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "channel name")
	cmd.Flags().StringVar(&agentID, "agent-id", "", "agent ID to receive messages")
	cmd.Flags().BoolVar(&enabled, "enabled", true, "enable the channel")
	cmd.Flags().StringVar(&sessionMode, "session-mode", "", "session mode: shared, per-user, or thread")
	cmd.Flags().StringVar(&credentialsPath, "credentials-file", "", "read channel credentials from a JSON or YAML file")
	cmd.Flags().StringArrayVar(&platformConfig, "setting", nil, "platform setting as key=value (repeatable; values accept YAML scalars and flow lists)")
	cmd.Flags().Int32Var(&maxMessages, "max-messages-per-minute", 0, "per-channel message rate limit")
	cmd.Flags().Int32Var(&maxSessions, "max-sessions-per-user", 0, "maximum sessions per user")
	cmd.Flags().StringVar(&responseFormat, "response-format", "", "response format: auto, plain, or rich")
	cmd.Flags().Int32Var(&maxResponse, "max-response-length", 0, "maximum response length")
	cmd.Flags().Int64Var(&maxTokens, "max-tokens-per-day", 0, "daily channel token limit")
	cmd.Flags().Int32Var(&idleTTL, "idle-session-ttl", 0, "idle session lifetime in seconds")
	cmd.Flags().Int32Var(&coalesce, "coalesce-window", 0, "message coalescing window in milliseconds")
	cmd.Flags().StringVar(&instanceAffinity, "instance-affinity", "", "gateway instance affinity")
	return cmd
}

func newStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "List channel connector statuses",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			resp, err := factory.Channels().ListChannelStatuses(cmd.Context(), connect.NewRequest(&channelsv1.ListChannelStatusesRequest{TenantId: session.TenantID}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			items := make([]channelStatusView, 0, len(resp.Msg.GetStatuses()))
			for _, status := range resp.Msg.GetStatuses() {
				items = append(items, channelStatusView{ChannelID: status.GetChannelId(), Status: channelStatusName(status.GetStatus()), Error: status.GetErrorMessage(), ConnectedSince: channelTimestamp(status.GetConnectedSince()), MessagesReceived: status.GetMessagesReceived(), MessagesSent: status.GetMessagesSent(), ActiveSessions: status.GetActiveSessions()})
			}
			if handled, err := cmdutil.PrintStructured(cmd, map[string]any{"statuses": items}); handled || err != nil {
				return err
			}
			if len(items) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No channel connector statuses found.")
				return nil
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(items))
			for _, item := range items {
				rows = append(rows, []string{item.ChannelID, item.Status, strconv.FormatInt(item.MessagesReceived, 10), strconv.FormatInt(item.MessagesSent, 10), strconv.Itoa(int(item.ActiveSessions)), item.Error})
			}
			printer.Table([]string{"CHANNEL ID", "STATUS", "RECEIVED", "SENT", "SESSIONS", "ERROR"}, rows)
			return nil
		},
	}
}

func newSessionsCmd() *cobra.Command {
	var limit int32
	cmd := &cobra.Command{
		Use:   "sessions <channel>",
		Short: "List sessions for a channel",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if limit <= 0 {
				return fmt.Errorf("--limit must be greater than zero")
			}
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			channel, err := resolveChannel(cmd, factory, session.TenantID, args[0])
			if err != nil {
				return err
			}
			resp, err := factory.Channels().ListChannelSessions(cmd.Context(), connect.NewRequest(&channelsv1.ListChannelSessionsRequest{ChannelId: channel.GetId(), TenantId: session.TenantID, Limit: limit}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			items := make([]channelSessionView, 0, len(resp.Msg.GetSessions()))
			for _, item := range resp.Msg.GetSessions() {
				items = append(items, channelSessionView{ID: item.GetId(), ChannelID: item.GetChannelConfigId(), PlatformChannelRef: item.GetPlatformChannelRef(), PlatformUserID: item.GetPlatformUserId(), PlatformUserName: item.GetPlatformUserName(), PlatformThreadRef: item.GetPlatformThreadRef(), AgentSessionID: item.GetAgentSessionId(), CreatedAt: channelTimestamp(item.GetCreatedAt()), LastMessageAt: channelTimestamp(item.GetLastMessageAt())})
			}
			if handled, err := cmdutil.PrintStructured(cmd, map[string]any{"sessions": items}); handled || err != nil {
				return err
			}
			if len(items) == 0 {
				fmt.Fprintf(cmd.OutOrStdout(), "No sessions found for channel %q.\n", channel.GetName())
				return nil
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(items))
			for _, item := range items {
				rows = append(rows, []string{item.ID, item.PlatformChannelRef, item.PlatformUserName, item.AgentSessionID, item.LastMessageAt})
			}
			printer.Table([]string{"ID", "PLATFORM CHANNEL", "USER", "AGENT SESSION", "LAST MESSAGE"}, rows)
			return nil
		},
	}
	cmd.Flags().Int32Var(&limit, "limit", 100, "maximum number of channel sessions")
	return cmd
}

func anyChannelUpdateFlagChanged(cmd *cobra.Command) bool {
	for _, name := range []string{"name", "agent-id", "enabled", "session-mode", "credentials-file", "setting", "max-messages-per-minute", "max-sessions-per-user", "response-format", "max-response-length", "max-tokens-per-day", "idle-session-ttl", "coalesce-window", "instance-affinity"} {
		if cmd.Flags().Changed(name) {
			return true
		}
	}
	return false
}

func channelStatusName(value channelsv1.ChannelStatus) string {
	return strings.ToLower(strings.TrimPrefix(value.String(), "CHANNEL_STATUS_"))
}

func channelTimestamp(value *timestamppb.Timestamp) string {
	if value == nil {
		return ""
	}
	return value.AsTime().UTC().Format(time.RFC3339)
}
