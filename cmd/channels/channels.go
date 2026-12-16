// Package channels implements messaging channel commands for the Everstack CLI.
package channels

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/client"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	cliruntime "github.com/everstacklabs/everstack/internal/cli/runtime"
	channelsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/channels/v1"
	"github.com/spf13/cobra"
	"golang.org/x/term"
	"google.golang.org/protobuf/types/known/structpb"
	"gopkg.in/yaml.v3"
)

const pageSize = int32(100)

type channelView struct {
	ID                    string         `json:"id" yaml:"id"`
	Name                  string         `json:"name" yaml:"name"`
	Platform              string         `json:"platform" yaml:"platform"`
	AgentID               string         `json:"agent_id,omitempty" yaml:"agent_id,omitempty"`
	Enabled               bool           `json:"enabled" yaml:"enabled"`
	SessionMode           string         `json:"session_mode" yaml:"session_mode"`
	PlatformConfig        map[string]any `json:"platform_config,omitempty" yaml:"platform_config,omitempty"`
	MaxMessagesPerMinute  int32          `json:"max_messages_per_minute,omitempty" yaml:"max_messages_per_minute,omitempty"`
	MaxSessionsPerUser    int32          `json:"max_sessions_per_user,omitempty" yaml:"max_sessions_per_user,omitempty"`
	ResponseFormat        string         `json:"response_format,omitempty" yaml:"response_format,omitempty"`
	MaxResponseLength     int32          `json:"max_response_length,omitempty" yaml:"max_response_length,omitempty"`
	MaxTokensPerDay       int64          `json:"max_tokens_per_day,omitempty" yaml:"max_tokens_per_day,omitempty"`
	IdleSessionTTLSeconds int32          `json:"idle_session_ttl_seconds,omitempty" yaml:"idle_session_ttl_seconds,omitempty"`
	CoalesceWindowMS      int32          `json:"coalesce_window_ms,omitempty" yaml:"coalesce_window_ms,omitempty"`
	InstanceAffinity      string         `json:"instance_affinity,omitempty" yaml:"instance_affinity,omitempty"`
}

type createDefinition struct {
	Name                  string         `json:"name" yaml:"name"`
	Platform              string         `json:"platform" yaml:"platform"`
	AgentID               string         `json:"agent_id" yaml:"agent_id"`
	SessionMode           string         `json:"session_mode" yaml:"session_mode"`
	Credentials           map[string]any `json:"credentials" yaml:"credentials"`
	PlatformConfig        map[string]any `json:"platform_config" yaml:"platform_config"`
	MaxMessagesPerMinute  int32          `json:"max_messages_per_minute" yaml:"max_messages_per_minute"`
	MaxSessionsPerUser    int32          `json:"max_sessions_per_user" yaml:"max_sessions_per_user"`
	ResponseFormat        string         `json:"response_format" yaml:"response_format"`
	MaxResponseLength     int32          `json:"max_response_length" yaml:"max_response_length"`
	MaxTokensPerDay       int64          `json:"max_tokens_per_day" yaml:"max_tokens_per_day"`
	IdleSessionTTLSeconds int32          `json:"idle_session_ttl_seconds" yaml:"idle_session_ttl_seconds"`
	CoalesceWindowMS      int32          `json:"coalesce_window_ms" yaml:"coalesce_window_ms"`
	InstanceAffinity      string         `json:"instance_affinity" yaml:"instance_affinity"`
}

type testResult struct {
	ChannelID string `json:"channel_id" yaml:"channel_id"`
	Success   bool   `json:"success" yaml:"success"`
	Message   string `json:"message" yaml:"message"`
}

// New creates the `evs channels` command group.
func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "channels",
		Short:   "Manage messaging channels for Everstack agents",
		Long:    "A channel connects a messaging platform such as Slack, Discord, or Telegram to an Everstack agent.",
		Example: "  evs channels list\n  evs channels get support-slack\n  evs channels create slack --name support-slack --agent-id agent-123",
	}
	cmd.AddCommand(newListCmd(), newGetCmd(), newCreateCmd(), newUpdateCmd(), newDeleteCmd(), newTestCmd(), newStatusCmd(), newSessionsCmd())
	for _, sub := range cmd.Commands() {
		sub.SilenceUsage = true
		sub.SilenceErrors = true
	}
	return cmd
}

func newListCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Short:   "List configured messaging channels",
		Long:    "A channel listing shows the messaging bindings configured for this Everstack organization.",
		Example: "  evs channels list\n  evs channels list -o json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			items, err := listChannels(cmd, factory, session.TenantID)
			if err != nil {
				return err
			}
			views := make([]channelView, 0, len(items))
			for _, item := range items {
				views = append(views, view(item))
			}
			if handled, err := cmdutil.PrintStructured(cmd, map[string]any{"channels": views}); handled || err != nil {
				return err
			}
			if len(views) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No channels configured. Create one with `evs channels create <type> --name <name>`.")
				return nil
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(views))
			for _, item := range views {
				rows = append(rows, []string{item.Name, item.ID, item.Platform, item.AgentID, fmt.Sprint(item.Enabled)})
			}
			printer.Table([]string{"NAME", "ID", "TYPE", "AGENT", "ENABLED"}, rows)
			return nil
		},
	}
}

func newGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "get <name|id>",
		Short:   "Show a messaging channel",
		Long:    "A channel detail describes one Everstack messaging binding without exposing its credentials.",
		Example: "  evs channels get support-slack\n  evs channels get channel-123 -o yaml",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			item, err := resolveChannel(cmd, factory, session.TenantID, args[0])
			if err != nil {
				return err
			}
			out := view(item)
			if handled, err := cmdutil.PrintStructured(cmd, out); handled || err != nil {
				return err
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			printer.Table([]string{"NAME", "ID", "TYPE", "AGENT", "ENABLED", "SESSION"}, [][]string{{out.Name, out.ID, out.Platform, out.AgentID, fmt.Sprint(out.Enabled), out.SessionMode}})
			return nil
		},
	}
}

func newCreateCmd() *cobra.Command {
	var definitionPath, name, agentID, sessionMode, credentialsPath, responseFormat, instanceAffinity string
	var platformConfig []string
	var maxMessages, maxSessions, maxResponse, idleTTL, coalesce int32
	var maxTokens int64
	cmd := &cobra.Command{
		Use:     "create <type>",
		Short:   "Create a messaging channel",
		Long:    "A channel definition binds an Everstack agent to a messaging platform using write-only credentials.",
		Example: "  printf '%s\\n' '{\"bot_token\":\"...\"}' | evs channels create slack --name support --agent-id agent-123\n  evs channels create discord -f channel.yaml\n  evs channels create telegram --name updates --credentials-file credentials.json",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			definition := createDefinition{Platform: args[0], Name: name, AgentID: agentID, SessionMode: sessionMode, ResponseFormat: responseFormat, InstanceAffinity: instanceAffinity, MaxMessagesPerMinute: maxMessages, MaxSessionsPerUser: maxSessions, MaxResponseLength: maxResponse, MaxTokensPerDay: maxTokens, IdleSessionTTLSeconds: idleTTL, CoalesceWindowMS: coalesce}
			if definitionPath != "" {
				if err := readYAMLFile(definitionPath, &definition); err != nil {
					return err
				}
				if definition.Platform == "" {
					definition.Platform = args[0]
				}
			} else {
				settings, err := parsePlatformSettings(platformConfig)
				if err != nil {
					return err
				}
				for key, value := range settings {
					if definition.PlatformConfig == nil {
						definition.PlatformConfig = map[string]any{}
					}
					definition.PlatformConfig[key] = value
				}
				credentials, err := readSecretObject(cmd, credentialsPath)
				if err != nil {
					return err
				}
				definition.Credentials = credentials
			}
			if definition.Name == "" {
				return errors.New("--name is required unless -f supplies it")
			}
			platform, err := parsePlatform(definition.Platform)
			if err != nil {
				return err
			}
			mode, err := parseSessionMode(definition.SessionMode)
			if err != nil {
				return err
			}
			creds, err := structpb.NewStruct(definition.Credentials)
			if err != nil {
				return fmt.Errorf("invalid credentials: %w", err)
			}
			config, err := structpb.NewStruct(definition.PlatformConfig)
			if err != nil {
				return fmt.Errorf("invalid platform config: %w", err)
			}
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			req := &channelsv1.CreateChannelRequest{TenantId: session.TenantID, Platform: platform, Name: definition.Name, SessionMode: mode, Credentials: creds, PlatformConfig: config, MaxMessagesPerMinute: definition.MaxMessagesPerMinute, MaxSessionsPerUser: definition.MaxSessionsPerUser, ResponseFormat: definition.ResponseFormat, MaxResponseLength: definition.MaxResponseLength, MaxTokensPerDay: definition.MaxTokensPerDay, IdleSessionTtlSeconds: definition.IdleSessionTTLSeconds, CoalesceWindowMs: definition.CoalesceWindowMS, InstanceAffinity: definition.InstanceAffinity}
			if definition.AgentID != "" {
				req.AgentId = &definition.AgentID
			}
			resp, err := factory.Channels().CreateChannel(cmd.Context(), connect.NewRequest(req))
			if err != nil {
				return redactError(err, definition.Credentials)
			}
			out := view(resp.Msg.GetChannel())
			if handled, err := cmdutil.PrintStructured(cmd, out); handled || err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Created channel %q (%s).\n", out.Name, out.ID)
			cmdutil.Next(cmd, "channels", "get", out.ID)
			return nil
		},
	}
	cmd.Flags().StringVarP(&definitionPath, "file", "f", "", "full channel definition file in YAML")
	cmd.Flags().StringVar(&name, "name", "", "channel name")
	cmd.Flags().StringVar(&agentID, "agent-id", "", "agent ID to receive messages")
	cmd.Flags().StringVar(&sessionMode, "session-mode", "thread", "session mode: shared, per-user, or thread")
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

func newDeleteCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "delete <name|id>",
		Short:   "Delete a messaging channel",
		Long:    "Deleting a channel removes the Everstack binding and stops its connector.",
		Example: "  evs channels delete support-slack\n  evs --yes channels delete channel-123",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			item, err := resolveChannel(cmd, factory, session.TenantID, args[0])
			if err != nil {
				return err
			}
			if !cmdutil.Confirm(cmd, fmt.Sprintf("Delete channel %q (%s) and stop its connector?", item.GetName(), item.GetId())) {
				return errors.New("channel deletion cancelled")
			}
			_, err = factory.Channels().DeleteChannel(cmd.Context(), connect.NewRequest(&channelsv1.DeleteChannelRequest{Id: item.GetId(), TenantId: session.TenantID}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			out := map[string]any{"deleted": item.GetId(), "name": item.GetName()}
			if handled, err := cmdutil.PrintStructured(cmd, out); handled || err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Deleted channel %q (%s).\n", item.GetName(), item.GetId())
			return nil
		},
	}
}

func newTestCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "test <name|id>",
		Short:   "Test a channel connector",
		Long:    "A channel test checks the current connector status without sending a real platform message.",
		Example: "  evs channels test support-slack\n  evs channels test channel-123 -o json",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			item, err := resolveChannel(cmd, factory, session.TenantID, args[0])
			if err != nil {
				return err
			}
			out, err := Test(cmd, factory, session.TenantID, item.GetId())
			if err != nil {
				return err
			}
			if handled, err := cmdutil.PrintStructured(cmd, out); handled || err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Channel %q test: %s.\n", item.GetName(), out.Message)
			return nil
		},
	}
}

// Test calls the server's channel connectivity test RPC.
func Test(cmd *cobra.Command, factory *client.Factory, tenantID, channelID string) (testResult, error) {
	resp, err := factory.Channels().TestChannel(cmd.Context(), connect.NewRequest(&channelsv1.TestChannelRequest{Id: channelID, TenantId: tenantID}))
	if err != nil {
		return testResult{}, cmdutil.MapError(err)
	}
	return testResult{ChannelID: channelID, Success: resp.Msg.GetSuccess(), Message: resp.Msg.GetMessage()}, nil
}

// Resolve returns the channel matching a name or ID.
func Resolve(cmd *cobra.Command, factory *client.Factory, tenantID, ref string) (*channelsv1.ChannelConfig, error) {
	return resolveChannel(cmd, factory, tenantID, ref)
}

// List returns every channel visible to the current tenant.
func List(cmd *cobra.Command, factory *client.Factory, tenantID string) ([]*channelsv1.ChannelConfig, error) {
	return listChannels(cmd, factory, tenantID)
}

func listChannels(cmd *cobra.Command, factory *client.Factory, tenantID string) ([]*channelsv1.ChannelConfig, error) {
	items := make([]*channelsv1.ChannelConfig, 0)
	err := cmdutil.Paginate(pageSize, func(limit, offset int32) ([]*channelsv1.ChannelConfig, error) {
		resp, err := factory.Channels().ListChannels(cmd.Context(), connect.NewRequest(&channelsv1.ListChannelsRequest{TenantId: tenantID, Limit: limit, Offset: offset}))
		if err != nil {
			return nil, err
		}
		return resp.Msg.GetChannels(), nil
	}, func(item *channelsv1.ChannelConfig) bool { items = append(items, item); return true })
	return items, err
}

func resolveChannel(cmd *cobra.Command, factory *client.Factory, tenantID, ref string) (*channelsv1.ChannelConfig, error) {
	items, err := listChannels(cmd, factory, tenantID)
	if err != nil {
		return nil, cmdutil.MapError(err)
	}
	nameMatches := make([]*channelsv1.ChannelConfig, 0, 1)
	for _, item := range items {
		if item.GetId() == ref {
			return item, nil
		}
		if item.GetName() == ref {
			nameMatches = append(nameMatches, item)
		}
	}
	if len(nameMatches) == 1 {
		return nameMatches[0], nil
	}
	if len(nameMatches) == 0 {
		return nil, fmt.Errorf("channel %q was not found", ref)
	}
	sort.Slice(nameMatches, func(i, j int) bool { return nameMatches[i].GetId() < nameMatches[j].GetId() })
	candidates := make([]string, 0, len(nameMatches))
	for _, item := range nameMatches {
		candidates = append(candidates, fmt.Sprintf("%s (%s)", item.GetName(), item.GetId()))
	}
	return nil, fmt.Errorf("channel name %q is ambiguous; candidates: %s", ref, strings.Join(candidates, ", "))
}

func view(item *channelsv1.ChannelConfig) channelView {
	if item == nil {
		return channelView{}
	}
	platformConfig := map[string]any(nil)
	if item.GetPlatformConfig() != nil {
		platformConfig = item.GetPlatformConfig().AsMap()
	}
	return channelView{ID: item.GetId(), Name: item.GetName(), Platform: platformName(item.GetPlatform()), AgentID: item.GetAgentId(), Enabled: item.GetEnabled(), SessionMode: sessionModeName(item.GetSessionMode()), PlatformConfig: platformConfig, MaxMessagesPerMinute: item.GetMaxMessagesPerMinute(), MaxSessionsPerUser: item.GetMaxSessionsPerUser(), ResponseFormat: item.GetResponseFormat(), MaxResponseLength: item.GetMaxResponseLength(), MaxTokensPerDay: item.GetMaxTokensPerDay(), IdleSessionTTLSeconds: item.GetIdleSessionTtlSeconds(), CoalesceWindowMS: item.GetCoalesceWindowMs(), InstanceAffinity: item.GetInstanceAffinity()}
}

func parsePlatform(value string) (channelsv1.Platform, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "slack":
		return channelsv1.Platform_PLATFORM_SLACK, nil
	case "discord":
		return channelsv1.Platform_PLATFORM_DISCORD, nil
	case "telegram":
		return channelsv1.Platform_PLATFORM_TELEGRAM, nil
	default:
		return 0, fmt.Errorf("unsupported channel type %q; use slack, discord, or telegram", value)
	}
}

func platformName(value channelsv1.Platform) string {
	return strings.ToLower(strings.TrimPrefix(value.String(), "PLATFORM_"))
}

func parseSessionMode(value string) (channelsv1.SessionMode, error) {
	switch strings.ReplaceAll(strings.ToLower(strings.TrimSpace(value)), "-", "_") {
	case "", "thread":
		return channelsv1.SessionMode_SESSION_MODE_THREAD, nil
	case "shared":
		return channelsv1.SessionMode_SESSION_MODE_SHARED, nil
	case "per_user":
		return channelsv1.SessionMode_SESSION_MODE_PER_USER, nil
	default:
		return 0, fmt.Errorf("unsupported session mode %q; use shared, per-user, or thread", value)
	}
}

func sessionModeName(value channelsv1.SessionMode) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimPrefix(value.String(), "SESSION_MODE_")), "_", "-")
}

func readYAMLFile(path string, target any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	if err := yaml.Unmarshal(data, target); err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	return nil
}

func readSecretObject(cmd *cobra.Command, path string) (map[string]any, error) {
	var data []byte
	var err error
	if path != "" {
		data, err = os.ReadFile(path)
	} else if file, ok := cmd.InOrStdin().(*os.File); ok && term.IsTerminal(int(file.Fd())) {
		fmt.Fprint(cmd.ErrOrStderr(), "Channel credentials as JSON: ")
		data, err = term.ReadPassword(int(file.Fd()))
		fmt.Fprintln(cmd.ErrOrStderr())
	} else {
		data, err = io.ReadAll(io.LimitReader(cmd.InOrStdin(), 64*1024+1))
	}
	if err != nil {
		return nil, fmt.Errorf("read channel credentials: %w", err)
	}
	if len(data) > 64*1024 {
		return nil, errors.New("channel credentials are too large")
	}
	if strings.TrimSpace(string(data)) == "" {
		return map[string]any{}, nil
	}
	var value map[string]any
	if json.Unmarshal(data, &value) != nil {
		if err := yaml.Unmarshal(data, &value); err != nil {
			return nil, errors.New("channel credentials must be JSON or YAML")
		}
	}
	return value, nil
}

func parsePlatformSettings(items []string) (map[string]any, error) {
	settings := make(map[string]any, len(items))
	for _, item := range items {
		key, raw, ok := strings.Cut(item, "=")
		key = strings.TrimSpace(key)
		if !ok || key == "" {
			return nil, fmt.Errorf("platform setting %q must use key=value", item)
		}
		value, err := parsePlatformSettingValue(raw)
		if err != nil {
			return nil, fmt.Errorf("parse platform setting %q: %w", key, err)
		}
		settings[key] = value
	}
	return settings, nil
}

func parsePlatformSettingValue(raw string) (any, error) {
	trimmed := strings.TrimSpace(raw)
	lower := strings.ToLower(trimmed)
	_, numberErr := strconv.ParseFloat(trimmed, 64)
	typed := numberErr == nil || lower == "true" || lower == "false" || lower == "null" || lower == "~" ||
		strings.HasPrefix(trimmed, "[") || strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, `"`) || strings.HasPrefix(trimmed, "'")
	if !typed {
		return raw, nil
	}
	var value any
	if err := yaml.Unmarshal([]byte(trimmed), &value); err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var normalized any
	if err := json.Unmarshal(encoded, &normalized); err != nil {
		return nil, err
	}
	return normalized, nil
}

func platformSettingType(value any) string {
	switch value.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case bool:
		return "boolean"
	case float64:
		return "number"
	case []any:
		return "list"
	case map[string]any:
		return "object"
	default:
		return fmt.Sprintf("%T", value)
	}
}

func redactError(err error, values map[string]any) error {
	message := cmdutil.MapError(err).Error()
	for _, value := range values {
		if text, ok := value.(string); ok && text != "" {
			message = strings.ReplaceAll(message, text, "[REDACTED]")
		}
	}
	return errors.New(message)
}

func newFactory(cmd *cobra.Command) (*client.Factory, cliruntime.Session, error) {
	return cmdutil.NewFactory(cmd, cliruntime.Overrides{}, 0)
}
