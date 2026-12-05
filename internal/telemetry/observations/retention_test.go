package observations

import (
	"errors"
	"github.com/everstacklabs/everstack/internal/retention"
	"testing"
)

func TestZeroRetentionRejectsObservationPersistence(t *testing.T) {
	ctx := retention.WithPolicy(t.Context(), true)
	if err := NewEnhancedRecorder(nil).RecordObservation(ctx, &ObservationRecord{}); !errors.Is(err, retention.ErrContentPersistence) {
		t.Fatal(err)
	}
}
