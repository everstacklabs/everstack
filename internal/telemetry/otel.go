package telemetry

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploggrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.24.0"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
)

// Config holds the configuration for OpenTelemetry initialization.
type Config struct {
	ServiceName    string
	ServiceVersion string
	Mode           string // "embedded" or "external" (default: external)
	CollectorURL   string // OTLP collector endpoint (e.g., "localhost:4317")
	TenantID       string // Gateway owner ID (dynamically fetched from license context)
	TenantType     string // "self_hosted" or "cloud"
	InstanceOwner  string // "user" or "everstack"
	EnableTraces   bool   // Enable distributed tracing
	DirectExport   DirectExportConfig
}

// DirectExportConfig holds configuration for direct ClickHouse export via collector sidecar
type DirectExportConfig struct {
	Enabled        bool
	ClickHouseHost string // e.g., "100.64.0.1" (just hostname, no protocol)
	Database       string // e.g., "everstack"
	Username       string
	Password       string
}

// Telemetry holds the OTEL providers
type Telemetry struct {
	LoggerProvider *sdklog.LoggerProvider
	TracerProvider trace.TracerProvider
}

// InitOTEL initializes OpenTelemetry based on deployment mode.
// Returns Telemetry providers and a shutdown function.
func InitOTEL(cfg Config) (*Telemetry, func(), error) {
	// Default to external mode if not specified
	if cfg.Mode == "" {
		cfg.Mode = "external"
	}

	// Route to appropriate initialization based on mode
	if cfg.Mode == "embedded" && cfg.DirectExport.Enabled {
		return initEmbeddedOTEL(cfg)
	}
	return initExternalOTEL(cfg)
}

// initExternalOTEL initializes OTEL with external collector (cloud deployments)
// Provides rich observability with logs + traces
func initExternalOTEL(cfg Config) (*Telemetry, func(), error) {
	ctx := context.Background()

	// Create resource with tenant attributes
	res, err := createResource(cfg)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create resource: %w", err)
	}

	// Normalize collector URL to host:port
	collectorEndpoint := normalizeCollectorURL(cfg.CollectorURL)

	// Create OTLP log exporter (real-time with SimpleProcessor)
	logExporter, err := otlploggrpc.New(ctx,
		otlploggrpc.WithEndpoint(collectorEndpoint),
		otlploggrpc.WithInsecure(),
		otlploggrpc.WithDialOption(grpc.WithBlock()),
		otlploggrpc.WithTimeout(10*time.Second),
	)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create OTLP log exporter: %w", err)
	}

	logProcessor := sdklog.NewSimpleProcessor(logExporter)
	loggerProvider := sdklog.NewLoggerProvider(
		sdklog.WithResource(res),
		sdklog.WithProcessor(logProcessor),
	)

	// Create trace provider if enabled
	var traceProvider trace.TracerProvider
	if cfg.EnableTraces {
		traceExporter, err := otlptracegrpc.New(ctx,
			otlptracegrpc.WithEndpoint(collectorEndpoint),
			otlptracegrpc.WithInsecure(),
			otlptracegrpc.WithDialOption(grpc.WithBlock()),
			otlptracegrpc.WithTimeout(10*time.Second),
		)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to create OTLP trace exporter: %w", err)
		}

		traceProcessor := sdktrace.NewBatchSpanProcessor(traceExporter)
		traceProvider = sdktrace.NewTracerProvider(
			sdktrace.WithResource(res),
			sdktrace.WithSpanProcessor(traceProcessor),
		)
	} else {
		traceProvider = trace.NewNoopTracerProvider()
	}

	// Set global providers
	SetGlobalLoggerProvider(loggerProvider)
	SetGlobalTracerProvider(traceProvider)

	// Shutdown function
	shutdown := func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		if err := loggerProvider.Shutdown(shutdownCtx); err != nil {
			logger.WithFields("error", err.Error()).Warn("failed to shutdown logger provider")
		}

		if tp, ok := traceProvider.(*sdktrace.TracerProvider); ok {
			if err := tp.Shutdown(shutdownCtx); err != nil {
				logger.WithFields("error", err.Error()).Warn("failed to shutdown tracer provider")
			}
		}
	}

	return &Telemetry{
		LoggerProvider: loggerProvider,
		TracerProvider: traceProvider,
	}, shutdown, nil
}

// initEmbeddedOTEL initializes OTEL with local collector sidecar (self-hosted deployments)
// Optimized for low latency - logs via local collector, no tracing
func initEmbeddedOTEL(cfg Config) (*Telemetry, func(), error) {
	ctx := context.Background()

	// Create resource with tenant attributes
	res, err := createResource(cfg)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create resource: %w", err)
	}

	// Create OTLP log exporter to local collector sidecar
	// The collector handles ClickHouse insertion with official exporter
	logExporter, err := otlploggrpc.New(ctx,
		otlploggrpc.WithEndpoint("localhost:4317"),
		otlploggrpc.WithInsecure(),
		otlploggrpc.WithTimeout(5*time.Second),
	)
	if err != nil {
		// Use no-op providers if collector not available
		loggerProvider := sdklog.NewLoggerProvider()
		traceProvider := trace.NewNoopTracerProvider()

		SetGlobalLoggerProvider(loggerProvider)
		SetGlobalTracerProvider(traceProvider)

		return &Telemetry{
			LoggerProvider: loggerProvider,
			TracerProvider: traceProvider,
		}, func() {}, nil
	}

	// Use SimpleProcessor for real-time delivery to local collector
	logProcessor := sdklog.NewSimpleProcessor(logExporter)
	loggerProvider := sdklog.NewLoggerProvider(
		sdklog.WithResource(res),
		sdklog.WithProcessor(logProcessor),
	)

	// Traces: No-op for low latency (self-hosted priority ~11μs like Bifrost)
	traceProvider := trace.NewNoopTracerProvider()

	// Set global providers
	SetGlobalLoggerProvider(loggerProvider)
	SetGlobalTracerProvider(traceProvider)

	// Shutdown function
	shutdown := func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		if err := loggerProvider.Shutdown(shutdownCtx); err != nil {
			logger.WithFields("error", err.Error()).Warn("failed to shutdown logger provider")
		}
	}

	return &Telemetry{
		LoggerProvider: loggerProvider,
		TracerProvider: traceProvider,
	}, shutdown, nil
}

// createResource creates an OTEL resource with service and tenant attributes
func createResource(cfg Config) (*resource.Resource, error) {
	return resource.New(context.Background(),
		resource.WithAttributes(
			semconv.ServiceName(cfg.ServiceName),
			semconv.ServiceVersion(cfg.ServiceVersion),
			attribute.String("deployment.mode", cfg.Mode),
			attribute.String("tenant.id", cfg.TenantID),
			attribute.String("tenant.type", cfg.TenantType),
			attribute.String("instance.owner", cfg.InstanceOwner),
		),
	)
}

// normalizeCollectorURL converts various collector URL formats to host:port
func normalizeCollectorURL(url string) string {
	// Remove protocol prefixes
	url = strings.TrimPrefix(url, "http://")
	url = strings.TrimPrefix(url, "https://")

	// Convert HTTP port to gRPC port
	if strings.HasSuffix(url, ":4318") {
		url = strings.TrimSuffix(url, ":4318") + ":4317"
	}

	// Add default gRPC port if not specified
	if !strings.Contains(url, ":") {
		url = url + ":4317"
	}

	return url
}

// Global provider storage
var (
	globalLoggerProvider *sdklog.LoggerProvider
	globalTracerProvider trace.TracerProvider
)

// SetGlobalLoggerProvider sets the global logger provider
func SetGlobalLoggerProvider(p *sdklog.LoggerProvider) {
	globalLoggerProvider = p
}

// GetGlobalLoggerProvider gets the global logger provider
func GetGlobalLoggerProvider() *sdklog.LoggerProvider {
	return globalLoggerProvider
}

// SetGlobalTracerProvider sets the global tracer provider
func SetGlobalTracerProvider(p trace.TracerProvider) {
	globalTracerProvider = p
}

// GetGlobalTracerProvider gets the global tracer provider
func GetGlobalTracerProvider() trace.TracerProvider {
	if globalTracerProvider == nil {
		return trace.NewNoopTracerProvider()
	}
	return globalTracerProvider
}

// WithLoggerProvider stores the LoggerProvider in context
func WithLoggerProvider(ctx context.Context, provider *sdklog.LoggerProvider) context.Context {
	return context.WithValue(ctx, loggerProviderKey, provider)
}

// GetLoggerProvider retrieves the LoggerProvider from context
func GetLoggerProvider(ctx context.Context) *sdklog.LoggerProvider {
	if provider, ok := ctx.Value(loggerProviderKey).(*sdklog.LoggerProvider); ok {
		return provider
	}
	return nil
}

// contextKey is a private type for context keys
type contextKey string

const loggerProviderKey contextKey = "otel-logger-provider"
