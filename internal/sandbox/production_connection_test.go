package sandbox

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestConnectionReview(t *testing.T) {
	var a, b ConnectionReview
	outage := fmt.Errorf("access store: %w", ErrProductionUnavailable)
	for _, err := range []error{outage, outage, nil, outage, outage} {
		require.True(t, a.Keep(err, ErrProductionUnavailable))
	}
	require.False(t, a.Keep(outage, ErrProductionUnavailable))
	require.True(t, b.Keep(outage, ErrProductionUnavailable))
	require.False(t, b.Keep(ErrProductionForbidden, ErrProductionUnavailable))
}
