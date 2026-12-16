// Package providers implements provider configuration commands for the Everstack CLI.
package providers

import (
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
	providersv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/providers/v1"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

const (
	listPageSize = int32(100)
	maxSecretLen = 64 * 1024
)

type providerStatusOutput struct {
	ID                    string            `json:"id,omitempty" yaml:"id,omitempty"`
	Name                  string            `json:"name" yaml:"name"`
	DisplayName           string            `json:"display_name,omitempty" yaml:"display_name,omitempty"`
	Status                string            `json:"status" yaml:"status"`
	Configured            bool              `json:"configured" yaml:"configured"`
	Active                bool              `json:"active" yaml:"active"`
	EnabledModels         []string          `json:"enabled_models,omitempty" yaml:"enabled_models,omitempty"`
	ConfiguredModelsCount int32             `json:"configured_models_count" yaml:"configured_models_count"`
	AvailableModelsCount  int32             `json:"available_models_count" yaml:"available_models_count"`
	CustomBaseURL         string            `json:"custom_base_url,omitempty" yaml:"custom_base_url,omitempty"`
	CustomSettings        map[string]string `json:"custom_settings,omitempty" yaml:"custom_settings,omitempty"`
}

type providerCatalogOutput struct {
	Name                   string   `json:"name" yaml:"name"`
	DisplayName            string   `json:"display_name,omitempty" yaml:"display_name,omitempty"`
	Type                   string   `json:"type,omitempty" yaml:"type,omitempty"`
	Description            string   `json:"description,omitempty" yaml:"description,omitempty"`
	BaseURL                string   `json:"base_url,omitempty" yaml:"base_url,omitempty"`
	SupportsModelDiscovery bool     `json:"supports_model_discovery" yaml:"supports_model_discovery"`
	Models                 []string `json:"models,omitempty" yaml:"models,omitempty"`
	Capabilities           []string `json:"capabilities,omitempty" yaml:"capabilities,omitempty"`
}

type configureOutput struct {
	Provider      providerStatusOutput `json:"provider" yaml:"provider"`
	SyncTriggered bool                 `json:"sync_triggered" yaml:"sync_triggered"`
}

type removeOutput struct {
	Removed       string `json:"removed" yaml:"removed"`
	Success       bool   `json:"success" yaml:"success"`
	Message       string `json:"message,omitempty" yaml:"message,omitempty"`
	SyncTriggered bool   `json:"sync_triggered" yaml:"sync_triggered"`
}

// New creates the `evs providers` command group.
func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "providers",
		Short: "Configure AI providers for Everstack",
		Long:  "List and configure the AI providers Everstack can use to route models.",
	}
	cmd.AddCommand(newListCmd())
	cmd.AddCommand(newCatalogCmd())
	cmd.AddCommand(newAddCmd())
	cmd.AddCommand(newUpdateCmd())
	cmd.AddCommand(newRemoveCmd())
	silenceSubcommands(cmd)
	return cmd
}

func newListCmd() *cobra.Command {
	var (
		activeOnly bool
		showAll    bool
	)
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List configured providers and their status",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			resp, err := factory.Providers().ListConfiguredProviders(
				cmd.Context(),
				connect.NewRequest(&providersv1.ListConfiguredProvidersRequest{ActiveOnly: activeOnly}),
			)
			if err != nil {
				return cmdutil.MapError(err)
			}
			items := make([]providerStatusOutput, 0, len(resp.Msg.GetProviders()))
			for _, status := range resp.Msg.GetProviders() {
				if !showAll && !status.GetIsConfigured() {
					continue
				}
				items = append(items, providerStatusView(status))
			}
			items, err = paginateItems(items)
			if err != nil {
				return err
			}
			if handled, err := cmdutil.PrintStructured(cmd, map[string]any{"providers": items}); handled || err != nil {
				return err
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			if len(items) == 0 {
				if showAll {
					fmt.Fprintln(cmd.OutOrStdout(), "No providers available.")
				} else {
					fmt.Fprintln(cmd.OutOrStdout(), "No configured providers. Add one with `evs providers add <name>`.")
				}
				return nil
			}
			rows := make([][]string, 0, len(items))
			for _, item := range items {
				rows = append(rows, []string{
					item.Name,
					item.ID,
					item.Status,
					strconv.FormatBool(item.Active),
					strings.Join(item.EnabledModels, ", "),
				})
			}
			printer.Table([]string{"NAME", "ID", "STATUS", "ACTIVE", "MODELS"}, rows)
			return nil
		},
	}
	cmd.Flags().BoolVar(&activeOnly, "active-only", false, "show only active providers")
	cmd.Flags().BoolVar(&showAll, "all", false, "include unconfigured providers")
	return cmd
}

func newCatalogCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "catalog",
		Short: "List provider types available in Everstack",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			resp, err := factory.Providers().ListProviderCatalog(
				cmd.Context(),
				connect.NewRequest(&providersv1.ListProviderCatalogRequest{}),
			)
			if err != nil {
				return cmdutil.MapError(err)
			}
			items := make([]providerCatalogOutput, 0, len(resp.Msg.GetProviders()))
			for _, provider := range resp.Msg.GetProviders() {
				items = append(items, providerCatalogView(provider))
			}
			items, err = paginateItems(items)
			if err != nil {
				return err
			}
			if handled, err := cmdutil.PrintStructured(cmd, map[string]any{"providers": items}); handled || err != nil {
				return err
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(items))
			for _, item := range items {
				rows = append(rows, []string{
					item.Name,
					item.Type,
					strconv.FormatBool(item.SupportsModelDiscovery),
					strings.Join(item.Models, ", "),
				})
			}
			printer.Table([]string{"NAME", "TYPE", "MODEL SEARCH", "MODELS"}, rows)
			return nil
		},
	}
}

func newAddCmd() *cobra.Command {
	var (
		models    []string
		baseURL   string
		settings  map[string]string
		keyName   string
		keyWeight int32
	)
	cmd := &cobra.Command{
		Use:   "add <provider>",
		Short: "Configure a provider using an API key from stdin or a secure prompt",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(models) == 0 {
				return fmt.Errorf("at least one --model is required; run `evs providers catalog` to see available models")
			}
			apiKey, err := readAPIKey(cmd, true)
			if err != nil {
				return err
			}
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			resp, err := factory.Providers().ConfigureProvider(
				cmd.Context(),
				connect.NewRequest(&providersv1.ConfigureProviderRequest{
					ProviderName:   args[0],
					ApiKey:         apiKey,
					EnabledModels:  models,
					CustomBaseUrl:  baseURL,
					CustomSettings: settings,
					ApiKeyName:     keyName,
					ApiKeyWeight:   keyWeight,
				}),
			)
			if err != nil {
				return redactError(err, apiKey)
			}
			out := configureOutput{
				Provider:      providerStatusView(resp.Msg.GetProvider()),
				SyncTriggered: resp.Msg.GetSyncTriggered(),
			}
			if handled, err := cmdutil.PrintStructured(cmd, out); handled || err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Configured provider %q with %d model(s).\n", out.Provider.Name, len(out.Provider.EnabledModels))
			cmdutil.Next(cmd, "models", "list")
			return nil
		},
	}
	cmd.Flags().StringSliceVar(&models, "model", nil, "model to enable (repeat for multiple models)")
	cmd.Flags().StringVar(&baseURL, "base-url", "", "custom provider base URL")
	cmd.Flags().StringToStringVar(&settings, "setting", nil, "custom setting as key=value (repeat for multiple settings)")
	cmd.Flags().StringVar(&keyName, "key-name", "", "name for the provider API key")
	cmd.Flags().Int32Var(&keyWeight, "key-weight", 1, "load-balancing weight for the provider API key")
	return cmd
}

func newUpdateCmd() *cobra.Command {
	var (
		models     []string
		baseURL    string
		settings   map[string]string
		active     bool
		replaceKey bool
		keyName    string
		keyWeight  int32
	)
	cmd := &cobra.Command{
		Use:   "update <id|name>",
		Short: "Update a configured provider",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			current, err := findConfiguredProvider(cmd, factory, args[0])
			if err != nil {
				return err
			}
			config := current.GetConfiguration()
			if !cmd.Flags().Changed("model") {
				models = append([]string(nil), config.GetEnabledModels()...)
			}
			if len(models) == 0 {
				return fmt.Errorf("at least one --model is required")
			}
			if !cmd.Flags().Changed("base-url") {
				baseURL = config.GetCustomBaseUrl()
			}
			if !cmd.Flags().Changed("setting") {
				settings = cloneMap(config.GetCustomSettings())
			}
			apiKey := ""
			if replaceKey {
				apiKey, err = readAPIKey(cmd, true)
				if err != nil {
					return err
				}
			}
			resp, err := factory.Providers().ConfigureProvider(
				cmd.Context(),
				connect.NewRequest(&providersv1.ConfigureProviderRequest{
					ProviderName:   providerName(current),
					ApiKey:         apiKey,
					EnabledModels:  models,
					CustomBaseUrl:  baseURL,
					CustomSettings: settings,
					ApiKeyName:     keyName,
					ApiKeyWeight:   keyWeight,
				}),
			)
			if err != nil {
				return redactError(err, apiKey)
			}
			desiredActive := current.GetIsActive()
			if cmd.Flags().Changed("active") {
				desiredActive = active
			}
			updated := resp.Msg.GetProvider()
			if !desiredActive {
				toggleResp, toggleErr := factory.Providers().ToggleProvider(
					cmd.Context(),
					connect.NewRequest(&providersv1.ToggleProviderRequest{
						ProviderName: providerName(current),
						IsActive:     false,
					}),
				)
				if toggleErr != nil {
					return cmdutil.MapError(toggleErr)
				}
				updated = toggleResp.Msg.GetProvider()
			}
			out := configureOutput{Provider: providerStatusView(updated), SyncTriggered: resp.Msg.GetSyncTriggered()}
			if handled, err := cmdutil.PrintStructured(cmd, out); handled || err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Updated provider %q.\n", out.Provider.Name)
			return nil
		},
	}
	cmd.Flags().StringSliceVar(&models, "model", nil, "replacement set of enabled models")
	cmd.Flags().StringVar(&baseURL, "base-url", "", "custom provider base URL")
	cmd.Flags().StringToStringVar(&settings, "setting", nil, "replacement custom setting as key=value")
	cmd.Flags().BoolVar(&active, "active", true, "set whether the provider is active")
	cmd.Flags().BoolVar(&replaceKey, "replace-key", false, "read and replace the API key from stdin or a secure prompt")
	cmd.Flags().StringVar(&keyName, "key-name", "", "name for the replacement provider API key")
	cmd.Flags().Int32Var(&keyWeight, "key-weight", 1, "load-balancing weight for the replacement provider API key")
	return cmd
}

func newRemoveCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "remove <id|name>",
		Aliases: []string{"delete"},
		Short:   "Remove a provider configuration",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			current, err := findConfiguredProvider(cmd, factory, args[0])
			if err != nil {
				return err
			}
			name := providerName(current)
			if !cmdutil.Confirm(cmd, fmt.Sprintf("Remove provider %q?", name)) {
				return fmt.Errorf("provider removal cancelled")
			}
			resp, err := factory.Providers().DeleteProviderConfiguration(
				cmd.Context(),
				connect.NewRequest(&providersv1.DeleteProviderConfigurationRequest{ProviderName: name}),
			)
			if err != nil {
				return cmdutil.MapError(err)
			}
			out := removeOutput{
				Removed:       name,
				Success:       resp.Msg.GetSuccess(),
				Message:       resp.Msg.GetMessage(),
				SyncTriggered: resp.Msg.GetSyncTriggered(),
			}
			if !out.Success {
				return fmt.Errorf("Everstack did not remove provider %q: %s", name, out.Message)
			}
			if handled, err := cmdutil.PrintStructured(cmd, out); handled || err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Removed provider %q.\n", name)
			return nil
		},
	}
}

func newFactory(cmd *cobra.Command) (*client.Factory, error) {
	factory, _, err := cmdutil.NewFactory(cmd, cliruntime.Overrides{}, 0)
	return factory, err
}

func findConfiguredProvider(cmd *cobra.Command, factory *client.Factory, ref string) (*providersv1.ProviderStatus, error) {
	resp, err := factory.Providers().ListConfiguredProviders(
		cmd.Context(),
		connect.NewRequest(&providersv1.ListConfiguredProvidersRequest{}),
	)
	if err != nil {
		return nil, cmdutil.MapError(err)
	}
	for _, status := range resp.Msg.GetProviders() {
		config := status.GetConfiguration()
		if config == nil {
			continue
		}
		if config.GetId() == ref || config.GetProviderName() == ref || status.GetCatalog().GetName() == ref {
			return status, nil
		}
	}
	return nil, fmt.Errorf("configured provider %q not found; run `evs providers list` to see configured providers", ref)
}

func providerStatusView(status *providersv1.ProviderStatus) providerStatusOutput {
	if status == nil {
		return providerStatusOutput{}
	}
	catalog := status.GetCatalog()
	config := status.GetConfiguration()
	name := catalog.GetName()
	if name == "" {
		name = config.GetProviderName()
	}
	state := status.GetCatalogStatus()
	if state == "" {
		switch {
		case status.GetIsActive():
			state = "active"
		case status.GetIsConfigured():
			state = "inactive"
		default:
			state = "available"
		}
	}
	return providerStatusOutput{
		ID:                    config.GetId(),
		Name:                  name,
		DisplayName:           catalog.GetDisplayName(),
		Status:                state,
		Configured:            status.GetIsConfigured(),
		Active:                status.GetIsActive(),
		EnabledModels:         append([]string(nil), config.GetEnabledModels()...),
		ConfiguredModelsCount: status.GetConfiguredModelsCount(),
		AvailableModelsCount:  status.GetAvailableModelsCount(),
		CustomBaseURL:         config.GetCustomBaseUrl(),
		CustomSettings:        cloneMap(config.GetCustomSettings()),
	}
}

func providerCatalogView(provider *providersv1.ProviderCatalogEntry) providerCatalogOutput {
	if provider == nil {
		return providerCatalogOutput{}
	}
	models := make([]string, 0, len(provider.GetModels()))
	for _, model := range provider.GetModels() {
		models = append(models, model.GetName())
	}
	sort.Strings(models)
	return providerCatalogOutput{
		Name:                   provider.GetName(),
		DisplayName:            provider.GetDisplayName(),
		Type:                   provider.GetProviderType(),
		Description:            provider.GetDescription(),
		BaseURL:                provider.GetBaseUrl(),
		SupportsModelDiscovery: provider.GetSupportsModelDiscovery(),
		Models:                 models,
		Capabilities:           capabilityNames(provider.GetCapabilities()),
	}
}

func capabilityNames(capabilities *providersv1.ProviderCapabilities) []string {
	if capabilities == nil {
		return nil
	}
	checks := []struct {
		name    string
		enabled bool
	}{
		{"chat", capabilities.GetChat()},
		{"completions", capabilities.GetCompletions()},
		{"embeddings", capabilities.GetEmbeddings()},
		{"function_calling", capabilities.GetFunctionCalling()},
		{"vision", capabilities.GetVision()},
		{"streaming", capabilities.GetStreaming()},
		{"fine_tuning", capabilities.GetFineTuning()},
		{"assistants", capabilities.GetAssistants()},
	}
	names := make([]string, 0, len(checks))
	for _, check := range checks {
		if check.enabled {
			names = append(names, check.name)
		}
	}
	return names
}

func providerName(status *providersv1.ProviderStatus) string {
	if status.GetConfiguration().GetProviderName() != "" {
		return status.GetConfiguration().GetProviderName()
	}
	return status.GetCatalog().GetName()
}

func readAPIKey(cmd *cobra.Command, required bool) (string, error) {
	input := cmd.InOrStdin()
	if file, ok := input.(*os.File); ok && term.IsTerminal(int(file.Fd())) {
		fmt.Fprint(cmd.ErrOrStderr(), "Provider API key: ")
		secret, err := term.ReadPassword(int(file.Fd()))
		fmt.Fprintln(cmd.ErrOrStderr())
		if err != nil {
			return "", fmt.Errorf("read provider API key: %w", err)
		}
		key := strings.TrimSpace(string(secret))
		if required && key == "" {
			return "", fmt.Errorf("provider API key is required")
		}
		return key, nil
	}

	secret, err := io.ReadAll(io.LimitReader(input, maxSecretLen+1))
	if err != nil {
		return "", fmt.Errorf("read provider API key from stdin: %w", err)
	}
	if len(secret) > maxSecretLen {
		return "", fmt.Errorf("provider API key from stdin is too long")
	}
	key := strings.TrimSpace(string(secret))
	if required && key == "" {
		return "", fmt.Errorf("provider API key is required on stdin")
	}
	return key, nil
}

func redactError(err error, secrets ...string) error {
	mapped := cmdutil.MapError(err)
	message := mapped.Error()
	for _, secret := range secrets {
		if secret != "" {
			message = strings.ReplaceAll(message, secret, "[REDACTED]")
		}
	}
	return errors.New(message)
}

func paginateItems[T any](items []T) ([]T, error) {
	result := make([]T, 0, len(items))
	err := cmdutil.Paginate(listPageSize, func(limit, offset int32) ([]T, error) {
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
