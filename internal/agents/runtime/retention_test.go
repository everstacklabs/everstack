package runtime

import (
	"errors"
	"github.com/everstacklabs/everstack/internal/retention"
	"testing"
)

func TestZeroRetentionRejectsSessionBeforeExecution(t *testing.T) {
	ctx := retention.WithPolicy(t.Context(), true)
	manager := NewSessionManager(nil, nil, nil, nil)
	if _, err := manager.PrepareSession(ctx, "session", "agent", "tenant", nil, SessionRunnerConfig{}); !errors.Is(err, retention.ErrContentPersistence) {
		t.Fatal(err)
	}
	if err := manager.GracefulShutdown(ctx); err != nil {
		t.Fatal(err)
	}
}
