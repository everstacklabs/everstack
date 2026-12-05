// Package models implements routable and custom model commands for the Everstack CLI.
package models

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/client"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	cliruntime "github.com/everstacklabs/everstack/internal/cli/runtime"
	gatewayv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
	modeldiscoveryv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/providers/model_discovery/v1"
	providersv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/providers/v1"
	"github.com/spf13/cobra"
)

const modelListPageSize = int32(100)

type routableModelOutput struct {
	Name     string `json:"name" yaml:"name"`
	Provider string `json:"provider" yaml:"provider"`
}

type discoveredModelOutput struct {
	ID            string            `json:"id" yaml:"id"`
	Name          string            `json:"name" yaml:"name"`
	DisplayName   string            `json:"display_name,omitempty" yaml:"display_name,omitempty"`
	Provider      string            `json:"provider" yaml:"provider"`
	Description   string            `json:"description,omitempty" yaml:"description,omitempty"`
	Capabilities  []string          `json:"capabilities,omitempty" yaml:"capabilities,omitempty"`
	ContextLength int64             `json:"context_length,omitempty" yaml:"context_length,omitempty"`
	PricingInfo   string            `json:"pricing_info,omitempty" yaml:"pricing_info,omitempty"`
	Metadata      map[string]string `json:"metadata,omitempty" yaml:"metadata,omitempty"`
}

type customModelOutput struct {
	ID           string            `json:"id" yaml:"id"`
	ProviderName string            `json:"provider_name" yaml:"provider_name"`
	ModelName    string            `json:"model_name" yaml:"model_name"`
	DisplayName  string            `json:"display_name,omitempty" yaml:"display_name,omitempty"`
	Metadata     map[string]string `json:"metadata,omitempty" yaml:"metadata,omitempty"`
	Source       string            `json:"source" yaml:"source"`
	Active       bool              `json:"active" yaml:"active"`
	CreatedAt    string            `json:"created_at,omitempty" yaml:"created_at,omitempty"`
	UpdatedAt    string            `json:"updated_at,omitempty" yaml:"updated_at,omitempty"`
}

type searchTarget struct {
	provider string
	baseURL  string
}

// New creates the `evs models` command group.
func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "models",
		Short: "Inspect models available to Everstack",
		Long:  "List models this organization can route, search provider catalogs, and manage custom models.",
	}
	cmd.AddCommand(newListCmd())
	cmd.AddCommand(newSearchCmd())
	cmd.AddCommand(newCustomCmd())
	silenceSubcommands(cmd)
	return cmd
}

func newListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List models this organization can route now",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			resp, err := factory.Gateway().ListModels(
				cmd.Context(),
				connect.NewRequest(&gatewayv1.ListModelsRequest{}),
			)
			if err != nil {
				return cmdutil.MapError(err)
			}
			items := make([]routableModelOutput, 0)
			for _, provider := range resp.Msg.GetProviders() {
				for _, model := range provider.GetModels() {
					items = append(items, routableModelOutput{Name: model, Provider: provider.GetProvider()})
				}
			}
			sort.Slice(items, func(i, j int) bool {
				if items[i].Provider == items[j].Provider {
					return items[i].Name < items[j].Name
				}
				return items[i].Provider < items[j].Provider
			})
			items, err = paginateItems(items)
			if err != nil {
				return err
			}
			if handled, err := cmdutil.PrintStructured(cmd, map[string]any{"models": items}); handled || err != nil {
				return err
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(items))
			for _, item := range items {
				rows = append(rows, []string{item.Name, item.Provider})
			}
			printer.Table([]string{"MODEL", "PROVIDER"}, rows)
			return nil
		},
	}
}

func newSearchCmd() *cobra.Command {
	var (
		provider       string
		limit          int32
		useProviderKey bool
		baseURL        string
	)
	cmd := &cobra.Command{
		Use:   "search <query>",
		Short: "Search models exposed by configured discovery providers",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if limit <= 0 {
				return fmt.Errorf("--limit must be greater than zero")
			}
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			targets, err := searchTargets(cmd, factory, provider, baseURL)
			if err != nil {
				return err
			}
			items := make([]discoveredModelOutput, 0)
			warnings := make([]string, 0)
			for _, target := range targets {
				resp, searchErr := factory.ModelDiscovery().SearchModels(
					cmd.Context(),
					connect.NewRequest(&modeldiscoveryv1.SearchModelsRequest{
						ProviderName:      target.provider,
						Query:             args[0],
						Limit:             limit,
						UseProviderApiKey: useProviderKey,
						CustomBaseUrl:     target.baseURL,
					}),
				)
				if searchErr != nil {
					return fmt.Errorf("search %s models: %w", target.provider, cmdutil.MapError(searchErr))
				}
				if warning := strings.TrimSpace(resp.Msg.GetWarning()); warning != "" {
					warnings = append(warnings, target.provider+": "+warning)
				}
				for _, model := range resp.Msg.GetModels() {
					items = append(items, discoveredModelView(model))
				}
			}
			sort.Slice(items, func(i, j int) bool {
				if items[i].Provider == items[j].Provider {
					return items[i].Name < items[j].Name
				}
				return items[i].Provider < items[j].Provider
			})
			items, err = paginateItems(items)
			if err != nil {
				return err
			}
			out := map[string]any{"models": items}
			if len(warnings) > 0 {
				out["warnings"] = warnings
			}
			if handled, err := cmdutil.PrintStructured(cmd, out); handled || err != nil {
				return err
			}
			for _, warning := range warnings {
				fmt.Fprintf(cmd.ErrOrStderr(), "Warning: %s\n", warning)
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(items))
			for _, item := range items {
				rows = append(rows, []string{
					item.Provider,
					item.Name,
					item.DisplayName,
					strconv.FormatInt(item.ContextLength, 10),
					strings.Join(item.Capabilities, ", "),
				})
			}
			printer.Table([]string{"PROVIDER", "MODEL", "DISPLAY NAME", "CONTEXT", "CAPABILITIES"}, rows)
			return nil
		},
	}
	cmd.Flags().StringVar(&provider, "provider", "", "search one provider instead of all active configured discovery providers")
	cmd.Flags().Int32Var(&limit, "limit", 25, "maximum results per provider")
	cmd.Flags().BoolVar(&useProviderKey, "use-provider-key", true, "use the provider API key stored in Everstack")
	cmd.Flags().StringVar(&baseURL, "base-url", "", "custom discovery base URL when --provider is set")
	return cmd
}

func newCustomCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "custom",
		Short: "Manage custom model registrations",
	}
	cmd.AddCommand(newCustomAddCmd())
	cmd.AddCommand(newCustomListCmd())
	cmd.AddCommand(newCustomGetCmd())
	cmd.AddCommand(newCustomUpdateCmd())
	cmd.AddCommand(newCustomDeleteCmd())
	return cmd
}

func newCustomAddCmd() *cobra.Command {
	var (
		displayName string
		metadata    map[string]string
		source      string
	)
	cmd := &cobra.Command{
		Use:   "add <provider> <model>",
		Short: "Add a custom model",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if source != "manual" && source != "discovered" {
				return fmt.Errorf("--source must be manual or discovered")
			}
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			resp, err := factory.ModelDiscovery().AddCustomModel(
				cmd.Context(),
				connect.NewRequest(&modeldiscoveryv1.AddCustomModelRequest{
					ProviderName:  args[0],
					ModelName:     args[1],
					DisplayName:   displayName,
					ModelMetadata: metadata,
					Source:        source,
				}),
			)
			if err != nil {
				return cmdutil.MapError(err)
			}
			out := customModelView(resp.Msg.GetModel())
			if handled, err := cmdutil.PrintStructured(cmd, out); handled || err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Added custom model %q for provider %q.\n", out.ModelName, out.ProviderName)
			return nil
		},
	}
	cmd.Flags().StringVar(&displayName, "display-name", "", "human-readable model name")
	cmd.Flags().StringToStringVar(&metadata, "metadata", nil, "model metadata as key=value")
	cmd.Flags().StringVar(&source, "source", "manual", "model source: manual or discovered")
	return cmd
}

func newCustomListCmd() *cobra.Command {
	var (
		provider   string
		activeOnly bool
	)
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List custom models",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			resp, err := factory.ModelDiscovery().ListCustomModels(
				cmd.Context(),
				connect.NewRequest(&modeldiscoveryv1.ListCustomModelsRequest{
					ProviderName: provider,
					ActiveOnly:   activeOnly,
				}),
			)
			if err != nil {
				return cmdutil.MapError(err)
			}
			items := make([]customModelOutput, 0, len(resp.Msg.GetModels()))
			for _, model := range resp.Msg.GetModels() {
				items = append(items, customModelView(model))
			}
			items, err = paginateItems(items)
			if err != nil {
				return err
			}
			if handled, err := cmdutil.PrintStructured(cmd, map[string]any{"models": items, "total_count": len(items)}); handled || err != nil {
				return err
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(items))
			for _, item := range items {
				rows = append(rows, []string{item.ID, item.ProviderName, item.ModelName, item.DisplayName, strconv.FormatBool(item.Active)})
			}
			printer.Table([]string{"ID", "PROVIDER", "MODEL", "DISPLAY NAME", "ACTIVE"}, rows)
			return nil
		},
	}
	cmd.Flags().StringVar(&provider, "provider", "", "filter by provider name")
	cmd.Flags().BoolVar(&activeOnly, "active-only", false, "show only active custom models")
	return cmd
}

func newCustomGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get <id>",
		Short: "Get a custom model",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			resp, err := factory.ModelDiscovery().GetCustomModel(
				cmd.Context(),
				connect.NewRequest(&modeldiscoveryv1.GetCustomModelRequest{Id: args[0]}),
			)
			if err != nil {
				return cmdutil.MapError(err)
			}
			out := customModelView(resp.Msg.GetModel())
			if handled, err := cmdutil.PrintStructured(cmd, out); handled || err != nil {
				return err
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			printer.Table(
				[]string{"ID", "PROVIDER", "MODEL", "DISPLAY NAME", "SOURCE", "ACTIVE"},
				[][]string{{out.ID, out.ProviderName, out.ModelName, out.DisplayName, out.Source, strconv.FormatBool(out.Active)}},
			)
			return nil
		},
	}
}

func newCustomUpdateCmd() *cobra.Command {
	var (
		displayName string
		metadata    map[string]string
		active      bool
	)
	cmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Update a custom model",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed("display-name") && !cmd.Flags().Changed("metadata") && !cmd.Flags().Changed("active") {
				return fmt.Errorf("provide at least one of --display-name, --metadata, or --active")
			}
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			currentResp, err := factory.ModelDiscovery().GetCustomModel(
				cmd.Context(),
				connect.NewRequest(&modeldiscoveryv1.GetCustomModelRequest{Id: args[0]}),
			)
			if err != nil {
				return cmdutil.MapError(err)
			}
			if !cmd.Flags().Changed("active") {
				active = currentResp.Msg.GetModel().GetIsActive()
			}
			if !cmd.Flags().Changed("metadata") {
				metadata = nil
			}
			resp, err := factory.ModelDiscovery().UpdateCustomModel(
				cmd.Context(),
				connect.NewRequest(&modeldiscoveryv1.UpdateCustomModelRequest{
					Id:            args[0],
					DisplayName:   displayName,
					ModelMetadata: metadata,
					IsActive:      active,
				}),
			)
			if err != nil {
				return cmdutil.MapError(err)
			}
			out := customModelView(resp.Msg.GetModel())
			if handled, err := cmdutil.PrintStructured(cmd, out); handled || err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Updated custom model %q.\n", out.ID)
			return nil
		},
	}
	cmd.Flags().StringVar(&displayName, "display-name", "", "human-readable model name")
	cmd.Flags().StringToStringVar(&metadata, "metadata", nil, "replacement model metadata as key=value")
	cmd.Flags().BoolVar(&active, "active", true, "set whether the custom model is active")
	return cmd
}

func newCustomDeleteCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "delete <id>",
		Aliases: []string{"remove"},
		Short:   "Delete a custom model",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmdutil.Confirm(cmd, fmt.Sprintf("Delete custom model %q?", args[0])) {
				return fmt.Errorf("custom model deletion cancelled")
			}
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			resp, err := factory.ModelDiscovery().DeleteCustomModel(
				cmd.Context(),
				connect.NewRequest(&modeldiscoveryv1.DeleteCustomModelRequest{Id: args[0]}),
			)
			if err != nil {
				return cmdutil.MapError(err)
			}
			out := map[string]any{"deleted": args[0], "success": resp.Msg.GetSuccess(), "message": resp.Msg.GetMessage()}
			if !resp.Msg.GetSuccess() {
				return fmt.Errorf("Everstack did not delete custom model %q: %s", args[0], resp.Msg.GetMessage())
			}
			if handled, err := cmdutil.PrintStructured(cmd, out); handled || err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Deleted custom model %q.\n", args[0])
			return nil
		},
	}
}

func newFactory(cmd *cobra.Command) (*client.Factory, error) {
	factory, _, err := cmdutil.NewFactory(cmd, cliruntime.Overrides{}, 0)
	return factory, err
}

func searchTargets(cmd *cobra.Command, factory *client.Factory, provider, baseURL string) ([]searchTarget, error) {
	if provider != "" {
		return []searchTarget{{provider: provider, baseURL: baseURL}}, nil
	}
	resp, err := factory.Providers().ListConfiguredProviders(
		cmd.Context(),
		connect.NewRequest(&providersv1.ListConfiguredProvidersRequest{ActiveOnly: true}),
	)
	if err != nil {
		return nil, cmdutil.MapError(err)
	}
	targets := make([]searchTarget, 0)
	for _, status := range resp.Msg.GetProviders() {
		if !status.GetIsConfigured() || !status.GetIsActive() || !status.GetCatalog().GetSupportsModelDiscovery() {
			continue
		}
		name := status.GetCatalog().GetName()
		if name == "" {
			name = status.GetConfiguration().GetProviderName()
		}
		targets = append(targets, searchTarget{provider: name, baseURL: status.GetConfiguration().GetCustomBaseUrl()})
	}
	if len(targets) == 0 {
		return nil, fmt.Errorf("no active configured provider supports model search; configure one or pass --provider")
	}
	sort.Slice(targets, func(i, j int) bool { return targets[i].provider < targets[j].provider })
	return targets, nil
}

func discoveredModelView(model *modeldiscoveryv1.DiscoveredModel) discoveredModelOutput {
	if model == nil {
		return discoveredModelOutput{}
	}
	return discoveredModelOutput{
		ID:            model.GetId(),
		Name:          model.GetName(),
		DisplayName:   model.GetDisplayName(),
		Provider:      model.GetProvider(),
		Description:   model.GetDescription(),
		Capabilities:  append([]string(nil), model.GetCapabilities()...),
		ContextLength: model.GetContextLength(),
		PricingInfo:   model.GetPricingInfo(),
		Metadata:      cloneMap(model.GetMetadata()),
	}
}

func customModelView(model *modeldiscoveryv1.CustomModel) customModelOutput {
	if model == nil {
		return customModelOutput{}
	}
	return customModelOutput{
		ID:           model.GetId(),
		ProviderName: model.GetProviderName(),
		ModelName:    model.GetModelName(),
		DisplayName:  model.GetDisplayName(),
		Metadata:     cloneMap(model.GetModelMetadata()),
		Source:       model.GetSource(),
		Active:       model.GetIsActive(),
		CreatedAt:    model.GetCreatedAt(),
		UpdatedAt:    model.GetUpdatedAt(),
	}
}

func paginateItems[T any](items []T) ([]T, error) {
	result := make([]T, 0, len(items))
	err := cmdutil.Paginate(modelListPageSize, func(limit, offset int32) ([]T, error) {
		start := int(offset)
		if start >= len(items) {
			return nil, nil
		}
		end := start + int(limit)
		if end > len(items) {
			end = len(items)
		}
		return items[start:end], nil
	}, func(item T) bool {
		result = append(result, item)
		return true
	})
	return result, err
}

func cloneMap(source map[string]string) map[string]string {
	if source == nil {
		return nil
	}
	cloned := make(map[string]string, len(source))
	for key, value := range source {
		cloned[key] = value
	}
	return cloned
}

func silenceSubcommands(parent *cobra.Command) {
	for _, sub := range parent.Commands() {
		sub.SilenceUsage = true
		sub.SilenceErrors = true
		silenceSubcommands(sub)
	}
}
