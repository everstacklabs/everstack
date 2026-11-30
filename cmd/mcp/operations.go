package mcp

import (
	"fmt"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	mcpv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/mcp/v1"
	"github.com/spf13/cobra"
)

type healthView struct {
	Server    string `json:"server" yaml:"server"`
	ServerID  string `json:"server_id" yaml:"server_id"`
	Status    string `json:"status" yaml:"status"`
	LastCheck string `json:"last_check,omitempty" yaml:"last_check,omitempty"`
	Error     string `json:"error,omitempty" yaml:"error,omitempty"`
}

func newUpdateCmd() *cobra.Command {
	var name, serverURL, transportName, authName, credentialsFile, headersFile, command, workingDir, envFile, filterType string
	var args, filteredTools []string
	var enabled bool
	cmd := &cobra.Command{
		Use:   "update <server>",
		Short: "Update an MCP server",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, positional []string) error {
			if !anyUpdateFlagChanged(cmd) {
				return fmt.Errorf("provide at least one field flag")
			}
			if stdinCount(credentialsFile, headersFile, envFile) > 1 {
				return fmt.Errorf("only one credentials, headers, or environment file may be read from stdin")
			}
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			server, err := resolveServer(cmd.Context(), factory, positional[0])
			if err != nil {
				return err
			}
			req := &mcpv1.UpdateMcpServerRequest{Id: server.GetId()}
			if cmd.Flags().Changed("name") {
				req.Name = &name
			}
			if cmd.Flags().Changed("url") {
				req.Url = &serverURL
			}
			if cmd.Flags().Changed("transport") {
				transport, err := parseTransport(transportName)
				if err != nil {
					return err
				}
				req.TransportType = &transport
			}
			if cmd.Flags().Changed("auth") {
				auth, err := parseAuthType(authName)
				if err != nil {
					return err
				}
				req.AuthType = &auth
			}
			if cmd.Flags().Changed("credentials-file") {
				req.AuthConfig, err = readStructFile(cmd, credentialsFile, "credentials")
				if err != nil {
					return err
				}
			}
			if cmd.Flags().Changed("headers-file") {
				req.Headers, err = readStringMapFile(cmd, headersFile, "headers")
				if err != nil {
					return err
				}
			}
			if cmd.Flags().Changed("enabled") {
				req.Enabled = &enabled
			}
			if anyStdioFlagChanged(cmd) {
				stdio := &mcpv1.McpStdioConfig{}
				if current := server.GetStdioConfig(); current != nil {
					stdio.Command = current.GetCommand()
					stdio.Args = append([]string(nil), current.GetArgs()...)
					stdio.Env = cloneStringMap(current.GetEnv())
					stdio.WorkingDir = current.GetWorkingDir()
				}
				if cmd.Flags().Changed("command") {
					stdio.Command = command
				}
				if cmd.Flags().Changed("arg") {
					stdio.Args = args
				}
				if cmd.Flags().Changed("env-file") {
					stdio.Env, err = readNonEmptyStringMapFile(cmd, envFile, "environment")
					if err != nil {
						return err
					}
				}
				if cmd.Flags().Changed("working-dir") {
					stdio.WorkingDir = workingDir
				}
				req.StdioConfig = stdio
			}
			if cmd.Flags().Changed("filter-type") || cmd.Flags().Changed("tool") {
				filter := &mcpv1.McpToolFilter{}
				if current := server.GetToolFilter(); current != nil {
					filter.Type = current.GetType()
					filter.Tools = append([]string(nil), current.GetTools()...)
				}
				if cmd.Flags().Changed("filter-type") {
					if filterType != "include" && filterType != "exclude" {
						return fmt.Errorf("--filter-type must be include or exclude")
					}
					filter.Type = filterType
				}
				if cmd.Flags().Changed("tool") {
					filter.Tools = filteredTools
				}
				req.ToolFilter = filter
			}
			resp, err := factory.MCP().UpdateMcpServer(cmd.Context(), connect.NewRequest(req))
			if err != nil {
				var environment map[string]string
				if req.GetStdioConfig() != nil {
					environment = req.GetStdioConfig().GetEnv()
				}
				return redactError(err, req.GetAuthConfig(), req.GetHeaders(), environment)
			}
			return printServer(cmd, makeServerView(resp.Msg.GetServer()))
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "server name")
	cmd.Flags().StringVar(&serverURL, "url", "", "server URL")
	cmd.Flags().StringVar(&transportName, "transport", "", "transport: sse, streamable-http, or stdio")
	cmd.Flags().StringVar(&authName, "auth", "", "authentication type: none, api-key, bearer, or oauth2")
	cmd.Flags().StringVar(&credentialsFile, "credentials-file", "", "JSON credentials file, or - for stdin")
	cmd.Flags().StringVar(&headersFile, "headers-file", "", "JSON headers file, or - for stdin")
	cmd.Flags().BoolVar(&enabled, "enabled", true, "enable the server")
	cmd.Flags().StringVar(&command, "command", "", "stdio command")
	cmd.Flags().StringSliceVar(&args, "arg", nil, "stdio command argument (repeatable)")
	cmd.Flags().StringVar(&envFile, "env-file", "", "JSON stdio environment file, or - for stdin")
	cmd.Flags().StringVar(&workingDir, "working-dir", "", "stdio working directory")
	cmd.Flags().StringVar(&filterType, "filter-type", "", "tool filter type: include or exclude")
	cmd.Flags().StringSliceVar(&filteredTools, "tool", nil, "tool name in the filter (repeatable)")
	return cmd
}

func newHealthCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "health <server>",
		Short: "Check an MCP server's health",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			server, err := resolveServer(cmd.Context(), factory, args[0])
			if err != nil {
				return err
			}
			resp, err := factory.MCP().GetMcpServerHealth(cmd.Context(), connect.NewRequest(&mcpv1.GetMcpServerHealthRequest{Id: server.GetId()}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			out := healthView{Server: server.GetName(), ServerID: server.GetId(), Status: healthLabel(resp.Msg.GetStatus()), LastCheck: timestamp(resp.Msg.GetLastCheck()), Error: redactHealthError(resp.Msg.GetError(), server)}
			if handled, err := cmdutil.PrintStructured(cmd, out); handled || err != nil {
				return err
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			printer.Table([]string{"SERVER", "ID", "STATUS", "LAST CHECK", "ERROR"}, [][]string{{out.Server, out.ServerID, out.Status, out.LastCheck, out.Error}})
			return nil
		},
	}
}

func newFederatedToolsCmd() *cobra.Command {
	var servers []string
	var namePrefix string
	cmd := &cobra.Command{
		Use:   "federated-tools",
		Short: "List tools across enabled MCP servers",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			serverIDs := make([]string, 0, len(servers))
			for _, value := range servers {
				server, err := resolveServer(cmd.Context(), factory, value)
				if err != nil {
					return err
				}
				serverIDs = append(serverIDs, server.GetId())
			}
			resp, err := factory.MCP().ListFederatedTools(cmd.Context(), connect.NewRequest(&mcpv1.ListFederatedToolsRequest{ServerIds: serverIDs, NamePrefix: namePrefix}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			items := makeToolViews(resp.Msg.GetTools())
			if handled, err := cmdutil.PrintStructured(cmd, map[string]any{"tools": items}); handled || err != nil {
				return err
			}
			if len(items) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No federated MCP tools found.")
				return nil
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(items))
			for _, item := range items {
				rows = append(rows, []string{item.ServerID, item.Name, item.Description})
			}
			printer.Table([]string{"SERVER ID", "NAME", "DESCRIPTION"}, rows)
			return nil
		},
	}
	cmd.Flags().StringSliceVar(&servers, "server", nil, "server name or ID to include (repeatable)")
	cmd.Flags().StringVar(&namePrefix, "name-prefix", "", "tool name prefix")
	return cmd
}

func anyUpdateFlagChanged(cmd *cobra.Command) bool {
	for _, name := range []string{"name", "url", "transport", "auth", "credentials-file", "headers-file", "enabled", "command", "arg", "env-file", "working-dir", "filter-type", "tool"} {
		if cmd.Flags().Changed(name) {
			return true
		}
	}
	return false
}

func anyStdioFlagChanged(cmd *cobra.Command) bool {
	for _, name := range []string{"command", "arg", "env-file", "working-dir"} {
		if cmd.Flags().Changed(name) {
			return true
		}
	}
	return false
}
