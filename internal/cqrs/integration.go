// Package cqrs provides integration and setup for the CQRS system.
package cqrs

import (
	"context"
	"fmt"

	"github.com/everstacklabs/everstack/internal/commands"
	apiKeyHandler "github.com/everstacklabs/everstack/internal/commands/handlers/api_key"
	chatHandler "github.com/everstacklabs/everstack/internal/commands/handlers/gateway/chat"
	embeddingHandler "github.com/everstacklabs/everstack/internal/commands/handlers/gateway/embedding"
	lbHandler "github.com/everstacklabs/everstack/internal/commands/handlers/gateway/load_balancer"
	modelsHandler "github.com/everstacklabs/everstack/internal/commands/handlers/gateway/models"
	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/database/dialect"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	queryPkg "github.com/everstacklabs/everstack/internal/query"
	apiKeyQueryHandler "github.com/everstacklabs/everstack/internal/query/handlers/api_key"
	lbStatsHandler "github.com/everstacklabs/everstack/internal/query/handlers/gateway/load_balancer"
	modelConfigHandler "github.com/everstacklabs/everstack/internal/query/handlers/gateway/models"
	analyticsHandler "github.com/everstacklabs/everstack/internal/query/handlers/metrics/analytics"
	errorRatesHandler "github.com/everstacklabs/everstack/internal/query/handlers/metrics/error_rates"
	realTimeHandler "github.com/everstacklabs/everstack/internal/query/handlers/metrics/real_time"
	"github.com/jmoiron/sqlx"
)

// System represents a complete CQRS system with command/query sides.
type System struct {
	CommandBus        commands.CommandBus
	QueryBus          queryPkg.QueryBus
	EventBus          *database.InMemoryEventBus
	ProjectionManager *database.ProjectionManager
	Writer            database.Writer
}

// NewSystem creates and configures a complete CQRS system.
func NewSystem(ctx context.Context, conn *database.Conn) (*System, error) {
	// Create event bus
	eventBus := database.NewInMemoryEventBus()

	// Create writer based on connection type
	var writer database.Writer
	if conn.RW != nil {
		// Select SQL dialect so inserts use correct placeholders/syntax
		var d dialect.Dialect
		switch conn.Type {
		case database.TypePostgres:
			d = dialect.Postgres{}
		case database.TypeClickHouse:
			d = dialect.ClickHouse{}
		}
		writer = database.NewSQLWriter(conn, d)
	} else {
		// Memory writer for testing/development
		writer = database.NewMemoryWriter()
	}

	// Create command bus
	commandBus := commands.NewCommandBus(writer, eventBus)

	// Create query bus
	queryBus := queryPkg.NewQueryBus()

	// Create projection manager (only for SQL databases)
	var projectionManager *database.ProjectionManager
	if conn.RW != nil {
		projectionManager = database.NewProjectionManager(conn.RW, eventBus)
	}

	system := &System{
		CommandBus:        commandBus,
		QueryBus:          queryBus,
		EventBus:          eventBus,
		ProjectionManager: projectionManager,
		Writer:            writer,
	}

	// Register default handlers
	if err := system.registerDefaultHandlers(conn.RW); err != nil {
		return nil, fmt.Errorf("failed to register default handlers: %w", err)
	}

	// Initialize projections (if available)
	if projectionManager != nil {
		if err := projectionManager.Initialize(ctx); err != nil {
			return nil, fmt.Errorf("failed to initialize projections: %w", err)
		}
	}

	return system, nil
}

// registerDefaultHandlers registers the default command and query handlers.
func (s *System) registerDefaultHandlers(db *sqlx.DB) error {
	// Register command handlers
	s.CommandBus.RegisterHandler(chatHandler.NewChatCommandHandler())
	s.CommandBus.RegisterHandler(embeddingHandler.NewEmbeddingCommandHandler())
	s.CommandBus.RegisterHandler(modelsHandler.NewModelConfigCommandHandler())
	s.CommandBus.RegisterHandler(lbHandler.NewLoadBalancerCommandHandler())
	// API key handlers
	s.CommandBus.RegisterHandler(apiKeyHandler.NewApiKeyCommandHandler())

	// Register query handlers (only if we have a database connection)
	if db != nil {
		s.QueryBus.RegisterHandler(analyticsHandler.NewAnalyticsQueryHandler(db))
		s.QueryBus.RegisterHandler(analyticsHandler.NewChatHistoryQueryHandler(db))
		s.QueryBus.RegisterHandler(modelConfigHandler.NewModelConfigQueryHandler(db))
		s.QueryBus.RegisterHandler(lbStatsHandler.NewLoadBalancerStatsQueryHandler(db))
		s.QueryBus.RegisterHandler(errorRatesHandler.NewErrorRatesQueryHandler(db))
		s.QueryBus.RegisterHandler(realTimeHandler.NewRealTimeMetricsQueryHandler(db))
		s.QueryBus.RegisterHandler(apiKeyQueryHandler.NewApiKeyQueryHandler(db))
		s.QueryBus.RegisterHandler(apiKeyQueryHandler.NewApiKeyByHashQueryHandler(db))
	}

	logger.Debug("CQRS handlers registered ", "command_handlers: ", len(s.CommandBus.(*commands.DefaultCommandBus).GetRegisteredHandlers()),
		"query_handlers: ", func() int {
			if db != nil {
				return len(s.QueryBus.(*queryPkg.DefaultQueryBus).GetRegisteredHandlers())
			}
			return 0
		}())
	return nil
}

// Health returns the health status of the CQRS system.
func (s *System) Health() map[string]interface{} {
	health := map[string]interface{}{
		"event_bus_active": true,
		"writer_available": s.Writer != nil,
	}

	// Type assert to get access to specific methods
	if cmdBus, ok := s.CommandBus.(*commands.DefaultCommandBus); ok {
		health["command_handlers"] = len(cmdBus.GetRegisteredHandlers())
	}

	if queryBus, ok := s.QueryBus.(*queryPkg.DefaultQueryBus); ok {
		health["query_handlers"] = len(queryBus.GetRegisteredHandlers())
	}

	if s.EventBus != nil {
		health["active_subscriptions"] = len(s.EventBus.GetSubscriptions())
	}

	return health
}

// Shutdown gracefully shuts down the CQRS system.
func (s *System) Shutdown(ctx context.Context) error {
	logger.Info("shutting down CQRS system")

	return nil
}
