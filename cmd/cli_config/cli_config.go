package cliconfig

import (
	"fmt"
	"strings"

	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	"github.com/everstacklabs/everstack/internal/cli/config"
	"github.com/everstacklabs/everstack/internal/cli/output"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

// New returns the `evs config` command group.
func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Manage CLI configuration and profiles",
	}
	cmd.AddCommand(newSetCmd())
	cmd.AddCommand(newGetCmd())
	cmd.AddCommand(newListCmd())
	cmd.AddCommand(newUseContextCmd())
	cmd.AddCommand(newCurrentContextCmd())
	return cmd
}

func newSetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "set <key> <value>",
		Short: "Set a config value in the active profile",
		Example: `  evs config set api_url https://auth.everstack.ai
  evs config set org myorg
  evs config set output json`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			key, value := args[0], args[1]
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			ctx := cfg.ActiveCtx()
			if err := applyKey(&ctx, key, value); err != nil {
				return err
			}
			cfg.SetContext(cfg.ActiveContext, ctx)
			printer, err := saveConfig(cmd, cfg)
			if err != nil {
				return err
			}
			if printer.Format == output.FormatJSON || printer.Format == output.FormatYAML {
				return writeChange(printer, map[string]string{"key": key, "value": value, "context": cfg.ActiveContext})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Set %s = %s (context: %s)\n", key, value, cfg.ActiveContext)
			return nil
		},
	}
}

func newGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get <key>",
		Short: "Get a config value from the active profile",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			ctx := cfg.ActiveCtx()
			val, err := readKey(ctx, args[0])
			if err != nil {
				return err
			}
			if handled, err := cmdutil.PrintStructured(cmd, map[string]string{"key": args[0], "value": val, "context": cfg.ActiveContext}); handled {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), val)
			return nil
		},
	}
}

func newListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "Show the active profile configuration",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			resolved := config.Resolve(cfg, "", "", "", "", "")
			out := contextView(cfg.ActiveContext, resolved)
			if handled, err := cmdutil.PrintStructured(cmd, out); handled {
				return err
			}
			return yaml.NewEncoder(cmd.OutOrStdout()).Encode(out)
		},
	}
}

func newUseContextCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "use-context <name>",
		Short: "Switch the active profile/context",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			// Create the context if it doesn't exist.
			if _, ok := cfg.Contexts[name]; !ok {
				cfg.SetContext(name, config.Context{})
			}
			cfg.ActiveContext = name
			printer, err := saveConfig(cmd, cfg)
			if err != nil {
				return err
			}
			if printer.Format == output.FormatJSON || printer.Format == output.FormatYAML {
				return writeChange(printer, map[string]string{"context": name})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Switched to context %q\n", name)
			return nil
		},
	}
}

func newCurrentContextCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "current-context",
		Short: "Show the active context name and summary",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			resolved := config.Resolve(cfg, "", "", "", "", "")
			if handled, err := cmdutil.PrintStructured(cmd, contextView(cfg.ActiveContext, resolved)); handled {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Context:   %s\nAPI URL:   %s\nOrg:       %s\nWorkspace: %s\nOutput:    %s\n",
				cfg.ActiveContext, resolved.APIURL, resolved.OrgSlug, resolved.Workspace, resolved.Output)
			return nil
		},
	}
}

func applyKey(ctx *config.Context, key, value string) error {
	switch strings.ToLower(key) {
	case "api_url", "api-url":
		ctx.APIURL = value
	case "org", "org_slug":
		ctx.OrgSlug = value
	case "workspace":
		ctx.Workspace = value
	case "output":
		if _, err := output.ParseFormat(value); err != nil {
			return err
		}
		ctx.Output = value
	case "transport":
		ctx.Transport = value
	default:
		return fmt.Errorf("unknown config key %q; valid: api_url, org, workspace, output, transport", key)
	}
	return nil
}

func readKey(ctx config.Context, key string) (string, error) {
	switch strings.ToLower(key) {
	case "api_url", "api-url":
		return ctx.APIURL, nil
	case "org", "org_slug":
		return ctx.OrgSlug, nil
	case "workspace":
		return ctx.Workspace, nil
	case "output":
		return ctx.Output, nil
	case "transport":
		return ctx.Transport, nil
	default:
		return "", fmt.Errorf("unknown config key %q; valid: api_url, org, workspace, output, transport", key)
	}
}

func contextView(name string, resolved config.Resolved) map[string]string {
	return map[string]string{"context": name, "api_url": resolved.APIURL, "org": resolved.OrgSlug, "workspace": resolved.Workspace, "output": resolved.Output, "transport": resolved.Transport}
}

// Use the original output format even if this command switched contexts.
func writeChange(p *output.Printer, value map[string]string) error {
	if p.Format == output.FormatJSON {
		return p.JSON(value)
	}
	return p.YAML(value)
}

// Resolve the original format before saving. A broken profile default must
// not prevent the user from correcting it or switching to a working profile.
func saveConfig(cmd *cobra.Command, cfg *config.Config) (*output.Printer, error) {
	printer, err := cmdutil.Printer(cmd)
	if err != nil {
		if cmdutil.OutputFlagSet(cmd) {
			return nil, err
		}
		printer = output.NewPrinter(output.FormatTable, false)
	}
	return printer, config.Save(cfg)
}
