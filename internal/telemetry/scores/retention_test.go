package scores

import (
	"errors"
	"github.com/everstacklabs/everstack/internal/retention"
	"testing"
)

func TestZeroRetentionRejectsScorePersistence(t *testing.T) {
	ctx := retention.WithPolicy(t.Context(), true)
	r := NewRecorder(nil)
	for _, err := range []error{r.Record(ctx, &Score{}), r.RecordBatch(ctx, []*Score{{}})} {
		if !errors.Is(err, retention.ErrContentPersistence) {
			t.Fatal(err)
		}
	}
}
