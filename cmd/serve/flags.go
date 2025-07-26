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
}

func StartFlags(cmd *cobra.Command) {
	cmd.Flags().AddFlagSet(startInstanceFlagSet)
	logger.OnError(viper.BindPFlags(startInstanceFlagSet)).Fatal("could not bind flags")

	// tls.AddTLSModeFlag(cmd)
	// license.LicenseKeyFlag(cmd)
}
