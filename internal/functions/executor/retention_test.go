package executor

import (
	"errors"
	"testing"

	"github.com/everstacklabs/everstack/internal/retention"
)

func TestProtectedExecutionCannotReachBackend(t *testing.T) {
	ctx := retention.WithPolicy(t.Context(), true)
	if _, err := (&IsolatedExecutor{}).Execute(ctx, nil, nil, nil); !errors.Is(err, retention.ErrContentPersistence) {
		t.Fatalf("isolated: %v", err)
	}
	if _, err := (&Registry{}).Execute(ctx, nil, nil, nil); !errors.Is(err, retention.ErrContentPersistence) {
		t.Fatalf("registry: %v", err)
	}
}
