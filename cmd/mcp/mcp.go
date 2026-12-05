// Package mcp implements MCP server and tool commands for the Everstack CLI.
package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/client"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	cliruntime "github.com/everstacklabs/everstack/internal/cli/runtime"
	"github.com/everstacklabs/everstack/internal/cli/secretmask"
	mcpv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/mcp/v1"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type serverView struct {
	ID              string            `json:"id" yaml:"id"`
	TenantID        string            `json:"tenant_id,omitempty" yaml:"tenant_id,omitempty"`
	Name            string            `json:"name" yaml:"name"`
	URL             string            `json:"url,omitempty" yaml:"url,omitempty"`
	Transport       string            `json:"transport" yaml:"transport"`
	AuthType        string            `json:"auth_type" yaml:"auth_type"`
	AuthConfig      map[string]any    `json:"auth_config,omitempty" yaml:"auth_config,omitempty"`
	Headers         map[string]string `json:"headers,omitempty" yaml:"headers,omitempty"`
	Command         string            `json:"command,omitempty" yaml:"command,omitempty"`
	Args            []string          `json:"args,omitempty" yaml:"args,omitempty"`
	Environment     map[string]string `json:"environment,omitempty" yaml:"environment,omitempty"`
	WorkingDir      string            `json:"working_dir,omitempty" yaml:"working_dir,omitempty"`
	ToolFilterType  string            `json:"tool_filter_type,omitempty" yaml:"tool_filter_type,omitempty"`
	FilteredTools   []string          `json:"filtered_tools,omitempty" yaml:"filtered_tools,omitempty"`
	Enabled         bool              `json:"enabled" yaml:"enabled"`
	Health          string            `json:"health" yaml:"health"`
	HealthLastCheck string            `json:"health_last_check,omitempty" yaml:"health_last_check,omitempty"`
	ToolCount       int32             `json:"tool_count" yaml:"tool_count"`
	CreatedAt       string            `json:"created_at,omitempty" yaml:"created_at,omitempty"`
	UpdatedAt       string            `json:"updated_at,omitempty" yaml:"updated_at,omitempty"`
}

type toolView struct {
	ID           string         `json:"id" yaml:"id"`
	ServerID     string         `json:"server_id" yaml:"server_id"`
	Name         string         `json:"name" yaml:"name"`
	Description  string         `json:"description,omitempty" yaml:"description,omitempty"`
	InputSchema  map[string]any `json:"input_schema,omitempty" yaml:"input_schema,omitempty"`
	Annotations  map[string]any `json:"annotations,omitempty" yaml:"annotations,omitempty"`
	DiscoveredAt string         `json:"discovered_at,omitempty" yaml:"discovered_at,omitempty"`
	LastSeenAt   string         `json:"last_seen_at,omitempty" yaml:"last_seen_at,omitempty"`
}

type callView struct {
	ID        string         `json:"id" yaml:"id"`
	ServerID  string         `json:"server_id" yaml:"server_id"`
	Tool      string         `json:"tool" yaml:"tool"`
	Status    string         `json:"status" yaml:"status"`
	Arguments map[string]any `json:"arguments,omitempty" yaml:"arguments,omitempty"`
	Output    string         `json:"output,omitempty" yaml:"output,omitempty"`
	Error     string         `json:"error,omitempty" yaml:"error,omitempty"`
	LatencyMS int64          `json:"latency_ms" yaml:"latency_ms"`
	CreatedAt string         `json:"created_at,omitempty" yaml:"created_at,omitempty"`
}

// New creates the `evs mcp` command group.
func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Manage MCP servers and tools in Everstack",
		Long:  "MCP servers connect Everstack to external tools through the Model Context Protocol.",
		Example: "  " + strings.TrimSpace(`
  evs mcp list
  evs mcp add docs --transport streamable-http --url https://mcp.example.com
  evs mcp tools docs`),
	}
	cmd.AddCommand(newListCmd(), newGetCmd(), newAddCmd(), newUpdateCmd(), newRemoveCmd(), newToolsCmd(), newFederatedToolsCmd(), newHealthCmd(), newCallCmd())
	quiet(cmd)
	return cmd
}

func newListCmd() *cobra.Command {
	var enabledOnly bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List MCP servers",
		Long:  "List the MCP servers registered with Everstack.",
		Example: "  " + strings.TrimSpace(`
  evs mcp list
  evs mcp list --enabled-only
  evs mcp list -o json`),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			resp, err := factory.MCP().ListMcpServers(cmd.Context(), connect.NewRequest(&mcpv1.ListMcpServersRequest{EnabledOnly: enabledOnly}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			items := make([]serverView, 0, len(resp.Msg.GetServers()))
			for _, item := range resp.Msg.GetServers() {
				items = append(items, makeServerView(item))
			}
			if handled, printErr := cmdutil.PrintStructured(cmd, map[string]any{"servers": items}); handled || printErr != nil {
				return printErr
			}
			if len(items) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No MCP servers yet. Add one with `evs mcp add <name> ...`.")
				return nil
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(items))
			for _, item := range items {
				rows = append(rows, []string{item.ID, item.Name, item.Transport, item.Health, fmt.Sprint(item.ToolCount), item.UpdatedAt})
			}
			printer.Table([]string{"ID", "NAME", "TRANSPORT", "HEALTH", "TOOLS", "UPDATED"}, rows)
			return nil
		},
	}
	cmd.Flags().BoolVar(&enabledOnly, "enabled-only", false, "show only enabled servers")
	return cmd
}

func newGetCmd() *cobra.Command {
	var showSecrets bool
	cmd := &cobra.Command{
		Use:   "get <name|id>",
		Short: "Get an MCP server",
		Long:  "Get one Everstack MCP server by name or ID with credential fields masked.",
		Example: "  " + strings.TrimSpace(`
  evs mcp get docs
  evs mcp get mcp_123
  evs mcp get docs -o yaml`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if showSecrets {
				fmt.Fprintln(cmd.ErrOrStderr(), "Warning: --show-secrets prints raw credentials and sensitive configuration values.")
			}
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			item, err := resolveServer(cmd.Context(), factory, args[0])
			if err != nil {
				return err
			}
			return printServer(cmd, makeServerViewWithSecrets(item, showSecrets))
		},
	}
	cmd.Flags().BoolVar(&showSecrets, "show-secrets", false, "show raw credential values after printing a warning")
	return cmd
}

func newAddCmd() *cobra.Command {
	var nameURL, transportName, authName, credentialsFile, headersFile, command, workingDir, envFile string
	var args []string
	var enabled bool
	cmd := &cobra.Command{
		Use:   "add <name>",
		Short: "Add an MCP server",
		Long:  "Register an MCP server with Everstack and discover its tools.",
		Example: "  " + strings.TrimSpace(`
  evs mcp add docs --transport streamable-http --url https://mcp.example.com
  evs mcp add private --transport sse --url https://mcp.example.com/sse --auth bearer --credentials-file auth.json
  evs mcp add local --transport stdio --command npx --arg @modelcontextprotocol/server-filesystem`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, positional []string) error {
			transport, err := parseTransport(transportName)
			if err != nil {
				return err
			}
			authType, err := parseAuthType(authName)
			if err != nil {
				return err
			}
			if transport == mcpv1.McpTransportType_MCP_TRANSPORT_TYPE_STDIO {
				if command == "" {
					return fmt.Errorf("--command is required for stdio transport")
				}
			} else if nameURL == "" {
				return fmt.Errorf("--url is required for HTTP transports")
			}
			if authType != mcpv1.McpAuthType_MCP_AUTH_TYPE_NONE && credentialsFile == "" {
				return fmt.Errorf("--credentials-file is required when --auth is not none")
			}
			if stdinCount(credentialsFile, headersFile, envFile) > 1 {
				return fmt.Errorf("only one credentials, headers, or environment file may be read from stdin")
			}
			authConfig, err := readStructFile(cmd, credentialsFile, "credentials")
			if err != nil {
				return err
			}
			headers, err := readStringMapFile(cmd, headersFile, "headers")
			if err != nil {
				return err
			}
			environment, err := readStringMapFile(cmd, envFile, "environment")
			if err != nil {
				return err
			}
			req := &mcpv1.RegisterMcpServerRequest{
				Name: positional[0], Url: nameURL, TransportType: transport, AuthType: authType,
				AuthConfig: authConfig, Headers: headers, Enabled: enabled,
			}
			if transport == mcpv1.McpTransportType_MCP_TRANSPORT_TYPE_STDIO {
				req.StdioConfig = &mcpv1.McpStdioConfig{Command: command, Args: args, Env: environment, WorkingDir: workingDir}
			}
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			resp, err := factory.MCP().RegisterMcpServer(cmd.Context(), connect.NewRequest(req))
			if err != nil {
				return redactError(err, authConfig, headers, environment)
			}
			result := map[string]any{"server": makeServerView(resp.Msg.GetServer()), "tools": makeToolViews(resp.Msg.GetTools())}
			if handled, printErr := cmdutil.PrintStructured(cmd, result); handled || printErr != nil {
				return printErr
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Added MCP server %q (%s) with %d tool(s).\n", resp.Msg.GetServer().GetName(), resp.Msg.GetServer().GetId(), len(resp.Msg.GetTools()))
			return nil
		},
	}
	cmd.Flags().StringVar(&nameURL, "url", "", "server URL for SSE or streamable HTTP")
	cmd.Flags().StringVar(&transportName, "transport", "", "transport: sse, streamable-http, or stdio")
	cmd.Flags().StringVar(&authName, "auth", "none", "authentication type: none, api-key, bearer, or oauth2")
	cmd.Flags().StringVar(&credentialsFile, "credentials-file", "", "JSON credentials file, or - for stdin")
	cmd.Flags().StringVar(&headersFile, "headers-file", "", "JSON headers file, or - for stdin")
	cmd.Flags().StringVar(&command, "command", "", "stdio command")
	cmd.Flags().StringSliceVar(&args, "arg", nil, "stdio command argument (repeatable)")
	cmd.Flags().StringVar(&workingDir, "working-dir", "", "stdio working directory")
	cmd.Flags().StringVar(&envFile, "env-file", "", "JSON stdio environment file, or - for stdin")
	cmd.Flags().BoolVar(&enabled, "enabled", true, "enable the server after registration")
	_ = cmd.MarkFlagRequired("transport")
	return cmd
}

func newRemoveCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "remove <name|id>",
		Aliases: []string{"delete"},
		Short:   "Remove an MCP server",
		Long:    "Remove an MCP server and its discovered tools from Everstack.",
		Example: "  " + strings.TrimSpace(`
  evs mcp remove docs
  evs mcp remove mcp_123 --yes
  evs mcp delete docs --yes`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			item, err := resolveServer(cmd.Context(), factory, args[0])
			if err != nil {
				return err
			}
			if !cmdutil.Confirm(cmd, fmt.Sprintf("Remove MCP server %q (%s) and its discovered tools?", item.GetName(), item.GetId())) {
				return fmt.Errorf("MCP server removal cancelled")
			}
			_, err = factory.MCP().DeleteMcpServer(cmd.Context(), connect.NewRequest(&mcpv1.DeleteMcpServerRequest{Id: item.GetId()}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			result := map[string]any{"id": item.GetId(), "name": item.GetName(), "removed": true}
			if handled, printErr := cmdutil.PrintStructured(cmd, result); handled || printErr != nil {
				return printErr
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Removed MCP server %q (%s).\n", item.GetName(), item.GetId())
			return nil
		},
	}
}

func newToolsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "tools <server>",
		Short: "List tools from an MCP server",
		Long:  "Discover and list the tools exposed by one registered MCP server.",
		Example: "  " + strings.TrimSpace(`
  evs mcp tools docs
  evs mcp tools mcp_123
  evs mcp tools docs -o json`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			server, err := resolveServer(cmd.Context(), factory, args[0])
			if err != nil {
				return err
			}
			resp, err := factory.MCP().DiscoverTools(cmd.Context(), connect.NewRequest(&mcpv1.DiscoverToolsRequest{ServerId: server.GetId()}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			items := makeToolViews(resp.Msg.GetTools())
			if handled, printErr := cmdutil.PrintStructured(cmd, map[string]any{"server": server.GetName(), "tools": items}); handled || printErr != nil {
				return printErr
			}
			if len(items) == 0 {
				fmt.Fprintf(cmd.OutOrStdout(), "MCP server %q exposes no tools. Check it with `evs mcp get %s`.\n", server.GetName(), server.GetName())
				return nil
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(items))
			for _, item := range items {
				rows = append(rows, []string{item.Name, item.Description})
			}
			printer.Table([]string{"NAME", "DESCRIPTION"}, rows)
			return nil
		},
	}
}

func newCallCmd() *cobra.Command {
	var data string
	cmd := &cobra.Command{
		Use:   "call <server> <tool>",
		Short: "Call an MCP tool",
		Long:  "Call one tool on a registered MCP server and print its result.",
		Example: "  " + strings.TrimSpace(`
  evs mcp call docs search -d '{"query":"authentication"}'
  evs mcp call docs search -d @input.json
  cat input.json | evs mcp call docs search -d @-`),
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			server, err := resolveServer(cmd.Context(), factory, args[0])
			if err != nil {
				return err
			}
			arguments, err := parseData(cmd, data)
			if err != nil {
				return err
			}
			resp, err := factory.MCP().CallTool(cmd.Context(), connect.NewRequest(&mcpv1.CallToolRequest{ServerId: server.GetId(), ToolName: args[1], Arguments: arguments}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			result := makeCallView(resp.Msg.GetResult())
			if handled, printErr := cmdutil.PrintStructured(cmd, result); handled || printErr != nil {
				return printErr
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			printer.Table([]string{"FIELD", "VALUE"}, [][]string{{"Status", result.Status}, {"Output", result.Output}, {"Error", result.Error}, {"Latency (ms)", fmt.Sprint(result.LatencyMS)}})
			return nil
		},
	}
	cmd.Flags().StringVarP(&data, "data", "d", "{}", "tool arguments as JSON, @file, or @- for stdin")
	return cmd
}

func newFactory(cmd *cobra.Command) (*client.Factory, error) {
	factory, _, err := cmdutil.NewFactory(cmd, cliruntime.Overrides{}, 0)
	return factory, err
}

func resolveServer(ctx context.Context, factory *client.Factory, value string) (*mcpv1.McpServer, error) {
	resp, err := factory.MCP().ListMcpServers(ctx, connect.NewRequest(&mcpv1.ListMcpServersRequest{}))
	if err != nil {
		return nil, cmdutil.MapError(err)
	}
	var named *mcpv1.McpServer
	for _, item := range resp.Msg.GetServers() {
		if item.GetId() == value {
			return getServer(ctx, factory, item.GetId())
		}
		if item.GetName() == value {
			if named != nil {
				return nil, fmt.Errorf("more than one MCP server is named %q; use an ID", value)
			}
			named = item
		}
	}
	if named != nil {
		return getServer(ctx, factory, named.GetId())
	}
	return nil, fmt.Errorf("MCP server %q not found", value)
}

func getServer(ctx context.Context, factory *client.Factory, id string) (*mcpv1.McpServer, error) {
	resp, err := factory.MCP().GetMcpServer(ctx, connect.NewRequest(&mcpv1.GetMcpServerRequest{Id: id}))
	if err != nil {
		return nil, cmdutil.MapError(err)
	}
	if resp.Msg.GetServer() == nil {
		return nil, fmt.Errorf("MCP server %q not found", id)
	}
	return resp.Msg.GetServer(), nil
}

func printServer(cmd *cobra.Command, item serverView) error {
	if handled, err := cmdutil.PrintStructured(cmd, item); handled || err != nil {
		return err
	}
	printer, err := cmdutil.Printer(cmd)
	if err != nil {
		return err
	}
	rows := [][]string{
		{"ID", item.ID}, {"Name", item.Name}, {"URL", item.URL}, {"Transport", item.Transport}, {"Authentication", item.AuthType},
		{"Enabled", fmt.Sprint(item.Enabled)}, {"Health", item.Health}, {"Tools", fmt.Sprint(item.ToolCount)}, {"Updated", item.UpdatedAt},
	}
	if len(item.AuthConfig) > 0 {
		rows = append(rows, []string{"Auth config", fmt.Sprint(item.AuthConfig)})
	}
	if len(item.Headers) > 0 {
		rows = append(rows, []string{"Headers", fmt.Sprint(item.Headers)})
	}
	if len(item.Args) > 0 {
		rows = append(rows, []string{"Arguments", strings.Join(item.Args, " ")})
	}
	if len(item.Environment) > 0 {
		rows = append(rows, []string{"Environment", fmt.Sprint(item.Environment)})
	}
	printer.Table([]string{"FIELD", "VALUE"}, rows)
	return nil
}

func makeServerView(item *mcpv1.McpServer) serverView {
	return makeServerViewWithSecrets(item, false)
}

func makeServerViewWithSecrets(item *mcpv1.McpServer, showSecrets bool) serverView {
	if item == nil {
		return serverView{}
	}
	view := serverView{
		ID: item.GetId(), TenantID: item.GetTenantId(), Name: item.GetName(), URL: secretmask.URL(item.GetUrl()), Transport: transportLabel(item.GetTransportType()), AuthType: authLabel(item.GetAuthType()),
		Headers: secretmask.StringMap(item.GetHeaders()), Enabled: item.GetEnabled(), Health: healthLabel(item.GetHealthStatus()), HealthLastCheck: timestamp(item.GetHealthLastCheck()),
		ToolCount: item.GetToolCount(), CreatedAt: timestamp(item.GetCreatedAt()), UpdatedAt: timestamp(item.GetUpdatedAt()),
	}
	if item.GetAuthConfig() != nil {
		view.AuthConfig = redactAll(item.GetAuthConfig().AsMap())
	}
	if cfg := item.GetStdioConfig(); cfg != nil {
		view.Command, view.Args, view.Environment, view.WorkingDir = cfg.GetCommand(), secretmask.StdioArgs(cfg.GetArgs()), secretmask.StringMap(cfg.GetEnv()), cfg.GetWorkingDir()
	}
	if showSecrets {
		view.URL = item.GetUrl()
		view.Headers = cloneStringMap(item.GetHeaders())
		if item.GetAuthConfig() != nil {
			view.AuthConfig = item.GetAuthConfig().AsMap()
		}
		if cfg := item.GetStdioConfig(); cfg != nil {
			view.Args = append([]string(nil), cfg.GetArgs()...)
			view.Environment = cloneStringMap(cfg.GetEnv())
		}
	}
	if filter := item.GetToolFilter(); filter != nil {
		view.ToolFilterType = filter.GetType()
		view.FilteredTools = append([]string(nil), filter.GetTools()...)
	}
	return view
}

func cloneStringMap(values map[string]string) map[string]string {
	if values == nil {
		return nil
	}
	cloned := make(map[string]string, len(values))
	for key, value := range values {
		cloned[key] = value
	}
	return cloned
}

func makeToolViews(items []*mcpv1.McpTool) []toolView {
	views := make([]toolView, 0, len(items))
	for _, item := range items {
		view := toolView{ID: item.GetId(), ServerID: item.GetServerId(), Name: item.GetName(), Description: item.GetDescription(), DiscoveredAt: timestamp(item.GetDiscoveredAt()), LastSeenAt: timestamp(item.GetLastSeenAt())}
		if item.GetInputSchema() != nil {
			view.InputSchema = item.GetInputSchema().AsMap()
		}
		if item.GetAnnotations() != nil {
			view.Annotations = item.GetAnnotations().AsMap()
		}
		views = append(views, view)
	}
	return views
}

func makeCallView(item *mcpv1.McpToolCallResult) callView {
	if item == nil {
		return callView{}
	}
	view := callView{ID: item.GetId(), ServerID: item.GetServerId(), Tool: item.GetToolName(), Status: callStatusLabel(item.GetStatus()), Output: item.GetOutput(), Error: item.GetError(), LatencyMS: item.GetLatencyMs(), CreatedAt: timestamp(item.GetCreatedAt())}
	if item.GetInputArgs() != nil {
		view.Arguments = redactMap(item.GetInputArgs().AsMap())
	}
	return view
}

func parseTransport(value string) (mcpv1.McpTransportType, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "sse":
		return mcpv1.McpTransportType_MCP_TRANSPORT_TYPE_SSE, nil
	case "streamable-http", "http":
		return mcpv1.McpTransportType_MCP_TRANSPORT_TYPE_STREAMABLE_HTTP, nil
	case "stdio":
		return mcpv1.McpTransportType_MCP_TRANSPORT_TYPE_STDIO, nil
	default:
		return mcpv1.McpTransportType_MCP_TRANSPORT_TYPE_UNSPECIFIED, fmt.Errorf("--transport must be sse, streamable-http, or stdio")
	}
}

func parseAuthType(value string) (mcpv1.McpAuthType, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "none":
		return mcpv1.McpAuthType_MCP_AUTH_TYPE_NONE, nil
	case "api-key":
		return mcpv1.McpAuthType_MCP_AUTH_TYPE_API_KEY, nil
	case "bearer":
		return mcpv1.McpAuthType_MCP_AUTH_TYPE_BEARER, nil
	case "oauth2":
		return mcpv1.McpAuthType_MCP_AUTH_TYPE_OAUTH2, nil
	default:
		return mcpv1.McpAuthType_MCP_AUTH_TYPE_UNSPECIFIED, fmt.Errorf("--auth must be none, api-key, bearer, or oauth2")
	}
}

func parseData(cmd *cobra.Command, value string) (*structpb.Struct, error) {
	data := []byte(value)
	if strings.HasPrefix(value, "@") {
		var err error
		data, err = readPath(cmd, strings.TrimPrefix(value, "@"))
		if err != nil {
			return nil, err
		}
	}
	var decoded map[string]any
	if err := json.Unmarshal(data, &decoded); err != nil {
		return nil, fmt.Errorf("parse tool arguments JSON: %w", err)
	}
	result, err := structpb.NewStruct(decoded)
	if err != nil {
		return nil, fmt.Errorf("convert tool arguments: %w", err)
	}
	return result, nil
}

func readStructFile(cmd *cobra.Command, path, label string) (*structpb.Struct, error) {
	if path == "" {
		return nil, nil
	}
	data, err := readPath(cmd, path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", label, err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(data, &decoded); err != nil {
		return nil, fmt.Errorf("parse %s JSON: %w", label, err)
	}
	result, err := structpb.NewStruct(decoded)
	if err != nil {
		return nil, fmt.Errorf("convert %s JSON: %w", label, err)
	}
	return result, nil
}

func readStringMapFile(cmd *cobra.Command, path, label string) (map[string]string, error) {
	if path == "" {
		return nil, nil
	}
	data, err := readPath(cmd, path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", label, err)
	}
	var decoded map[string]string
	if err := json.Unmarshal(data, &decoded); err != nil {
		return nil, fmt.Errorf("parse %s JSON: %w", label, err)
	}
	return decoded, nil
}

func readNonEmptyStringMapFile(cmd *cobra.Command, path, label string) (map[string]string, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("%s file must contain a non-empty JSON object", label)
	}
	data, err := readPath(cmd, path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", label, err)
	}
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		return nil, fmt.Errorf("%s file must contain a non-empty JSON object", label)
	}
	var decoded map[string]string
	if err := json.Unmarshal(data, &decoded); err != nil {
		return nil, fmt.Errorf("parse %s JSON: %w", label, err)
	}
	if len(decoded) == 0 {
		return nil, fmt.Errorf("%s file must contain a non-empty JSON object", label)
	}
	return decoded, nil
}

func readPath(cmd *cobra.Command, path string) ([]byte, error) {
	if path == "-" {
		return io.ReadAll(cmd.InOrStdin())
	}
	return os.ReadFile(path)
}

func redactError(err error, auth *structpb.Struct, maps ...map[string]string) error {
	message := cmdutil.MapError(err).Error()
	secrets := make([]string, 0)
	if auth != nil {
		collectStrings(auth.AsMap(), &secrets)
	}
	for _, values := range maps {
		for _, value := range values {
			secrets = append(secrets, value)
		}
	}
	for _, secret := range secrets {
		if secret != "" {
			message = strings.ReplaceAll(message, secret, "[REDACTED]")
		}
	}
	return fmt.Errorf("%s", message)
}

func redactHealthError(message string, server *mcpv1.McpServer) string {
	if message == "" || server == nil {
		return message
	}
	rawURL := server.GetUrl()
	if rawURL != "" {
		message = strings.ReplaceAll(message, rawURL, secretmask.URL(rawURL))
		if parsed, err := url.Parse(rawURL); err == nil {
			for _, values := range parsed.Query() {
				for _, value := range values {
					if value != "" {
						message = strings.ReplaceAll(message, value, "[REDACTED]")
					}
				}
			}
			if parsed.User != nil {
				if password, ok := parsed.User.Password(); ok && password != "" {
					message = strings.ReplaceAll(message, password, "[REDACTED]")
				}
			}
		}
	}
	var environment map[string]string
	if server.GetStdioConfig() != nil {
		environment = server.GetStdioConfig().GetEnv()
	}
	return redactError(fmt.Errorf("%s", message), server.GetAuthConfig(), server.GetHeaders(), environment).Error()
}

func collectStrings(value any, target *[]string) {
	switch typed := value.(type) {
	case map[string]any:
		for _, item := range typed {
			collectStrings(item, target)
		}
	case []any:
		for _, item := range typed {
			collectStrings(item, target)
		}
	case string:
		*target = append(*target, typed)
	}
}

func redactAll(values map[string]any) map[string]any {
	redacted := make(map[string]any, len(values))
	for key := range values {
		redacted[key] = "[REDACTED]"
	}
	return redacted
}

func redactMap(values map[string]any) map[string]any {
	redacted := make(map[string]any, len(values))
	for key, value := range values {
		if looksSecret(key) {
			redacted[key] = "[REDACTED]"
			continue
		}
		if nested, ok := value.(map[string]any); ok {
			redacted[key] = redactMap(nested)
		} else {
			redacted[key] = value
		}
	}
	return redacted
}

func looksSecret(key string) bool {
	lower := strings.ToLower(key)
	return strings.Contains(lower, "authorization") || strings.Contains(lower, "api-key") || strings.Contains(lower, "api_key") || strings.Contains(lower, "token") || strings.Contains(lower, "secret") || strings.Contains(lower, "password")
}

func stdinCount(paths ...string) int {
	count := 0
	for _, path := range paths {
		if path == "-" {
			count++
		}
	}
	return count
}

func transportLabel(value mcpv1.McpTransportType) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimPrefix(value.String(), "MCP_TRANSPORT_TYPE_"), "_", "-"))
}

func authLabel(value mcpv1.McpAuthType) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimPrefix(value.String(), "MCP_AUTH_TYPE_"), "_", "-"))
}

func healthLabel(value mcpv1.McpServerHealthStatus) string {
	return strings.ToLower(strings.TrimPrefix(value.String(), "MCP_SERVER_HEALTH_STATUS_"))
}

func callStatusLabel(value mcpv1.McpToolCallStatus) string {
	return strings.ToLower(strings.TrimPrefix(value.String(), "MCP_TOOL_CALL_STATUS_"))
}

func timestamp(value *timestamppb.Timestamp) string {
	if value == nil {
		return ""
	}
	return value.AsTime().UTC().Format("2006-01-02T15:04:05Z")
}

func quiet(parent *cobra.Command) {
	for _, child := range parent.Commands() {
		child.SilenceUsage = true
		child.SilenceErrors = true
		quiet(child)
	}
}
