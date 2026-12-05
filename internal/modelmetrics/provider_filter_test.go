package modelmetrics

import (
	"testing"
	"time"
)

func TestResolveQueryAcceptsAProviderOnlyForAModel(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, time.December, 4, 10, 0, 0, 0, time.UTC)

	resolved, err := resolveQuery(Query{
		Kind: KindModel, Key: "openai/gpt-5.6", Provider: "  openai ",
		Window: Window7Days, Interval: IntervalDay,
	}, now)
	if err != nil {
		t.Fatalf("resolveQuery() error = %v", err)
	}
	if resolved.Provider != "openai" {
		t.Fatalf("provider = %q, want it trimmed to %q", resolved.Provider, "openai")
	}

	if _, err := resolveQuery(Query{
		Kind: KindProvider, Key: "openai", Provider: "openai",
		Window: Window7Days, Interval: IntervalDay,
	}, now); err == nil {
		t.Fatal("a provider report accepted a provider filter")
	}
	if _, err := resolveQuery(Query{
		Kind: KindModel, Key: "openai/gpt-5.6", Provider: "open\x00ai",
		Window: Window7Days, Interval: IntervalDay,
	}, now); err == nil {
		t.Fatal("a provider with a control character was accepted")
	}
}
