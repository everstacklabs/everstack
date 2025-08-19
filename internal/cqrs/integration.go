// Package cqrs provides integration and setup for the CQRS system.
package cqrs

import (
	"context"
	"fmt"

	"github.com/everstacklabs/everstack/internal/commands"
	"github.com/everstacklabs/everstack/internal/commands/handlers"
	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	queryPkg "github.com/everstacklabs/everstack/internal/query"
	queryHandlers "github.com/everstacklabs/everstack/internal/query/handlers"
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
		// SQL writer for Postgres/ClickHouse
		// Note: dialect would be determined based on connection type
		// For now, use nil dialect which falls back to basic SQL
		writer = database.NewSQLWriter(conn, nil)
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
	s.CommandBus.RegisterHandler(handlers.NewChatCommandHandler())
	s.CommandBus.RegisterHandler(handlers.NewEmbeddingCommandHandler())
	s.CommandBus.RegisterHandler(handlers.NewModelConfigCommandHandler())
	s.CommandBus.RegisterHandler(handlers.NewLoadBalancerCommandHandler())

	// Register query handlers (only if we have a database connection)
	if db != nil {
		s.QueryBus.RegisterHandler(queryHandlers.NewAnalyticsQueryHandler(db))
		s.QueryBus.RegisterHandler(queryHandlers.NewChatHistoryQueryHandler(db))
		s.QueryBus.RegisterHandler(queryHandlers.NewModelConfigQueryHandler(db))
		s.QueryBus.RegisterHandler(queryHandlers.NewLoadBalancerStatsQueryHandler(db))
		s.QueryBus.RegisterHandler(queryHandlers.NewErrorRatesQueryHandler(db))
		s.QueryBus.RegisterHandler(queryHandlers.NewRealTimeMetricsQueryHandler(db))
	}

	logger.Info("CQRS handlers registered",
		"command_handlers", len(s.CommandBus.(*commands.DefaultCommandBus).GetRegisteredHandlers()),
		"query_handlers", func() int {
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
