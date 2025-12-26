package serve

import (
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

var (
	startInstanceFlagSet = &pflag.FlagSet{}
)

func init() {
	startInstanceFlagSet.Uint16("port", 8089, "Port to listen on")
	startInstanceFlagSet.String("customDomain", "", "Custom domain to use for the Everstack instance (e.g. https://mydomain.com)")
	startInstanceFlagSet.String("customPort", "", "Custom port to listen on (e.g. 8080)")
	// Validation flags
	startInstanceFlagSet.Bool("validate-config", false, "Validate configuration against schemas and exit")
	startInstanceFlagSet.Bool("validate-on-start", false, "Validate configuration before starting; log result")
	startInstanceFlagSet.Bool("validate-strict", false, "With --validate-on-start, fail startup if invalid")
	startInstanceFlagSet.Bool("info", false, "Show information about the Everstack instance")
	// Profiling flag
	startInstanceFlagSet.Bool("pprof", false, "Enable pprof profiling endpoints on /debug/pprof")
}

func StartFlags(cmd *cobra.Command) {
	cmd.Flags().AddFlagSet(startInstanceFlagSet)
	logger.OnError(viper.BindPFlags(startInstanceFlagSet)).Fatal("could not bind flags")

	// tls.AddTLSModeFlag(cmd)
	// license.LicenseKeyFlag(cmd)
}
