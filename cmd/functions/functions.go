// Package functions implements function management commands for the Everstack CLI.
package functions

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/client"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	cliruntime "github.com/everstacklabs/everstack/internal/cli/runtime"
	"github.com/everstacklabs/everstack/internal/cli/secretmask"
	functionsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/functions/v1"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const functionPageSize = int32(100)

type functionView struct {
	ID          string         `json:"id" yaml:"id"`
	TenantID    string         `json:"tenant_id,omitempty" yaml:"tenant_id,omitempty"`
	Name        string         `json:"name" yaml:"name"`
	Description string         `json:"description,omitempty" yaml:"description,omitempty"`
	Mode        string         `json:"mode" yaml:"mode"`
	Parameters  map[string]any `json:"parameters,omitempty" yaml:"parameters,omitempty"`
	Webhook     map[string]any `json:"webhook,omitempty" yaml:"webhook,omitempty"`
	Proxy       map[string]any `json:"proxy,omitempty" yaml:"proxy,omitempty"`
	Isolated    map[string]any `json:"isolated,omitempty" yaml:"isolated,omitempty"`
	TimeoutMS   int32          `json:"timeout_ms" yaml:"timeout_ms"`
	MemoryMB    int32          `json:"memory_mb" yaml:"memory_mb"`
	MaxRetries  int32          `json:"max_retries" yaml:"max_retries"`
	Enabled     bool           `json:"enabled" yaml:"enabled"`
	CreatedAt   string         `json:"created_at,omitempty" yaml:"created_at,omitempty"`
	UpdatedAt   string         `json:"updated_at,omitempty" yaml:"updated_at,omitempty"`
}

type functionDeployView struct {
	Action       string `json:"action" yaml:"action"`
	functionView `yaml:",inline"`
}

// New creates the `evs functions` command group.
func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "functions",
		Short: "Manage serverless functions in Everstack",
		Long:  "Functions are reusable webhook, proxy, or isolated-code tools that Everstack can call.",
		Example: "  " + strings.TrimSpace(`
  evs functions list
  evs functions get summarize
  evs functions deploy summarize --mode isolated --runtime python -f function.py`),
	}
	cmd.AddCommand(newListCmd(), newGetCmd(), newDeployCmd(), newInvokeCmd(), newLogsCmd(), newDeleteCmd())
	quiet(cmd)
	return cmd
}

func newListCmd() *cobra.Command {
	var modeName string
	var enabled bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List functions",
		Long:  "List the serverless functions registered with Everstack.",
		Example: "  " + strings.TrimSpace(`
  evs functions list
  evs functions list --mode isolated
  evs functions list --enabled -o json`),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			var mode *functionsv1.ExecutionMode
			if cmd.Flags().Changed("mode") {
				parsed, parseErr := parseMode(modeName)
				if parseErr != nil {
					return parseErr
				}
				mode = &parsed
			}
			var enabledFilter *bool
			if cmd.Flags().Changed("enabled") {
				enabledFilter = &enabled
			}
			items := make([]functionView, 0)
			err = cmdutil.Paginate(functionPageSize, func(limit, offset int32) ([]*functionsv1.Function, error) {
				resp, callErr := factory.Functions().ListFunctions(cmd.Context(), connect.NewRequest(&functionsv1.ListFunctionsRequest{
					Mode: mode, Enabled: enabledFilter, Limit: &limit, Offset: &offset,
				}))
				if callErr != nil {
					return nil, callErr
				}
				return resp.Msg.GetFunctions(), nil
			}, func(item *functionsv1.Function) bool {
				items = append(items, makeFunctionView(item))
				return true
			})
			if err != nil {
				return err
			}
			if handled, printErr := cmdutil.PrintStructured(cmd, map[string]any{"functions": items}); handled || printErr != nil {
				return printErr
			}
			if len(items) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No functions yet. Deploy one with `evs functions deploy <name> ...`.")
				return nil
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(items))
			for _, item := range items {
				rows = append(rows, []string{item.ID, item.Name, item.Mode, fmt.Sprint(item.Enabled), item.UpdatedAt})
			}
			printer.Table([]string{"ID", "NAME", "MODE", "ENABLED", "UPDATED"}, rows)
			return nil
		},
	}
	cmd.Flags().StringVar(&modeName, "mode", "", "filter by mode: webhook, proxy, or isolated")
	cmd.Flags().BoolVar(&enabled, "enabled", true, "filter by enabled state")
	return cmd
}

func newGetCmd() *cobra.Command {
	var showSecrets bool
	cmd := &cobra.Command{
		Use:   "get <name|id>",
		Short: "Get a function",
		Long:  "Get one Everstack function by name or ID.",
		Example: "  " + strings.TrimSpace(`
  evs functions get summarize
  evs functions get fn_123
  evs functions get summarize -o yaml`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if showSecrets {
				fmt.Fprintln(cmd.ErrOrStderr(), "Warning: --show-secrets prints raw credentials and sensitive configuration values.")
			}
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			item, err := resolveFunction(cmd.Context(), factory, args[0])
			if err != nil {
				return err
			}
			return printFunction(cmd, makeFunctionViewWithSecrets(item, showSecrets))
		},
	}
	cmd.Flags().BoolVar(&showSecrets, "show-secrets", false, "show raw credential values after printing a warning")
	return cmd
}

func newDeployCmd() *cobra.Command {
	var description, modeName, file, runtimeName, url, method, baseURL, path, parametersJSON, networkMode string
	var packages, allowedHosts []string
	var timeoutMS, memoryMB, maxRetries int32
	var createOnly bool
	cmd := &cobra.Command{
		Use:   "deploy <name>",
		Short: "Deploy a function",
		Long: strings.TrimSpace(`
Deploy a webhook, proxy, or isolated-code function to Everstack.

Deploying an existing name updates that function. On update, mode and isolated
code and runtime are applied. Description, parameters, packages, network policy,
URLs, methods, paths, timeout, memory, and retries keep their current values when
their flags are omitted. Use --create-only to refuse an existing name.

Isolated-code functions run your source in a sandbox. Runtimes: node, python, deno.
The function receives the input object and returns a JSON-serializable value:

  Node    export default async function (input) { return { sum: input.a + input.b } }
  Python  def handler(input): return {"upper": input["text"].upper()}

Functions have no network access unless you pass --network allow, or
--network whitelist with one --allow-host per host. Packages need network access.`),
		Example: "  " + strings.TrimSpace(`
  evs functions deploy summarize --mode isolated --runtime python -f function.py
  evs functions deploy webhook --mode webhook --url https://example.com/hook --method POST
  cat function.js | evs functions deploy transform --mode isolated --runtime node -f -`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			mode, err := parseMode(modeName)
			if err != nil {
				return err
			}
			if mode != functionsv1.ExecutionMode_EXECUTION_MODE_ISOLATED && (cmd.Flags().Changed("network") || cmd.Flags().Changed("allow-host")) {
				return fmt.Errorf("--network and --allow-host are only valid for isolated functions")
			}
			parameters, err := parseStruct(parametersJSON, "parameters")
			if err != nil {
				return err
			}
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			existing, err := findFunctionByName(cmd.Context(), factory, name)
			if err != nil {
				return err
			}
			if existing != nil && createOnly {
				return fmt.Errorf("function %s already exists", name)
			}

			var webhook *functionsv1.WebhookConfig
			var proxy *functionsv1.ProxyConfig
			var isolated *functionsv1.IsolatedConfig
			switch mode {
			case functionsv1.ExecutionMode_EXECUTION_MODE_ISOLATED:
				if runtimeName == "" {
					return fmt.Errorf("--runtime is required for isolated functions")
				}
				if file == "" {
					return fmt.Errorf("-f/--file is required for isolated functions")
				}
				code, readErr := readFile(cmd, file)
				if readErr != nil {
					return readErr
				}
				effectivePackages := append([]string(nil), packages...)
				effectiveNetworkMode := networkMode
				effectiveAllowedHosts := append([]string(nil), allowedHosts...)
				currentIsolated := existing.GetIsolated()
				updatingIsolated := existing != nil && existing.GetMode() == mode && currentIsolated != nil
				if updatingIsolated && !cmd.Flags().Changed("package") {
					effectivePackages = append([]string(nil), currentIsolated.GetPackages()...)
				}
				networkChanged := cmd.Flags().Changed("network")
				hostsChanged := cmd.Flags().Changed("allow-host")
				if updatingIsolated && !networkChanged && !hostsChanged {
					effectiveNetworkMode = ""
					effectiveAllowedHosts = nil
				} else if updatingIsolated {
					if !networkChanged {
						effectiveNetworkMode = currentIsolated.GetNetworkMode()
						if effectiveNetworkMode == "" {
							effectiveNetworkMode = "deny"
						}
					}
					if !hostsChanged && effectiveNetworkMode == "whitelist" {
						effectiveAllowedHosts = append([]string(nil), currentIsolated.GetAllowedHosts()...)
					} else if effectiveNetworkMode != "whitelist" {
						effectiveAllowedHosts = nil
					}
				}
				if effectiveNetworkMode != "" {
					if err := validateNetworkFlags(effectiveNetworkMode, effectiveAllowedHosts); err != nil {
						return err
					}
				}
				isolated = &functionsv1.IsolatedConfig{
					Runtime: runtimeName, Code: string(code), Packages: effectivePackages,
					NetworkMode: effectiveNetworkMode, AllowedHosts: effectiveAllowedHosts,
				}
			case functionsv1.ExecutionMode_EXECUTION_MODE_WEBHOOK:
				effectiveURL := url
				effectiveMethod := method
				effectiveTimeout := timeoutMS
				if existing != nil && existing.GetMode() == mode && existing.GetWebhook() != nil {
					current := existing.GetWebhook()
					if !cmd.Flags().Changed("url") {
						effectiveURL = current.GetUrl()
					}
					if !cmd.Flags().Changed("method") {
						effectiveMethod = current.GetMethod()
					}
					if !cmd.Flags().Changed("timeout-ms") {
						effectiveTimeout = current.GetTimeoutMs()
					}
				}
				if effectiveURL == "" {
					return fmt.Errorf("--url is required for webhook functions")
				}
				webhook = &functionsv1.WebhookConfig{Url: effectiveURL, Method: effectiveMethod, TimeoutMs: effectiveTimeout}
			case functionsv1.ExecutionMode_EXECUTION_MODE_PROXY:
				effectiveBaseURL := baseURL
				effectivePath := path
				effectiveMethod := method
				if existing != nil && existing.GetMode() == mode && existing.GetProxy() != nil {
					current := existing.GetProxy()
					if !cmd.Flags().Changed("base-url") {
						effectiveBaseURL = current.GetBaseUrl()
					}
					if !cmd.Flags().Changed("path") {
						effectivePath = current.GetPath()
					}
					if !cmd.Flags().Changed("method") {
						effectiveMethod = current.GetMethod()
					}
				}
				if effectiveBaseURL == "" {
					return fmt.Errorf("--base-url is required for proxy functions")
				}
				proxy = &functionsv1.ProxyConfig{BaseUrl: effectiveBaseURL, Path: effectivePath, Method: effectiveMethod}
			}

			action := "created"
			var deployed *functionsv1.Function
			if existing == nil {
				req := &functionsv1.CreateFunctionRequest{
					Name: name, Description: optionalString(description), Mode: mode, Parameters: parameters,
					Webhook: webhook, Proxy: proxy, Isolated: isolated,
					TimeoutMs: optionalInt32(timeoutMS), MemoryMb: optionalInt32(memoryMB), MaxRetries: optionalInt32(maxRetries),
				}
				resp, createErr := factory.Functions().CreateFunction(cmd.Context(), connect.NewRequest(req))
				if createErr != nil {
					return cmdutil.MapError(createErr)
				}
				deployed = resp.Msg.GetFunction()
			} else {
				action = "updated"
				req := &functionsv1.UpdateFunctionRequest{
					Id: existing.GetId(), Mode: &mode, Webhook: webhook, Proxy: proxy, Isolated: isolated,
				}
				if cmd.Flags().Changed("description") {
					req.Description = &description
				}
				if cmd.Flags().Changed("parameters") {
					req.Parameters = parameters
				}
				if cmd.Flags().Changed("timeout-ms") {
					req.TimeoutMs = &timeoutMS
				}
				if cmd.Flags().Changed("memory-mb") {
					req.MemoryMb = &memoryMB
				}
				if cmd.Flags().Changed("max-retries") {
					req.MaxRetries = &maxRetries
				}
				resp, updateErr := factory.Functions().UpdateFunction(cmd.Context(), connect.NewRequest(req))
				if updateErr != nil {
					mapped := cmdutil.MapError(updateErr)
					if changesFunctionKind(existing, mode, runtimeName) {
						return fmt.Errorf("update function %s: %w; delete and deploy the function again to change its execution mode or runtime family", name, mapped)
					}
					return fmt.Errorf("update function %s: %w", name, mapped)
				}
				deployed = resp.Msg.GetFunction()
			}

			view := makeFunctionView(deployed)
			result := functionDeployView{Action: action, functionView: view}
			if handled, printErr := cmdutil.PrintStructured(cmd, result); handled || printErr != nil {
				return printErr
			}
			if action == "created" {
				fmt.Fprintf(cmd.OutOrStdout(), "Created function %s (%s)\n", view.Name, view.ID)
			} else {
				fmt.Fprintf(cmd.OutOrStdout(), "Updated function %s (%s)\n", view.Name, view.ID)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&description, "description", "", "function description")
	cmd.Flags().StringVar(&modeName, "mode", "", "execution mode: webhook, proxy, or isolated")
	cmd.Flags().StringVarP(&file, "file", "f", "", "function source file, or - for stdin")
	cmd.Flags().StringVar(&runtimeName, "runtime", "", "isolated runtime: node, python or deno")
	cmd.Flags().StringSliceVar(&packages, "package", nil, "isolated runtime package (repeatable)")
	cmd.Flags().StringVar(&networkMode, "network", "deny", "isolated network mode: deny, allow, or whitelist")
	cmd.Flags().StringSliceVar(&allowedHosts, "allow-host", nil, "host allowed in whitelist network mode (repeatable)")
	cmd.Flags().StringVar(&url, "url", "", "webhook URL")
	cmd.Flags().StringVar(&baseURL, "base-url", "", "proxy base URL")
	cmd.Flags().StringVar(&path, "path", "", "proxy path")
	cmd.Flags().StringVar(&method, "method", "POST", "HTTP method")
	cmd.Flags().StringVar(&parametersJSON, "parameters", "", "function parameters as a JSON object")
	cmd.Flags().Int32Var(&timeoutMS, "timeout-ms", 0, "execution timeout in milliseconds")
	cmd.Flags().Int32Var(&memoryMB, "memory-mb", 0, "memory limit in megabytes")
	cmd.Flags().Int32Var(&maxRetries, "max-retries", 0, "maximum retry count")
	cmd.Flags().BoolVar(&createOnly, "create-only", false, "fail if a function with this name already exists")
	_ = cmd.MarkFlagRequired("mode")
	return cmd
}

func newDeleteCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "delete <name|id>",
		Aliases: []string{"remove"},
		Short:   "Delete a function",
		Long:    "Delete one registered function from Everstack.",
		Example: "  " + strings.TrimSpace(`
  evs functions delete summarize
  evs functions delete fn_123 --yes
  evs functions remove summarize --yes`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			item, err := resolveFunction(cmd.Context(), factory, args[0])
			if err != nil {
				return err
			}
			if !cmdutil.Confirm(cmd, fmt.Sprintf("Delete function %q (%s)?", item.GetName(), item.GetId())) {
				return fmt.Errorf("function deletion cancelled")
			}
			resp, err := factory.Functions().DeleteFunction(cmd.Context(), connect.NewRequest(&functionsv1.DeleteFunctionRequest{Id: item.GetId()}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			if !resp.Msg.GetSuccess() {
				return fmt.Errorf("Everstack did not delete function %q: %s", item.GetName(), resp.Msg.GetMessage())
			}
			result := map[string]any{"id": item.GetId(), "name": item.GetName(), "deleted": true}
			if handled, printErr := cmdutil.PrintStructured(cmd, result); handled || printErr != nil {
				return printErr
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Deleted function %q (%s).\n", item.GetName(), item.GetId())
			return nil
		},
	}
}

func newFactory(cmd *cobra.Command) (*client.Factory, error) {
	factory, _, err := cmdutil.NewFactory(cmd, cliruntime.Overrides{}, 0)
	return factory, err
}

func findFunctionByName(ctx context.Context, factory *client.Factory, name string) (*functionsv1.Function, error) {
	resp, err := factory.Functions().GetFunctionByName(ctx, connect.NewRequest(&functionsv1.GetFunctionByNameRequest{Name: name}))
	if err == nil && resp.Msg.GetFunction() != nil {
		return resp.Msg.GetFunction(), nil
	}
	if err != nil {
		switch connect.CodeOf(err) {
		case connect.CodeNotFound:
			return nil, nil
		case connect.CodeUnimplemented:
		default:
			return nil, cmdutil.MapError(err)
		}
	}

	var found *functionsv1.Function
	err = cmdutil.Paginate(functionPageSize, func(limit, offset int32) ([]*functionsv1.Function, error) {
		listResp, listErr := factory.Functions().ListFunctions(ctx, connect.NewRequest(&functionsv1.ListFunctionsRequest{
			Limit: &limit, Offset: &offset,
		}))
		if listErr != nil {
			return nil, listErr
		}
		return listResp.Msg.GetFunctions(), nil
	}, func(item *functionsv1.Function) bool {
		if item.GetName() == name {
			found = item
			return false
		}
		return true
	})
	if err != nil {
		return nil, err
	}
	return found, nil
}

func changesFunctionKind(existing *functionsv1.Function, mode functionsv1.ExecutionMode, runtimeName string) bool {
	if existing.GetMode() != mode {
		return true
	}
	if mode != functionsv1.ExecutionMode_EXECUTION_MODE_ISOLATED {
		return false
	}
	return runtimeFamily(existing.GetIsolated().GetRuntime()) != runtimeFamily(runtimeName)
}

func runtimeFamily(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	switch {
	case strings.HasPrefix(value, "node"):
		return "node"
	case strings.HasPrefix(value, "python"):
		return "python"
	case strings.HasPrefix(value, "deno"):
		return "deno"
	default:
		return value
	}
}

func resolveFunction(ctx context.Context, factory *client.Factory, value string) (*functionsv1.Function, error) {
	byName, err := factory.Functions().GetFunctionByName(ctx, connect.NewRequest(&functionsv1.GetFunctionByNameRequest{Name: value}))
	if err == nil && byName.Msg.GetFunction() != nil {
		return byName.Msg.GetFunction(), nil
	}
	if err != nil && connect.CodeOf(err) != connect.CodeNotFound {
		return nil, cmdutil.MapError(err)
	}
	byID, err := factory.Functions().GetFunction(ctx, connect.NewRequest(&functionsv1.GetFunctionRequest{Id: value}))
	if err == nil && byID.Msg.GetFunction() != nil {
		return byID.Msg.GetFunction(), nil
	}
	if err != nil && connect.CodeOf(err) != connect.CodeNotFound {
		return nil, cmdutil.MapError(err)
	}
	return nil, fmt.Errorf("function %q not found", value)
}

func printFunction(cmd *cobra.Command, item functionView) error {
	if handled, err := cmdutil.PrintStructured(cmd, item); handled || err != nil {
		return err
	}
	printer, err := cmdutil.Printer(cmd)
	if err != nil {
		return err
	}
	rows := [][]string{
		{"ID", item.ID}, {"Name", item.Name}, {"Description", item.Description}, {"Mode", item.Mode},
		{"Enabled", fmt.Sprint(item.Enabled)}, {"Timeout (ms)", fmt.Sprint(item.TimeoutMS)},
		{"Memory (MB)", fmt.Sprint(item.MemoryMB)}, {"Max retries", fmt.Sprint(item.MaxRetries)},
		{"Created", item.CreatedAt}, {"Updated", item.UpdatedAt},
	}
	if len(item.Parameters) > 0 {
		rows = append(rows, []string{"Parameters", fmt.Sprint(item.Parameters)})
	}
	if len(item.Webhook) > 0 {
		rows = append(rows, []string{"Webhook", fmt.Sprint(item.Webhook)})
	}
	if len(item.Proxy) > 0 {
		rows = append(rows, []string{"Proxy", fmt.Sprint(item.Proxy)})
	}
	if len(item.Isolated) > 0 {
		rows = append(rows, []string{"Isolated", fmt.Sprint(item.Isolated)})
	}
	printer.Table([]string{"FIELD", "VALUE"}, rows)
	return nil
}

func makeFunctionView(item *functionsv1.Function) functionView {
	return makeFunctionViewWithSecrets(item, false)
}

func makeFunctionViewWithSecrets(item *functionsv1.Function, showSecrets bool) functionView {
	if item == nil {
		return functionView{}
	}
	view := functionView{
		ID: item.GetId(), TenantID: item.GetTenantId(), Name: item.GetName(), Description: item.GetDescription(), Mode: modeLabel(item.GetMode()),
		TimeoutMS: item.GetTimeoutMs(), MemoryMB: item.GetMemoryMb(), MaxRetries: item.GetMaxRetries(), Enabled: item.GetEnabled(),
		CreatedAt: timestamp(item.GetCreatedAt()), UpdatedAt: timestamp(item.GetUpdatedAt()),
	}
	if item.GetParameters() != nil {
		view.Parameters = redactMap(item.GetParameters().AsMap())
	}
	if cfg := item.GetWebhook(); cfg != nil {
		view.Webhook = map[string]any{"url": secretmask.URL(cfg.GetUrl()), "method": cfg.GetMethod(), "headers": secretmask.StringMap(cfg.GetHeaders()), "timeout_ms": cfg.GetTimeoutMs()}
	}
	if cfg := item.GetProxy(); cfg != nil {
		view.Proxy = map[string]any{"base_url": secretmask.URL(cfg.GetBaseUrl()), "path": cfg.GetPath(), "method": cfg.GetMethod(), "query_mapping": cfg.GetQueryMapping(), "header_mapping": secretmask.StringMap(cfg.GetHeaderMapping()), "body_mapping": cfg.GetBodyMapping(), "response_mapping": cfg.GetResponseMapping()}
	}
	if cfg := item.GetIsolated(); cfg != nil {
		view.Isolated = map[string]any{
			"runtime": cfg.GetRuntime(), "code": cfg.GetCode(), "packages": cfg.GetPackages(),
			"network_mode": cfg.GetNetworkMode(), "allowed_hosts": cfg.GetAllowedHosts(),
		}
	}
	if showSecrets {
		if item.GetParameters() != nil {
			view.Parameters = item.GetParameters().AsMap()
		}
		if cfg := item.GetWebhook(); cfg != nil {
			view.Webhook = map[string]any{"url": cfg.GetUrl(), "method": cfg.GetMethod(), "headers": cloneStringMap(cfg.GetHeaders()), "timeout_ms": cfg.GetTimeoutMs()}
		}
		if cfg := item.GetProxy(); cfg != nil {
			view.Proxy = map[string]any{"base_url": cfg.GetBaseUrl(), "path": cfg.GetPath(), "method": cfg.GetMethod(), "query_mapping": cfg.GetQueryMapping(), "header_mapping": cloneStringMap(cfg.GetHeaderMapping()), "body_mapping": cfg.GetBodyMapping(), "response_mapping": cfg.GetResponseMapping()}
		}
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

func parseMode(value string) (functionsv1.ExecutionMode, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "webhook":
		return functionsv1.ExecutionMode_EXECUTION_MODE_WEBHOOK, nil
	case "proxy":
		return functionsv1.ExecutionMode_EXECUTION_MODE_PROXY, nil
	case "isolated":
		return functionsv1.ExecutionMode_EXECUTION_MODE_ISOLATED, nil
	default:
		return functionsv1.ExecutionMode_EXECUTION_MODE_UNSPECIFIED, fmt.Errorf("--mode must be webhook, proxy, or isolated")
	}
}

func modeLabel(mode functionsv1.ExecutionMode) string {
	return strings.ToLower(strings.TrimPrefix(mode.String(), "EXECUTION_MODE_"))
}

func validateNetworkFlags(mode string, allowedHosts []string) error {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode != "deny" && mode != "allow" && mode != "whitelist" {
		return fmt.Errorf("--network must be deny, allow, or whitelist")
	}
	if mode == "whitelist" && len(allowedHosts) == 0 {
		return fmt.Errorf("--network whitelist requires at least one --allow-host")
	}
	if mode != "whitelist" && len(allowedHosts) > 0 {
		return fmt.Errorf("--allow-host can only be used with --network whitelist")
	}
	return nil
}

func parseStruct(value, field string) (*structpb.Struct, error) {
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(value), &decoded); err != nil {
		return nil, fmt.Errorf("parse --%s JSON: %w", field, err)
	}
	result, err := structpb.NewStruct(decoded)
	if err != nil {
		return nil, fmt.Errorf("convert --%s JSON: %w", field, err)
	}
	return result, nil
}

func readFile(cmd *cobra.Command, path string) ([]byte, error) {
	if path == "-" {
		data, err := io.ReadAll(cmd.InOrStdin())
		if err != nil {
			return nil, fmt.Errorf("read function source from stdin: %w", err)
		}
		return data, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read function source %q: %w", path, err)
	}
	return data, nil
}

func optionalString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func optionalInt32(value int32) *int32 {
	if value == 0 {
		return nil
	}
	return &value
}

func timestamp(value *timestamppb.Timestamp) string {
	if value == nil {
		return ""
	}
	return value.AsTime().UTC().Format("2006-01-02T15:04:05Z")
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

func quiet(parent *cobra.Command) {
	for _, child := range parent.Commands() {
		child.SilenceUsage = true
		child.SilenceErrors = true
		quiet(child)
	}
}
