// Package commands implements the Command side of CQRS pattern.
//
// This package provides:
// - Command definitions and validation
// - Command bus for routing and handling
// - Command handlers for business logic
// - Event generation from commands
//
// Commands represent write operations (intents) in the system.
// They are validated, processed by handlers, and produce domain events
// that are persisted to the event store and published to event bus.
package commands

// This file provides package documentation and imports.
// Main types are defined in command.go, gateway_commands.go, and bus.go
