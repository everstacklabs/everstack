package inferenceusage

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/services/catalog"
	"github.com/everstacklabs/everstack/internal/telemetry/metrics"
)

func TestDispatchKeepsUnmeteredPricesAndCacheSavings(t *testing.T) {
	const fixture = "providers:\n  p: {name: p, models: [{name: m, input_cost_per_1k: 0.025}]}\n"
	const providers = "providers: {}\n"
	cat := catalog.NewCache()
	metrics.SetGlobalCalculator(metrics.NewCostCalculatorFromCache(cat))
	t.Cleanup(func() { metrics.SetGlobalCalculator(nil) })
	unpriced := FromUsage("p", "m", metrics.TokenUsage{Input: 1000}, true)
	_, absent := Capture(t.Context())
	require.NoError(t, cat.Load([]byte(fixture), []byte(providers)))
	_, first := Capture(t.Context())
	hit := FromUsage("p", "m", metrics.TokenUsage{Input: 1000}, true)
	// Pass the cache receipt through history. Aggregate reports can run
	// long after the provider has published a new catalog.
	raw, err := json.Marshal([]Call{hit, unpriced})
	require.NoError(t, err)
	require.NoError(t, cat.Refresh([]byte(strings.Replace(fixture, "0.025", "0.2", 1)), []byte(providers)))
	_, second := Capture(t.Context())
	u := &gw.Usage{PromptTokens: 1000}
	missing := absent.FinishChat("p", "m", u, false)
	old := first.FinishChat("p", "m", u, false)
	fresh := second.FinishChat("p", "m", u, false)
	require.Len(t, missing, 1)
	require.Len(t, old, 1)
	require.Len(t, fresh, 1)
	if missing[0].Priceable() || old[0].USD != .025 || fresh[0].USD != .2 || old[0].RateVersion == fresh[0].RateVersion {
		t.Errorf("same request repriced: %g, %g, %g", missing[0].USD, old[0].USD, fresh[0].USD)
	}
	var prior []Call
	require.NoError(t, json.Unmarshal(raw, &prior))
	require.Zero(t, Sum(prior).USD)
	require.Zero(t, Sum(prior).Unpriced)
	require.Equal(t, CacheSavings{USD: .025, Unpriced: 1, AllCached: true}, EstimateCacheSavings(prior))
	require.Equal(t, old[0].RateVersion, prior[0].RateVersion)
}
