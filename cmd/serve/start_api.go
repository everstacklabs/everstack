package serve

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"time"

	stdnet "net"

	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
	"github.com/everstacklabs/everstack/internal/api"
	api_key "github.com/everstacklabs/everstack/internal/api/grpc/api_key/v1"
	configsvc "github.com/everstacklabs/everstack/internal/api/grpc/config/v1"
	events "github.com/everstacklabs/everstack/internal/api/grpc/events/v1"
	everstackv1 "github.com/everstacklabs/everstack/internal/api/grpc/everstack/v1"
	gateway "github.com/everstacklabs/everstack/internal/api/grpc/gateway/v1"
	"github.com/everstacklabs/everstack/internal/api/http/middleware"
	http_mw "github.com/everstacklabs/everstack/internal/api/http/middleware/interceptors"
	"github.com/everstacklabs/everstack/internal/api/service/registry"
	"github.com/everstacklabs/everstack/internal/cqrs"
	"github.com/everstacklabs/everstack/internal/database"
	apikeylib "github.com/everstacklabs/everstack/internal/lib/apikey"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	domain "github.com/everstacklabs/everstack/internal/lib/domain"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/net"
	"github.com/everstacklabs/everstack/internal/providers/ratelimit"
	sechttp "github.com/everstacklabs/everstack/internal/tls"
	"github.com/everstacklabs/everstack/ui"
	"github.com/gorilla/mux"

	"github.com/spf13/viper"
	yaml "gopkg.in/yaml.v3"

	"golang.org/x/net/http2"
	"golang.org/x/net/http2/h2c"
)

// dbHealth implements the API health check by delegating to a provided function.
type dbHealth struct{ check func(context.Context) error }

func (d dbHealth) Health(c context.Context) error { return d.check(c) }

// statusRecorder captures status code and response size
type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (r *statusRecorder) WriteHeader(code int) { r.status = code; r.ResponseWriter.WriteHeader(code) }
func (r *statusRecorder) Write(b []byte) (int, error) {
	n, err := r.ResponseWriter.Write(b)
	r.bytes += n
	return n, err
}

// stdLogger returns a stdlib logger backed by our logger
func stdLogger() *log.Logger {
	l := log.New(os.Stderr, "proxy ", log.LstdFlags)
	return l
}

func startAPI(ctx context.Context, config *validator.Config, configPath string, router *mux.Router) (*api.API, error) {
	// Require API key hash secret
	if !apikeylib.SecretPresent() {
		return nil, fmt.Errorf("api key hash secret is required; set server.security.api_key_hash_secret or MF_API_KEY_HASH_SECRET")
	}

	// Safely apply origin and security middleware via shared helper
	var tlsConfig *tls.Config
	if config != nil && config.Server != nil {
		var err error
		tlsConfig, err = sechttp.ConfigureFromServerConfig(router, config.Server)
		if err != nil {
			return nil, err
		}

		// Enforce external_domain: reject access via other hosts (e.g., localhost)
		if host := strings.TrimSpace(config.Server.Config.ExternalDomain); host != "" {
			router.Use(domain.EnforceExternalDomain(host))
		}
	}

	initRes, err := database.InitializeFromConfig(ctx, config)
	if err != nil {
		return nil, err
	}

	// Initialize CQRS system and inject into context for downstream services/middleware
	if initRes != nil && initRes.Primary != nil {
		var sys *cqrs.System
		if strings.ToLower(initRes.Mode) == "hybrid" && initRes.Analytics != nil {
			if s, e := cqrs.NewHybridSystem(ctx, initRes.Primary, initRes.Analytics); e == nil {
				sys = s
			} else {
				return nil, e
			}
		} else {
			if s, e := cqrs.NewSystem(ctx, initRes.Primary); e == nil {
				sys = s
			} else {
				return nil, e
			}
		}
		ctx = cqrs.WithSystem(ctx, sys)
	}

	// Thread validated configs via context for downstream behavior (SSE, streaming defaults).
	if config != nil {
		ctx = context.WithValue(ctx, contextkeys.GatewayConfig, config.Gateway)
		ctx = context.WithValue(ctx, contextkeys.FeaturesConfig, config.Features)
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

	// Wire readiness/health checks: in hybrid, ping both Postgres and ClickHouse
	if config != nil && strings.ToLower(config.Database.Mode) == "hybrid" {
		pgDSN := config.Database.Postgres.DSN
		chDSN := config.Database.ClickHouse.DSN
		apis.SetHealth(dbHealth{check: func(c context.Context) error {
			ctxPing, cancel := context.WithTimeout(c, 3*time.Second)
			defer cancel()
			if pgDSN == "" {
				return fmt.Errorf("postgres dsn missing for hybrid health")
			}
			pgConn, err := database.Open(ctxPing, database.Config{Type: database.TypePostgres, DSN: pgDSN})
			if err != nil {
				return err
			}
			defer pgConn.Close(ctxPing)
			if pgConn.RW == nil {
				return fmt.Errorf("postgres connection not initialized")
			}
			if err := pgConn.RW.PingContext(ctxPing); err != nil {
				return err
			}
			if chDSN == "" {
				return fmt.Errorf("clickhouse dsn missing for hybrid health")
			}
			chConn, err := database.Open(ctxPing, database.Config{Type: database.TypeClickHouse, DSN: chDSN})
			if err != nil {
				return err
			}
			defer chConn.Close(ctxPing)
			if chConn.RW == nil {
				return fmt.Errorf("clickhouse connection not initialized")
			}
			if err := chConn.RW.PingContext(ctxPing); err != nil {
				return err
			}
			return nil
		}})
	}

	if err := apis.RegisterService(ctx, everstackv1.CreateServer(apis.ListGrpcMethods, apis.ListGrpcServices)); err != nil {
		return nil, err
	}

	gwServer := gateway.CreateServerWithContext(ctx, config.Gateway, config.Features)
	if err := apis.RegisterService(ctx, gwServer); err != nil {
		return nil, err
	}

	// Register Config validation service (REST via grpc-gateway under /v1)
	{
		// Load schemas from existing files to power validation endpoints
		schemaFiles := map[string]string{
			"config": "cmd/config/gateway/schemas/config.json",
			"models": "cmd/config/gateway/schemas/models.json",
		}
		cfgServer, err := configsvc.CreateServerWithSchemas(schemaFiles)
		if err != nil {
			return nil, fmt.Errorf("failed to initialize config validation service: %w", err)
		}
		if err := apis.RegisterService(ctx, cfgServer); err != nil {
			return nil, err
		}
	}

	// Register ApiKey gRPC service with same context (for CQRS access)
	apikeyServer := api_key.CreateServerWithContext(ctx)
	if err := apis.RegisterService(ctx, apikeyServer); err != nil {
		return nil, err
	}

	// Register Events gRPC service (Connect)
	eventsServer := events.CreateServerWithContext(ctx)
	if err := apis.RegisterService(ctx, eventsServer); err != nil {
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

	// Reverse proxy for internal services based on defaults server.yaml (generic)
	reflectionEnabled := false
	if data := viper.GetString("defaults.server"); strings.TrimSpace(data) != "" {
		var defaults map[string]any
		if err := yaml.Unmarshal([]byte(data), &defaults); err == nil {
			if gw, ok := defaults["gateway"].(map[string]any); ok {
				if proxyMap, ok := gw["proxy"].(map[string]any); ok {
					for name, raw := range proxyMap {
						p, ok := raw.(map[string]any)
						enabled, _ := p["enabled"].(bool)
						prefix, _ := p["mount_prefix"].(string)
						upstream, _ := p["upstream"].(string)
						if !enabled || strings.TrimSpace(prefix) == "" || strings.TrimSpace(upstream) == "" {
							continue
						}
						// Register reverse proxy for this service
						if u, err := url.Parse(upstream); err == nil {
							rp := httputil.NewSingleHostReverseProxy(u)
							rp.ErrorLog = stdLogger()
							// Ensure HTTP/2 cleartext (h2c) requests are forwarded correctly
							rp.Transport = &http2.Transport{
								AllowHTTP: true,
								DialTLS: func(network, addr string, cfg *tls.Config) (stdnet.Conn, error) {
									return stdnet.Dial(network, addr)
								},
							}
							rp.ErrorHandler = func(w http.ResponseWriter, r *http.Request, e error) {
								logger.WithFields("service", name, "path", r.URL.Path, "upstream", upstream, "error", e.Error()).Error("proxy error")
								w.WriteHeader(http.StatusBadGateway)
							}
							wrapped := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
								rec := &statusRecorder{ResponseWriter: w, status: 200}
								start := time.Now()
								rp.ServeHTTP(rec, r)
								logger.WithFields(
									"service", name,
									"method", r.Method,
									"path", r.URL.Path,
									"status", rec.status,
									"bytes", rec.bytes,
									"upstream", upstream,
									"elapsed_ms", time.Since(start).Milliseconds(),
								).Info("proxy")
							})
							apis.RegisterHandlerPrefixes(wrapped, prefix)
							// Add proxied connect service to reflection if it looks like a Connect RPC base path
							// Expect format: "/<pkg>.<svc>.<v>.ServiceName/"
							if strings.HasPrefix(prefix, "/") && strings.Count(prefix, "/") >= 2 && strings.Contains(prefix, ".") {
							}
						}
					}
				}
			}
		}

		// Enable server reflection after services and reverse proxies are registered
		apis.EnableServerReflection()
		reflectionEnabled = true
	}

	// Ensure reflection is enabled even if no defaults.server proxy config was provided
	if !reflectionEnabled {
		apis.EnableServerReflection()
	}

	// Serve the web UI (SPA) at "/". This will serve files from apps/web/dist
	// or MF_UI_DIST if provided, with index.html fallback for client routes.
	router.PathPrefix("/").Handler(ui.NewSPAHandler())

	// Non-overlapping perf path to avoid /debug PathPrefix stripping
	router.HandleFunc("/perf/mock/completions", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		_ = r.Body.Close()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"result": map[string]any{
				"id":      "mock-perf",
				"created": time.Now().Unix(),
				"model":   "mock",
				"choices": []any{map[string]any{
					"message": map[string]any{
						"role":    3,
						"content": []any{map[string]any{"type": "text", "text": "mock"}},
					},
				}},
			},
		})
	})

	// Initialize rate limit monitoring with provider catalog
	if cat, err := ratelimit.NewCatalogFromDefaults(); err == nil {
		ratelimit.GlobalMonitor.SetProviderCatalog(cat)
		logger.Infof("Rate limit monitoring initialized with provider catalog")
		logger.Infof("Providers initialized: %v", cat.GetAllProviderNames())
	} else {
		logger.Warnf("Failed to load provider catalog for rate limiting, using fallback: %v", err)
	}

	// Watch the config file and hot-reload gateway/features without restart
	startConfigWatcher(ctx, configPath, gwServer)

	return apis, nil
}

func listenAndServe(ctx context.Context, router *mux.Router, port uint16, externalPort uint16, tlsConfig *tls.Config, shutdown <-chan os.Signal) error {
	http2Server := &http2.Server{}
	wrapped := withInFlight(http_mw.CallDurationHandler(router))
	http1Server := &http.Server{Handler: h2c.NewHandler(wrapped, http2Server), TLSConfig: tlsConfig}

	lc := net.ListenConfig()
	lis, err := lc.Listen(ctx, "tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		return fmt.Errorf("tcp listener on %d failed: %w", port, err)
	}

	errCh := make(chan error)

	go func() {
		logger.Debugf("Port: %d, ExternalPort: %d", port, externalPort)
		if externalPort != 0 && externalPort != port {
			logger.Infof("server is listening on [::]:%d", externalPort)
		} else {
			logger.Infof("server is listening on %s", lis.Addr().String())
		}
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
