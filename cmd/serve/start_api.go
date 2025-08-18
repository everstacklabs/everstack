package serve

import (
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
	"github.com/everstacklabs/everstack/internal/api"
	everstack "github.com/everstacklabs/everstack/internal/api/grpc/everstack/v1"
	gateway "github.com/everstacklabs/everstack/internal/api/grpc/gateway/v1"
	"github.com/everstacklabs/everstack/internal/api/http/middleware"
	http_mw "github.com/everstacklabs/everstack/internal/api/http/middleware/interceptors"
	"github.com/everstacklabs/everstack/internal/api/service/registry"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/net"
	"github.com/gorilla/mux"

	"golang.org/x/net/http2"
	"golang.org/x/net/http2/h2c"
)

func startAPI(ctx context.Context, config *validator.Config, router *mux.Router) (*api.API, error) {
	router.Use(middleware.WithOrigin(config.Server.Config.ExternalSecure, config.Server.CORS.AllowedHeaders, config.Server.Config.InstanceHostHeaders, config.Server.Config.PublicHostHeaders))

	tlsConfig, err := config.Server.TLS.Config()
	if err != nil {
		return nil, err
	}

	// Thread validated configs via context for downstream behavior (SSE, streaming defaults).
	ctx = context.WithValue(ctx, "gateway_config", config.Gateway)
	ctx = context.WithValue(ctx, "features_config", config.Features)
	if err != nil {
		return nil, err
	}

	if err := apis.RegisterService(ctx, everstack.CreateServer(apis.ListGrpcMethods, apis.ListGrpcServices)); err != nil {
		return nil, err
	}

	gwServer := gateway.CreateServer(config.Gateway, config.Features)
	if err := apis.RegisterService(ctx, gwServer); err != nil {
		return nil, err
	}

	// Mount SSE streaming route for curl testing
	path, h := gwServer.SSEChatHandler()
	apis.RegisterHandlerOnPrefix(path, h)
	router.Handle(path, h)

	// If enabled, add exact-path SSE negotiation wrappers so they take precedence.
	// We require BOTH streaming and SSE to be enabled in features.gateway for browser EventSource.
	// For backward compatibility, if features are absent, fall back to gateway.enable_sse alone.
	enableStreaming := false
	enableSSE := false
	if config.Features != nil {
		enableStreaming = config.Features.Gateway.EnableStreaming
		enableSSE = config.Features.Gateway.EnableSSE
	}

	if (enableStreaming && enableSSE) || (config.Features == nil && config.Gateway != nil && config.Gateway.EnableSSE) {
		// Ensure Accept header is auto-set and stream:true injected when defaulting
		defaultStream := enableStreaming
		wrapped := middleware.WithSSEAcceptForStreamingDefault(
			middleware.WrapWithSSENegotiation(apis.GRPCGateway()),
			defaultStream,
		)
		// Mount on SSE routes from defaults so users cannot alter them
		if defs, err := validator.LoadDefaultConfigs(); err == nil && len(defs.Gateway) > 0 {
			if defCfg, e := validator.ParseGatewayDefaults(defs.Gateway); e == nil && defCfg != nil {
				for _, rt := range defCfg.SSE.Routes {
					router.Handle(rt.Path, wrapped)
				}
			}
		}
	}

	apis.SetRegistry(registry.New(registry.AuthPolicy{
		JWTServices: []string{""},
	}))

	// Enable server reflection after services are registered
	apis.EnableServerReflection()

	return apis, nil
}

func listenAndServe(ctx context.Context, router *mux.Router, port uint16, tlsConfig *tls.Config, shutdown <-chan os.Signal) error {
	http2Server := &http2.Server{}
	wrapped := http_mw.CORSInterceptor(http_mw.CallDurationHandler(router))
	http1Server := &http.Server{Handler: h2c.NewHandler(wrapped, http2Server), TLSConfig: tlsConfig}

	lc := net.ListenConfig()
	lis, err := lc.Listen(ctx, "tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		return fmt.Errorf("tcp listener on %d failed: %w", port, err)
	}

	errCh := make(chan error)

	go func() {
		logger.Infof("server is listening on %s", lis.Addr().String())
		if tlsConfig != nil {
			// we don't need to pass the files here, because we already initialized the TLS config on the server
			errCh <- http1Server.ServeTLS(lis, "", "")
		} else {
			errCh <- http1Server.Serve(lis)
		}
	}()

	select {
	case err := <-errCh:
		return fmt.Errorf("error starting server: %w", err)
	case <-shutdown:
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		return shutdownServer(ctx, http1Server)
	case <-ctx.Done():
		return shutdownServer(ctx, http1Server)
	}
}

func shutdownServer(ctx context.Context, server *http.Server) error {
	err := server.Shutdown(ctx)
	if err != nil {
		return fmt.Errorf("could not shutdown gracefully: %w", err)
	}
	logger.New().Info("server shutdown gracefully")
	return nil
}
