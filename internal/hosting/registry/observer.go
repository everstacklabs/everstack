package registry

import (
	"context"
	"errors"
	"log/slog"
)

type observerContext struct{ context.Context }

// Retain cancellation and deadlines, never the authenticated request values.
func (observerContext) Value(any) any { return nil }

// Observe isolates one optional subscriber. Its error lets a transaction
// owner roll back just that subscriber's savepoint. Never use for guards,
// authorization or writes that must succeed with the parent operation.
func Observe(ctx context.Context, notify func(context.Context) error) (err error) {
	defer func() {
		if recover() != nil {
			// The panic value can include sensitive request or database data.
			slog.Warn("hosting: optional observer panicked")
			err = errors.New("hosting observer failed")
		}
	}()
	return notify(observerContext{ctx})
}
