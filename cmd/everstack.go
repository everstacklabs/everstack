package cmd

import (
	_ "embed"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	agentscmd "github.com/everstacklabs/everstack/cmd/agents"
	alertscmd "github.com/everstacklabs/everstack/cmd/alerts"
	api "github.com/everstacklabs/everstack/cmd/api"
	"github.com/everstacklabs/everstack/cmd/auth"
	"github.com/everstacklabs/everstack/cmd/backfill"
	"github.com/everstacklabs/everstack/cmd/build"
	"github.com/everstacklabs/everstack/cmd/channels"
	chatcmd "github.com/everstacklabs/everstack/cmd/chat"
	cliconfig "github.com/everstacklabs/everstack/cmd/cli_config"
	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
	"github.com/everstacklabs/everstack/cmd/database"
	datasetscmd "github.com/everstacklabs/everstack/cmd/datasets"
	"github.com/everstacklabs/everstack/cmd/doctor"
	evalscmd "github.com/everstacklabs/everstack/cmd/evals"
	functionscmd "github.com/everstacklabs/everstack/cmd/functions"
	"github.com/everstacklabs/everstack/cmd/instances"
	issuescmd "github.com/everstacklabs/everstack/cmd/issues"
	keyscmd "github.com/everstacklabs/everstack/cmd/keys"
	logscmd "github.com/everstacklabs/everstack/cmd/logs"
	mcpcmd "github.com/everstacklabs/everstack/cmd/mcp"
	"github.com/everstacklabs/everstack/cmd/memory"
	"github.com/everstacklabs/everstack/cmd/migrate"
	"github.com/everstacklabs/everstack/cmd/models"
	orgcmd "github.com/everstacklabs/everstack/cmd/org"
	"github.com/everstacklabs/everstack/cmd/otel"
	"github.com/everstacklabs/everstack/cmd/playground"
	promptscmd "github.com/everstacklabs/everstack/cmd/prompts"
	"github.com/everstacklabs/everstack/cmd/providers"
	"github.com/everstacklabs/everstack/cmd/sandbox"
	"github.com/everstacklabs/everstack/cmd/serve"
	"github.com/everstacklabs/everstack/cmd/sites"
	"github.com/everstacklabs/everstack/cmd/status"
	"github.com/everstacklabs/everstack/cmd/storage"
	tracescmd "github.com/everstacklabs/everstack/cmd/traces"
	updatecmd "github.com/everstacklabs/everstack/cmd/update"
	"github.com/everstacklabs/everstack/cmd/version"
	workflowscmd "github.com/everstacklabs/everstack/cmd/workflows"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	"github.com/everstacklabs/everstack/internal/edition"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	servicescfg "github.com/everstacklabs/everstack/internal/services/config"
	"github.com/everstacklabs/everstack/internal/updatecheck"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"golang.org/x/term"
)

var (
	configFiles   []string
	noUpdateCheck bool

	stderrIsTerminal = func(writer io.Writer) bool {
		file, ok := writer.(*os.File)
		return ok && term.IsTerminal(int(file.Fd()))
	}
	updateEdition          = edition.Current
	updateReleaseVersion   = build.ReleaseVersion
	updateExecutable       = os.Executable
	updateEvalSymlinks     = filepath.EvalSymlinks
	startUpdateCheck       = updatecheck.Start
	shouldStartUpdateCheck = shouldCheckForUpdates

	//go:embed config/gateway/defaults/server.yaml
	serverDefaults []byte

	// Catalog files embedded in binary for production use
	// Source of truth is model-catalog/ (loaded from filesystem in dev, embedded in production)
	// Build process should copy model-catalog/*.yaml to cmd/config/gateway/defaults/ before building
	//go:embed config/gateway/defaults/models.yaml
	modelsDefaults []byte

	// Catalog files embedded in binary for production use
	// Source of truth is model-catalog/ (loaded from filesystem in dev, embedded in production)
	// Build process should copy model-catalog/*.yaml to cmd/config/gateway/defaults/ before building
	//go:embed config/gateway/defaults/providers.yaml
	providersDefaults []byte

	//go:embed config/gateway/defaults/guardrails.yaml
	guardrailsDefaults []byte

	//go:embed config/gateway/defaults/alerts.yaml
	alertsDefaults []byte

	//go:embed config/gateway/defaults/agents.yaml
	agentsDefaults []byte

	// Platform services configuration (license, auth, etc.)
	// This is the single source of truth for cloud service URLs
	// Located at cmd/config/default.yaml
	//go:embed config/default.yaml
	servicesDefaults []byte
)

func New(out io.Writer, in io.Reader, args []string, server chan<- *serve.Server) *cobra.Command {
	var automaticUpdateCheck *updatecheck.Check
	rootCmd := &cobra.Command{
		Use:   "evs",
		Short: "Command line for Everstack",
		Long: `evs is the command line for Everstack. Deploy agents, functions and sites,
call models, and inspect traces, logs and evaluations from your terminal.

Get started:
  evs login              Sign in to your Everstack account
  evs status             Check your account and setup
  evs init my-agent      Create an agent project
  evs deploy my-agent    Deploy it`,
		Version: build.Version(),
	}
	rootCmd.SetVersionTemplate("{{.Version}}\n")
	// main prints the returned error exactly once (see ReportError). Letting
	// cobra print it too showed every unsilenced error twice.
	rootCmd.SilenceErrors = true
	cmdutil.AddGlobalFlags(rootCmd)

	rootCmd.PersistentPreRun = func(cmd *cobra.Command, _ []string) {
		// Flags and arguments are parsed and validated before this hook, so a
		// mistake there still prints usage. An error from the command itself
		// is not a usage mistake and must not dump the help text.
		cmd.SilenceUsage = true
		if cmd.Name() == "__complete" || cmd.Name() == "__completeNoDesc" {
			cmd.SetErr(io.Discard)
			return
		}
		if shouldStartUpdateCheck(cmd) {
			releaseVersion, _ := updateReleaseVersion()
			automaticUpdateCheck = startUpdateCheck(releaseVersion)
		}
	}
	rootCmd.PersistentPostRun = func(cmd *cobra.Command, _ []string) {
		if automaticUpdateCheck == nil {
			return
		}
		hint := automaticUpdateCheck.Hint(2 * time.Second)
		if hint == "" {
			return
		}
		upgradeCommand := "curl -fsSL https://get.everstack.ai/install.sh | bash"
		if path, err := updateExecutable(); err == nil {
			if resolved, resolveErr := updateEvalSymlinks(path); resolveErr == nil {
				upgradeCommand = updatecheck.UpgradeCommand(resolved)
			}
		}
		fmt.Fprintf(cmd.ErrOrStderr(), "\n%s\nTo update, run: %s\n", hint, upgradeCommand)
	}

	viper.AutomaticEnv()
	viper.SetEnvPrefix("EVS")
	viper.SetEnvKeyReplacer(strings.NewReplacer("-", "_"))
	viper.SetConfigType("yaml")

	cobra.OnInitialize(initConfig, initDefaults)

	rootCmd.PersistentFlags().StringArrayVar(&configFiles, "config", nil, "server config file, for evs serve and evs migrate")
	rootCmd.PersistentFlags().BoolVar(&noUpdateCheck, "no-update-check", false, "disable automatic update checks (env: EVS_NO_UPDATE_CHECK)")

	// Set embedded services defaults (security policies, activation, etc.)
	servicescfg.SetEmbeddedDefaults(servicesDefaults)

	// Create embedded defaults from the go:embed data
	embeddedDefaults := &serve.EmbeddedDefaults{
		Server:     serverDefaults,
		Models:     modelsDefaults,
		Providers:  providersDefaults,
		Guardrails: guardrailsDefaults,
		Alerts:     alertsDefaults,
		Agents:     agentsDefaults,
	}

	rootCmd.AddCommand(serve.New(server, embeddedDefaults))
	rootCmd.AddCommand(migrate.New())
	rootCmd.AddCommand(backfill.New())
	rootCmd.AddCommand(backfill.NewStorageCredentialBackfillCommand())
	rootCmd.AddCommand(backfill.NewCredentialBackfillCommand())
	rootCmd.AddCommand(backfill.NewProviderCredentialBackfillCommand())
	rootCmd.AddCommand(backfill.NewAPIKeyIdentityBackfillCommand())
	rootCmd.AddCommand(backfill.NewAPIKeyHashInventoryCommand())
	rootCmd.AddCommand(backfill.NewManagedStorageDefaultBackfillCommand())
	rootCmd.AddCommand(version.New())
	rootCmd.AddCommand(updatecmd.New())
	rootCmd.AddCommand(otel.New())
	rootCmd.AddCommand(memory.New())
	rootCmd.AddCommand(sandbox.New())
	rootCmd.AddCommand(database.New())
	rootCmd.AddCommand(agentscmd.New())
	rootCmd.AddCommand(agentscmd.NewInit())
	rootCmd.AddCommand(agentscmd.NewDeploy())
	rootCmd.AddCommand(api.New())
	rootCmd.AddCommand(providers.New())
	rootCmd.AddCommand(models.New())
	rootCmd.AddCommand(keyscmd.New())
	rootCmd.AddCommand(orgcmd.New())
	rootCmd.AddCommand(status.New())
	rootCmd.AddCommand(doctor.New())
	rootCmd.AddCommand(functionscmd.New())
	rootCmd.AddCommand(mcpcmd.New())
	rootCmd.AddCommand(chatcmd.New())
	rootCmd.AddCommand(channels.New())
	rootCmd.AddCommand(sites.New())
	rootCmd.AddCommand(storage.New())
	rootCmd.AddCommand(playground.New())
	rootCmd.AddCommand(tracescmd.New())
	rootCmd.AddCommand(logscmd.New())
	rootCmd.AddCommand(issuescmd.New())
	rootCmd.AddCommand(alertscmd.New())
	rootCmd.AddCommand(datasetscmd.New())
	rootCmd.AddCommand(evalscmd.New())
	rootCmd.AddCommand(promptscmd.New())
	rootCmd.AddCommand(workflowscmd.New())

	// User-facing cloud CLI commands.
	authCmd := auth.New()
	rootCmd.AddCommand(authCmd)
	rootCmd.AddCommand(instances.New())
	rootCmd.AddCommand(cliconfig.New())

	// Top-level aliases so users can type `evs login` / `evs whoami` / `evs logout`
	// without the `auth` prefix.
	for _, sub := range authCmd.Commands() {
		alias := *sub
		alias.Hidden = false
		rootCmd.AddCommand(&alias)
	}

	registerInternalCommands(rootCmd)
	rejectUnknownSubcommands(rootCmd)
	return rootCmd
}

var updateCheckSkippedCommands = map[string]struct{}{
	"__complete":                        {},
	"__completeNoDesc":                  {},
	"completion":                        {},
	"help":                              {},
	"version":                           {},
	"update":                            {},
	"serve":                             {},
	"migrate":                           {},
	"backfill-eval-hashes":              {},
	"backfill-storage-credentials":      {},
	"backfill-managed-storage-defaults": {},
	"features":                          {},
	"otel":                              {},
}

func shouldCheckForUpdates(command *cobra.Command) bool {
	if command == nil || command.Root() == nil {
		return false
	}
	for ancestor := command; ancestor != nil; ancestor = ancestor.Parent() {
		if ancestor.Hidden {
			return false
		}
	}

	root := command.Root()
	topLevel := command
	for topLevel.Parent() != nil && topLevel.Parent() != root {
		topLevel = topLevel.Parent()
	}
	if topLevel == root {
		return false
	}
	if _, skipped := updateCheckSkippedCommands[topLevel.Name()]; skipped {
		return false
	}
	if noUpdateCheck {
		return false
	}
	if flag := root.PersistentFlags().Lookup("no-update-check"); flag != nil {
		disabled, err := root.PersistentFlags().GetBool("no-update-check")
		if err == nil && disabled {
			return false
		}
	}
	value := os.Getenv("EVS_NO_UPDATE_CHECK")
	if strings.EqualFold(value, "1") || strings.EqualFold(value, "true") {
		return false
	}
	if os.Getenv("CI") != "" || updateEdition() != "ce" {
		return false
	}
	if _, ok := updateReleaseVersion(); !ok {
		return false
	}
	return stderrIsTerminal(command.ErrOrStderr())
}

// rejectUnknownSubcommands makes every command group fail loudly on a
// subcommand it does not have. Cobra only does this for the root command; a
// nested group such as `evs agents` otherwise prints its help and exits 0, so
// a mistyped or outdated command looks like it succeeded.
func rejectUnknownSubcommands(parent *cobra.Command) {
	for _, c := range parent.Commands() {
		rejectUnknownSubcommands(c)
		if !c.HasSubCommands() || c.Runnable() {
			continue
		}
		c.RunE = func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return cmd.Help()
			}
			cmd.SilenceUsage = true
			cmd.SilenceErrors = true
			msg := fmt.Sprintf("unknown command %q for %q", args[0], cmd.CommandPath())
			if cmd.SuggestionsMinimumDistance <= 0 {
				cmd.SuggestionsMinimumDistance = 2
			}
			if suggestions := cmd.SuggestionsFor(args[0]); len(suggestions) > 0 {
				msg += "\n\nDid you mean this?\n\t" + strings.Join(suggestions, "\n\t")
			}
			return fmt.Errorf("%s\n\nRun '%s --help' for usage", msg, cmd.CommandPath())
		}
	}
}

func initConfig() {
	for _, f := range configFiles {
		viper.SetConfigFile(f)
		err := viper.MergeInConfig()
		logger.WithFields("file", f).OnError(err).Warn("Unable to read config file")
	}
}

func initDefaults() {
	// Load default configurations using go:embed
	defaults, err := loadEmbeddedDefaults()
	if err != nil {
		logger.WithFields("error", err).Fatal("Failed to load embedded defaults")
	}

	// Validate the loaded configurations
	if err := validator.ValidateDefaultConfigs(defaults); err != nil {
		logger.WithFields("error", err).Warn("Default configurations validation failed")
	}

	// Merge the loaded defaults with viper
	mergeDefaultsWithViper(defaults)
}

// loadEmbeddedDefaults loads default configurations using go:embed
func loadEmbeddedDefaults() (*validator.DefaultConfigs, error) {
	defaults := &validator.DefaultConfigs{}

	// Load server defaults
	if len(serverDefaults) > 0 {
		defaults.Server = serverDefaults
	} else {
		return nil, fmt.Errorf("server defaults not found")
	}

	// Load models defaults
	if len(modelsDefaults) > 0 {
		defaults.Models = modelsDefaults
	} else {
		return nil, fmt.Errorf("models defaults not found")
	}

	// Load providers defaults
	if len(providersDefaults) > 0 {
		defaults.Providers = providersDefaults
	} else {
		return nil, fmt.Errorf("providers defaults not found")
	}

	// Load guardrails defaults
	if len(guardrailsDefaults) > 0 {
		defaults.Guardrails = guardrailsDefaults
	} else {
		return nil, fmt.Errorf("guardrails defaults not found")
	}

	// Load alerts defaults
	if len(alertsDefaults) > 0 {
		defaults.Alerts = alertsDefaults
	} else {
		return nil, fmt.Errorf("alerts defaults not found")
	}

	// Load agents defaults (optional)
	if len(agentsDefaults) > 0 {
		defaults.Agents = agentsDefaults
	} else {
		fmt.Printf("Warning: agents defaults not found, skipping\n")
	}

	return defaults, nil
}

// mergeDefaultsWithViper merges the loaded default configurations with viper
func mergeDefaultsWithViper(defaults *validator.DefaultConfigs) {
	// For now, we'll just store the defaults in viper as raw data
	// When you implement each component, you can load them individually

	// Store server defaults
	if len(defaults.Server) > 0 {
		viper.Set("defaults.server", string(defaults.Server))
	}

	// Store models defaults
	if len(defaults.Models) > 0 {
		viper.Set("defaults.models", string(defaults.Models))
	}

	// Store providers defaults
	if len(defaults.Providers) > 0 {
		viper.Set("defaults.providers", string(defaults.Providers))
	}

	// Store guardrails defaults
	if len(defaults.Guardrails) > 0 {
		viper.Set("defaults.guardrails", string(defaults.Guardrails))
	}

	// Store alerts defaults
	if len(defaults.Alerts) > 0 {
		viper.Set("defaults.alerts", string(defaults.Alerts))
	}

	// Store agents defaults
	if len(defaults.Agents) > 0 {
		viper.Set("defaults.agents", string(defaults.Agents))
	}
}

// usageErrorPrefixes are the cobra errors that mean the command line itself
// was wrong, where pointing at --help is the useful next step.
var usageErrorPrefixes = []string{
	"unknown command ",
	"unknown flag: ",
	"unknown shorthand flag: ",
	"flag needs an argument: ",
	"invalid argument ",
	"accepts ",
	"requires at least ",
	"requires at most ",
	"if any flags in the group ",
}

// ReportError writes a command's error to w once, adding a pointer to --help
// for command-line mistakes that do not already carry one.
func ReportError(w io.Writer, failed *cobra.Command, err error) {
	msg := err.Error()
	fmt.Fprintln(w, "Error:", msg)
	if failed == nil || strings.Contains(msg, "--help") {
		return
	}
	for _, prefix := range usageErrorPrefixes {
		if strings.HasPrefix(msg, prefix) {
			fmt.Fprintf(w, "Run '%s --help' for usage.\n", failed.CommandPath())
			return
		}
	}
}
