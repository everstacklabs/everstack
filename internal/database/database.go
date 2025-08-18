package database

import (
	"context"
)

// Event represents a CQRS event to be persisted and published.
type Event struct {
	ID        string
	Type      string
	Stream    string
	Payload   []byte
	CreatedAt int64
}

// Writer captures command-side persistence operations.
type Writer interface {
	Append(ctx context.Context, events ...Event) error
}

// Reader captures query-side reads optimized for projections.
type Reader interface {
	Get(ctx context.Context, stream string, id string, out any) error
}

// Bus is a minimal event bus/dispatcher abstraction (in-proc for now).
type Bus interface {
	Publish(ctx context.Context, events ...Event) error
}
