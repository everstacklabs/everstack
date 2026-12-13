package inferenceusage

import (
	"fmt"
	"sync"
	"testing"

	"github.com/everstacklabs/everstack/internal/billingmeter"
	"github.com/stretchr/testify/require"
)

func TestScopeConcurrentChildrenContributeOnlyOnce(t *testing.T) {
	parent := new(Recorder)
	ctx, finish := Scope(t.Context(), parent)
	defer finish()
	require.Same(t, parent, ScopedRecorder(ctx))
	const branches = 4
	var wg sync.WaitGroup
	children := make([]Recorder, branches)
	for i := range children {
		wg.Add(1)
		go func() {
			defer wg.Done()
			child, merge := Scope(ctx, &children[i])
			defer merge()
			u := billingmeter.SettledUsage{AttemptID: fmt.Sprintf("call-%d", i), InputTokens: 10, OutputTokens: 1, Priceable: true, CatalogUSD: .01}
			billingmeter.ObserveSettle(child, u)
			billingmeter.ObserveSettle(child, u)
			ScopedRecorder(child).Add(Call{Input: 2, Source: SourceUnknown})
		}()
	}
	wg.Wait()
	for i := range children {
		require.Len(t, children[i].Calls(), 2)
	}
	require.Len(t, parent.Calls(), branches*2)
	total := Sum(parent.Calls())
	require.Equal(t, 12*branches, total.Input)
	require.Equal(t, branches, total.Output)
	require.Equal(t, branches, total.Unpriced)
	require.InDelta(t, .04, total.USD, 1e-12)
}
