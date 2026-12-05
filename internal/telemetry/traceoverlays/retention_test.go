package traceoverlays

import (
	"errors"
	"github.com/everstacklabs/everstack/internal/retention"
	"testing"
)

func TestZeroRetentionRejectsOverlayPersistence(t *testing.T) {
	ctx := retention.WithPolicy(t.Context(), true)
	r := NewRecorder(nil)
	for _, err := range []error{r.PutOverlay(ctx, &Overlay{}), r.insertObservation(ctx, &Observation{}), r.CreateAnnotation(ctx, &Annotation{})} {
		if !errors.Is(err, retention.ErrContentPersistence) {
			t.Fatal(err)
		}
	}
}
