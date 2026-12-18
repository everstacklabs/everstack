// Package instances implements Everstack Cloud instance commands.
package instances

import (
	"errors"
	"fmt"
	"strings"

	"github.com/everstacklabs/everstack/internal/cli/cloudinstances"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	clicfg "github.com/everstacklabs/everstack/internal/cli/config"
	"github.com/everstacklabs/everstack/internal/cli/credentials"
	"github.com/everstacklabs/everstack/internal/cli/output"
	controlplanev1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/controlplane/v1"
	"github.com/spf13/cobra"
)

type instanceView struct {
	Slug   string `json:"slug" yaml:"slug"`
	Status string `json:"status" yaml:"status"`
	Region string `json:"region" yaml:"region"`
	URL    string `json:"url" yaml:"url"`
	Active bool   `json:"active" yaml:"active"`
}

// New creates the evs instances command group.
func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "instances",
		Short: "List and switch Everstack Cloud instances",
	}
	cmd.AddCommand(newListCmd(), newUseCmd())
	return cmd
}

func newListCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List Everstack Cloud instances",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			cfg, catalog, err := loadCatalog(cmd)
			if err != nil {
				return err
			}
			items := make([]instanceView, 0, len(catalog.Instances))
			activeURL := strings.TrimRight(cfg.ActiveCtx().APIURL, "/")
			for _, instance := range catalog.Instances {
				items = append(items, makeInstanceView(instance, activeURL))
			}
			data := map[string]any{"instances": items}
			switch printer.Format {
			case output.FormatJSON:
				return printer.JSON(data)
			case output.FormatYAML:
				return printer.YAML(data)
			}
			if len(items) == 0 {
				printer.Line("No Everstack Cloud instances found.")
				return nil
			}
			rows := make([][]string, 0, len(items))
			for _, item := range items {
				marker := ""
				if item.Active {
					marker = "*"
				}
				rows = append(rows, []string{marker, item.Slug, item.Status, item.Region, item.URL})
			}
			printer.Table([]string{"ACTIVE", "SLUG", "STATUS", "REGION", "URL"}, rows)
			return nil
		},
	}
	cmd.Flags().Bool("json", false, "output as JSON")
	return cmd
}

func newUseCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "use <slug|host>",
		Short: "Switch the active context to a running Everstack Cloud instance",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			selector := strings.TrimSpace(args[0])
			if selector == "" {
				return errors.New("provide an instance slug or host")
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			cfg, catalog, err := loadCatalog(cmd)
			if err != nil {
				return err
			}
			instance, err := catalog.Select(selector, cmd.InOrStdin(), cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			progress := cmdutil.StartProgress(cmd, "Checking instance access")
			who, err := catalog.Whoami(cmd.Context(), instance)
			progress.Stop()
			if err != nil {
				return err
			}
			active := cfg.ActiveCtx()
			active.APIURL = strings.TrimRight(instance.GetGatewayUrl(), "/")
			if who.OrgSlug != "" {
				active.OrgSlug = who.OrgSlug
			}
			cfg.SetContext(cfg.ActiveContext, active)
			if err := clicfg.Save(cfg); err != nil {
				return fmt.Errorf("save instance context: %w", err)
			}
			item := makeInstanceView(instance, active.APIURL)
			switch printer.Format {
			case output.FormatJSON:
				return printer.JSON(item)
			case output.FormatYAML:
				return printer.YAML(item)
			}
			printer.Line(fmt.Sprintf("Switched to %s (%s)", item.Slug, item.URL))
			cmdutil.Next(cmd, "status")
			return nil
		},
	}
}

func loadCatalog(cmd *cobra.Command) (*clicfg.Config, *cloudinstances.Catalog, error) {
	cfg, err := clicfg.Load()
	if err != nil {
		return nil, nil, err
	}
	token, err := credentials.Load(cfg.ActiveContext)
	if err != nil {
		return nil, nil, fmt.Errorf("load credentials: %w", err)
	}
	if token.AccessToken == "" || token.APIKey != "" {
		return nil, nil, errors.New("Run evs auth login first.")
	}
	// Only a token from Everstack Cloud login goes to the cloud. A token from
	// `evs auth login --api-url` belongs to that gateway, which may be
	// self-hosted, and is never sent anywhere else.
	if token.CloudURL == "" {
		return nil, nil, errors.New("This context is not signed in through Everstack Cloud. Run evs auth login without --api-url first.")
	}
	progress := cmdutil.StartProgress(cmd, "Loading cloud instances")
	defer progress.Stop()
	catalog, err := cloudinstances.List(cmd.Context(), token.CloudURL, token.AccessToken)
	return cfg, catalog, err
}

func makeInstanceView(instance *controlplanev1.GatewayInstance, activeURL string) instanceView {
	endpoint := instance.GetGatewayUrl()
	return instanceView{
		Slug:   instance.GetSlug(),
		Status: strings.ToLower(strings.TrimPrefix(instance.GetStatus().String(), "INSTANCE_STATUS_")),
		Region: instance.GetRegion(),
		URL:    endpoint,
		Active: activeURL != "" && activeURL == strings.TrimRight(endpoint, "/"),
	}
}
