package serve

import (
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
	"github.com/everstacklabs/everstack/internal/api"
	everstack "github.com/everstacklabs/everstack/internal/api/grpc/everstack/v1"
	gateway "github.com/everstacklabs/everstack/internal/api/grpc/gateway/v1"
	"github.com/everstacklabs/everstack/internal/api/http/middleware"
	http_mw "github.com/everstacklabs/everstack/internal/api/http/middleware/interceptors"
	"github.com/everstacklabs/everstack/internal/api/service/registry"
	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/database/dialect"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/net"
	"github.com/gorilla/mux"

	"golang.org/x/net/http2"
	"golang.org/x/net/http2/h2c"
)

func startAPI(ctx context.Context, config *validator.Config, router *mux.Router) (*api.API, error) {
	// Safely apply CORS/origin middleware if server config is present
	if config != nil && config.Server != nil {
		allowed := config.Server.CORS.AllowedHeaders
		if allowed == nil {
			allowed = []string{"*"}
		}
		router.Use(middleware.WithOrigin(
			config.Server.Config.ExternalSecure,
			allowed,
			config.Server.Config.InstanceHostHeaders,
			config.Server.Config.PublicHostHeaders,
		))
	}

	// TLS is optional; guard nil
	var tlsConfig *tls.Config
	if config != nil && config.Server != nil && config.Server.TLS.Enabled {
		c, err := config.Server.TLS.Config()
		if err != nil {
			return nil, err
		}
		tlsConfig = c
	}

	// Initialize database from config (optional)
	if config != nil && config.Database != nil && config.Database.Type != "" {
		var dbc database.Config
		switch strings.ToLower(config.Database.Type) {
		case "postgres":
			dbc = database.Config{Type: database.TypePostgres, DSN: config.Database.Postgres.DSN, MaxOpen: config.Database.Postgres.MaxOpen, MaxIdle: config.Database.Postgres.MaxIdle}
		case "clickhouse":
			dbc = database.Config{Type: database.TypeClickHouse, DSN: config.Database.ClickHouse.DSN, MaxOpen: config.Database.ClickHouse.MaxOpen, MaxIdle: config.Database.ClickHouse.MaxIdle}
		case "memory":
			dbc = database.Config{Type: database.TypeMemory}
		}
		if dbc.Type != "" {
			conn, err := database.Open(ctx, dbc)
			if err != nil {
				return nil, fmt.Errorf("failed to open database connection: %w", err)
			}

			// Test connection with ping
			if conn.RW != nil {
				if err := conn.RW.PingContext(ctx); err != nil {
					return nil, fmt.Errorf("database ping failed: %w", err)
				}
				logger.Infof("database connection successful: %s", dbc.Type)

				// Create dialect and ensure schema
				var d dialect.Dialect
				if dbc.Type == database.TypePostgres {
					d = dialect.Postgres{}
				}
				if dbc.Type == database.TypeClickHouse {
					d = dialect.ClickHouse{}
				}
				// if d != nil {
				// 	if err := d.EnsureSchema(ctx, conn.RW); err != nil {
				// 		return nil, fmt.Errorf("failed to ensure database schema: %w", err)
				// 	}
				// 	logger.Infof("database schema verified: %s", dbc.Type)

				// 	// Test basic operations - count events table
				// 	var count int
				// 	query := "SELECT COUNT(*) FROM events"
				// 	if err := conn.RW.GetContext(ctx, &count, query); err != nil {
				// 		logger.Warnf("failed to query events table: %v", err)
				// 	} else {
				// 		logger.Infof("events table ready: %d existing records", count)
				// 	}

				// 	// Test write operation with a simple database health check event
				// 	writer := database.NewSQLWriter(conn, d)
				// 	testEvent := database.Event{
				// 		Stream:    "system",
				// 		ID:        "health-check-" + fmt.Sprintf("%d", time.Now().Unix()),
				// 		Type:      "health.check",
				// 		Payload:   []byte(`{"status":"ok","timestamp":"` + time.Now().Format(time.RFC3339) + `"}`),
				// 		CreatedAt: time.Now().Unix(),
				// 	}
				// 	if err := writer.Append(ctx, testEvent); err != nil {
				// 		logger.Warnf("failed to write test event: %v", err)
				// 	} else {
				// 		logger.Infof("database write test successful")
				// 	}
				// }
			}
			logger.Infof("database configured: %s", dbc.Type)
		}
	}

	// Thread validated configs via context for downstream behavior (SSE, streaming defaults).
	if config != nil {
		ctx = context.WithValue(ctx, "gateway_config", config.Gateway)
		ctx = context.WithValue(ctx, "features_config", config.Features)
	}
	// Build API with safe defaults if server config is partially missing
	port := uint16(8089)
	externalDomain := "localhost"
	allowedHeaders := []string{"*"}
	if config != nil && config.Server != nil {
		if config.Server.Config.Port != 0 {
			port = uint16(config.Server.Config.Port)
		}
		if config.Server.Config.ExternalDomain != "" {
			externalDomain = config.Server.Config.ExternalDomain
		}
		if config.Server.CORS.AllowedHeaders != nil {
			allowedHeaders = append([]string{}, append(config.Server.CORS.AllowedHeaders, config.Server.Config.InstanceHostHeaders...)...)
		}
	}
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
