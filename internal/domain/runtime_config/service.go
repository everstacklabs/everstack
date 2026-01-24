package runtime_config

import (
	"context"
	"sync"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/everstacklabs/everstack/internal/events"
	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// Service provides runtime configuration with hot-reload support
// It caches configuration in memory and subscribes to update events
type Service struct {
	repo     *Repository
	eventBus events.Bus

	mu     sync.RWMutex
	config *FullRuntimeConfig

	// Channel to signal when config is reloaded
	reloadCh chan struct{}
}

// NewService creates a new runtime config service
func NewService(db *sqlx.DB, eventBus events.Bus) *Service {
	svc := &Service{
		repo:     NewRepository(db),
		eventBus: eventBus,
		reloadCh: make(chan struct{}, 1),
	}

	// Subscribe to config update events
	if eventBus != nil {
		eventBus.Subscribe(EventTypeRuntimeConfigUpdated, svc.handleConfigUpdated)
		eventBus.Subscribe(EventTypeRuntimeConfigReset, svc.handleConfigReset)
	}

	return svc
}

// Start initializes the service by loading the config from the database
func (s *Service) Start(ctx context.Context) error {
	return s.reload(ctx)
}

// reload fetches the latest config from the database
func (s *Service) reload(ctx context.Context) error {
	config, err := s.repo.GetFullConfig(ctx)
	if err != nil {
		// If we can't get from DB, use defaults
		logger.Warnf("runtime_config: failed to load from database, using defaults: %v", err)
		config = &FullRuntimeConfig{
			RateLimit:    DefaultRateLimitConfig(),
			LoadBalancer: DefaultLoadBalancerConfig(),
			Features:     DefaultFeaturesConfig(),
			Cache:        DefaultCacheConfig(),
			Telemetry:    DefaultTelemetryConfig(),
			CORS:         DefaultCORSConfig(),
			UpdatedAt:    time.Now(),
			Version:      0,
		}
	}

	s.mu.Lock()
	s.config = config
	s.mu.Unlock()

	// Signal reload (non-blocking)
	select {
	case s.reloadCh <- struct{}{}:
	default:
	}

	logger.Infof("runtime_config: loaded config version %d (streaming=%v, sse=%v)",
		config.Version, config.Features.EnableStreaming, config.Features.EnableSSE)
	return nil
}

// handleConfigUpdated is called when a config update event is received
func (s *Service) handleConfigUpdated(_ context.Context, event interface{}) error {
	e, ok := event.(RuntimeConfigUpdatedEvent)
	if !ok {
		return nil
	}

	logger.Infof("runtime_config: received update event for section %s (version %d)", e.Section, e.Version)

	// Reload full config to ensure consistency
	// Use background context since the event context may be canceled (e.g., from HTTP request)
	return s.reload(context.Background())
}

// handleConfigReset is called when a config reset event is received
func (s *Service) handleConfigReset(_ context.Context, event interface{}) error {
	e, ok := event.(RuntimeConfigResetEvent)
	if !ok {
		return nil
	}

	logger.Infof("runtime_config: received reset event for section %s (version %d)", e.Section, e.Version)

	// Reload full config to ensure consistency
	// Use background context since the event context may be canceled (e.g., from HTTP request)
	return s.reload(context.Background())
}

// GetConfig returns the current cached runtime configuration
func (s *Service) GetConfig() *FullRuntimeConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if s.config == nil {
		// Return defaults if not yet loaded
		return &FullRuntimeConfig{
			RateLimit:    DefaultRateLimitConfig(),
			LoadBalancer: DefaultLoadBalancerConfig(),
			Features:     DefaultFeaturesConfig(),
			Cache:        DefaultCacheConfig(),
			Telemetry:    DefaultTelemetryConfig(),
			CORS:         DefaultCORSConfig(),
		}
	}

	return s.config
}

// GetFeatures returns the current features configuration
func (s *Service) GetFeatures() FeaturesConfig {
	return s.GetConfig().Features
}

// GetRateLimit returns the current rate limit configuration
func (s *Service) GetRateLimit() RateLimitConfig {
	return s.GetConfig().RateLimit
}

// GetLoadBalancer returns the current load balancer configuration
func (s *Service) GetLoadBalancer() LoadBalancerConfig {
	return s.GetConfig().LoadBalancer
}

// GetCache returns the current cache configuration
func (s *Service) GetCache() CacheConfig {
	return s.GetConfig().Cache
}

// GetTelemetry returns the current telemetry configuration
func (s *Service) GetTelemetry() TelemetryConfig {
	return s.GetConfig().Telemetry
}

// GetCORS returns the current CORS configuration
func (s *Service) GetCORS() CORSConfig {
	return s.GetConfig().CORS
}

// IsStreamingEnabled returns whether streaming is enabled
func (s *Service) IsStreamingEnabled() bool {
	return s.GetFeatures().EnableStreaming
}

// IsSSEEnabled returns whether SSE is enabled
func (s *Service) IsSSEEnabled() bool {
	return s.GetFeatures().EnableSSE
}

// IsEmbeddingsEnabled returns whether embeddings are enabled
func (s *Service) IsEmbeddingsEnabled() bool {
	return s.GetFeatures().EnableEmbeddings
}

// IsFunctionCallingEnabled returns whether function calling is enabled
func (s *Service) IsFunctionCallingEnabled() bool {
	return s.GetFeatures().EnableFunctionCalling
}

// IsResponseCachingEnabled returns whether response caching is enabled
func (s *Service) IsResponseCachingEnabled() bool {
	return s.GetFeatures().EnableResponseCaching
}

// IsRequestLoggingEnabled returns whether request logging is enabled
func (s *Service) IsRequestLoggingEnabled() bool {
	return s.GetFeatures().EnableRequestLogging
}

// IsHealthChecksEnabled returns whether health checks are enabled
func (s *Service) IsHealthChecksEnabled() bool {
	return s.GetFeatures().EnableHealthChecks
}

// IsAgentsEnabled returns whether agents are enabled
func (s *Service) IsAgentsEnabled() bool {
	return s.GetFeatures().EnableAgents
}

// ReloadCh returns a channel that signals when config is reloaded
func (s *Service) ReloadCh() <-chan struct{} {
	return s.reloadCh
}

// SetEventBus sets the event bus (for late binding)
func (s *Service) SetEventBus(bus events.Bus) {
	s.eventBus = bus
	if bus != nil {
		bus.Subscribe(EventTypeRuntimeConfigUpdated, s.handleConfigUpdated)
		bus.Subscribe(EventTypeRuntimeConfigReset, s.handleConfigReset)
	}
}

// GetEventBus returns the event bus
func (s *Service) GetEventBus() events.Bus {
	return s.eventBus
}
