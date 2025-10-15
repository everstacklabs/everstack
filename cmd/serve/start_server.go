package serve

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/gorilla/mux"
	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
)

func startGatewayServer(ctx context.Context, config *validator.Config, configPath string, embeddedDefaults *EmbeddedDefaults, server chan<- *Server) error {
	router := mux.NewRouter()

	tlsConfig, err := config.Server.TLS.Config()
	if err != nil {
		return err
	}

	_, err = startAPI(ctx, config, configPath, embeddedDefaults, router)
	if err != nil {
		return err
	}

	shutdown := make(chan os.Signal, 1)
	signal.Notify(shutdown, os.Interrupt, syscall.SIGTERM)

	if server != nil {
		server <- &Server{
			Config:    config,
			Router:    router,
			TLSConfig: tlsConfig,
			Shutdown:  shutdown,
		}
		close(server)
	}
	return listenAndServe(ctx, router, uint16(config.Server.Config.Port), uint16(config.Server.Config.ExternalPort), tlsConfig, shutdown)
}
