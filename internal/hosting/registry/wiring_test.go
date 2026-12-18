package registry

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFreeze(t *testing.T) {
	var w Wiring
	names := []string{}
	w.Register(func() { names = append(names, "first") })
	var readers sync.WaitGroup
	for range 32 {
		readers.Go(func() {
			w.Freeze()
			if len(names) != 1 || names[0] != "first" {
				t.Errorf("registration was not visible")
			}
		})
	}
	readers.Wait()
	require.Panics(t, func() { w.Register(func() { names = append(names, "late") }) })
	require.Equal(t, []string{"first"}, names)
}
