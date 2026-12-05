package aggregator

import (
	"context"
	"testing"
)

func TestScheduledCycleDoesNotWriteLegacyRollups(t *testing.T) {
	// A nil connection would panic if either legacy INSERT were scheduled.
	New(nil).runAll(context.Background())
}
