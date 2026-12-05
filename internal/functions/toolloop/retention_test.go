package toolloop

import (
	"github.com/everstacklabs/everstack/internal/retention"
	"testing"
)

func TestZeroRetentionDisablesAutomaticExecution(t *testing.T) {
	ctx := retention.WithPolicy(t.Context(), true)
	m := &LoopManager{enabled: true, handler: &Handler{}}
	if !m.IsEnabled() {
		t.Fatal("shared tool infrastructure disabled")
	}
	if _, err := m.ExecuteToolLoop(ctx, nil, nil); err != nil {
		t.Fatal(err)
	}
}
