// Package cmdutil provides shared command plumbing for the Everstack CLI.
package cmdutil

import (
	"fmt"
	"time"

	"github.com/everstacklabs/everstack/internal/cli/client"
	clicfg "github.com/everstacklabs/everstack/internal/cli/config"
	"github.com/everstacklabs/everstack/internal/cli/output"
	cliruntime "github.com/everstacklabs/everstack/internal/cli/runtime"
	"github.com/spf13/cobra"
)

const (
	flagAPIURL   = "api-url"
	flagAPIKey   = "api-key"
	flagTenantID = "tenant-id"
	flagOutput   = "output"
	flagYes      = "yes"
	flagNoColor  = "no-color"
)

// AddGlobalFlags registers the flags shared by user-facing commands.
func AddGlobalFlags(root *cobra.Command) {
	flags := root.PersistentFlags()
	flags.String(flagAPIURL, "", "API base URL (env: EVS_API_URL; default: active context)")
	flags.String(flagAPIKey, "", "API key override (env: EVS_API_KEY; default: active login)")
	flags.String(flagTenantID, "", "tenant ID override (env: EVS_TENANT_ID)")
	flags.StringP(flagOutput, "o", "", "output format: table, json, or yaml (env: EVS_OUTPUT)")
	flags.Bool(flagYes, false, "skip confirmation prompts")
	flags.Bool(flagNoColor, false, "disable color output")
}

// Resolve combines explicit command overrides with root flags, environment
// variables, and the active login.
func Resolve(cmd *cobra.Command, overrides cliruntime.Overrides) (cliruntime.Session, error) {
	overrides.APIURL = firstNonEmpty(overrides.APIURL, rootString(cmd, flagAPIURL))
	overrides.APIKey = firstNonEmpty(overrides.APIKey, rootString(cmd, flagAPIKey))
	overrides.TenantID = firstNonEmpty(overrides.TenantID, rootString(cmd, flagTenantID))
	return cliruntime.Resolve(overrides)
}

// NewFactory resolves connection state and returns an authenticated client
// factory together with the resolved session used to build it.
func NewFactory(cmd *cobra.Command, overrides cliruntime.Overrides, timeout time.Duration) (*client.Factory, cliruntime.Session, error) {
	resolved, err := Resolve(cmd, overrides)
	if err != nil {
		return nil, cliruntime.Session{}, err
	}
	factory := client.New(client.Options{
		UnaryInterceptor:  requestProgress(cmd),
		APIURL:            resolved.APIURL,
		AccessToken:       resolved.AccessToken,
		AccessTokenSource: resolved.AccessTokenSource,
		APIKey:            resolved.APIKey,
		OrgID:             resolved.OrgID,
		TenantID:          resolved.TenantID,
		Timeout:           timeout,
	})
	return factory, resolved, nil
}

// Printer returns an output printer configured from the root output flag,
// environment, or active context. A true local --json flag takes precedence
// as a compatibility alias for --output json.
func Printer(cmd *cobra.Command) (*output.Printer, error) {
	formatName := rootString(cmd, flagOutput)
	if flag := cmd.Flag("json"); flag != nil && flag.Changed {
		jsonOutput, err := cmd.Flags().GetBool("json")
		if err != nil {
			return nil, err
		}
		if jsonOutput {
			formatName = string(output.FormatJSON)
		}
	}

	cfg, err := clicfg.Load()
	if err != nil {
		return nil, err
	}
	resolved := clicfg.Resolve(cfg, "", "", "", formatName, "")
	format, err := output.ParseFormat(resolved.Output)
	if err != nil {
		return nil, err
	}
	printer := output.NewPrinter(format, false)
	printer.Out = cmd.OutOrStdout()
	return printer, nil
}

// PrintStructured writes JSON or YAML output when a structured format is
// selected. It reports false for table output so the caller can keep its
// existing human-readable rendering.
func PrintStructured(cmd *cobra.Command, value interface{}) (bool, error) {
	printer, err := Printer(cmd)
	if err != nil {
		return true, err
	}
	switch printer.Format {
	case output.FormatJSON:
		return true, printer.JSON(value)
	case output.FormatYAML:
		return true, printer.YAML(value)
	default:
		return false, nil
	}
}

// MapError converts an API error into the standard CLI form.
func MapError(err error) error {
	return client.MapError(err)
}

// OutputFlagSet reports whether -o/--output was given on the command line,
// as opposed to coming from the context or EVS_OUTPUT.
func OutputFlagSet(cmd *cobra.Command) bool {
	if cmd == nil || cmd.Root() == nil {
		return false
	}
	flag := cmd.Root().PersistentFlags().Lookup(flagOutput)
	return flag != nil && flag.Changed
}

// Paginate visits items in fixed-size pages until the server returns a short
// page or visit returns false.
func Paginate[T any](pageSize int32, fetch func(limit, offset int32) ([]T, error), visit func(T) bool) error {
	if pageSize <= 0 {
		return fmt.Errorf("page size must be greater than zero")
	}
	for offset := int32(0); ; offset += pageSize {
		page, err := fetch(pageSize, offset)
		if err != nil {
			return MapError(err)
		}
		for _, item := range page {
			if !visit(item) {
				return nil
			}
		}
		if len(page) < int(pageSize) {
			return nil
		}
	}
}

// Confirm asks for destructive-action confirmation unless --yes was set.
func Confirm(cmd *cobra.Command, prompt string) bool {
	yes := rootBool(cmd, flagYes)
	return output.Confirm(prompt, yes)
}

// NoColor reports whether color output was disabled for this invocation.
func NoColor(cmd *cobra.Command) bool {
	return rootBool(cmd, flagNoColor)
}

func rootString(cmd *cobra.Command, name string) string {
	if cmd == nil || cmd.Root() == nil {
		return ""
	}
	value, err := cmd.Root().PersistentFlags().GetString(name)
	if err != nil {
		return ""
	}
	return value
}

func rootBool(cmd *cobra.Command, name string) bool {
	if cmd == nil || cmd.Root() == nil {
		return false
	}
	value, err := cmd.Root().PersistentFlags().GetBool(name)
	return err == nil && value
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// ExitCodeError ends the process with Code without printing anything more:
// the command has already shown what happened (for example the output of a
// remote command that failed).
type ExitCodeError struct{ Code int }

func (e *ExitCodeError) Error() string { return fmt.Sprintf("exit status %d", e.Code) }
