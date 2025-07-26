package serve

import (
	"crypto/tls"
	"net/http"
	"os"

	"github.com/gorilla/mux"
	"github.com/everstacklabs/everstack/cmd/config/gateway"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

func New(server chan<- *Server, embeddedDefaults *EmbeddedDefaults) *cobra.Command {
	serve := &cobra.Command{
		Use:   "serve",
		Short: "Serves Everstack server instance",
		Long: `Serves the Everstack server instance.
			Requirements:
			- postgresql database is running.
		`,
		RunE: func(cmd *cobra.Command, args []string) error {
			// TODO: implement tls mode for start command
			// err := cmd_tls.ModeFromFlag(cmd)
			// if err != nil {
			// 	return err
			// }
			config := MustNewConfig(viper.GetViper(), embeddedDefaults)
			// instanceLicenseKey, err := license.LicenseKey(cmd)
			// if err != nil {
			// 	return err
			// }
			return startGatewatServer(cmd.Context(), config, "REDACTED", server)
		},
	}

	StartFlags(serve)

	return serve
}

type Server struct {
	Config     *gateway.Config
	httpClient *http.Client
	Router     *mux.Router
	TLSConfig  *tls.Config
	Shutdown   chan<- os.Signal
}
