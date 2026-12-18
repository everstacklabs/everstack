package inferenceusage

import (
	"sync"
	"testing"

	"github.com/everstacklabs/everstack/internal/billingmeter"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/telemetry/metrics"
)

func TestSettlementWinsOverResponseAndRecorderDeduplicates(t *testing.T) {
	ctx, done := Capture(t.Context())
	u := billingmeter.SettledUsage{AttemptID: "id", Provider: "served", Model: "snapshot", InputTokens: 20, OutputTokens: 3, CacheReadTokens: 4, CacheWriteTokens: 6, CacheWrite1hTokens: 5, CatalogUSD: .005, InputUSD: .004, OutputUSD: .001, Priceable: true, RateVersion: "version"}
	billingmeter.ObserveSettle(ctx, u)
	billingmeter.ObserveSettle(ctx, u)
	calls := done.FinishChat("alias", "configured", &gw.Usage{PromptTokens: 100}, false)
	if len(calls) != 1 || calls[0].Provider != "served" || calls[0].RateVersion != "version" || calls[0].USD != .005 {
		t.Fatal(calls)
	}
	var run Recorder
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() { run.Add(calls...) })
	}
	wg.Wait()
	run.Add(Call{ID: "other", Input: 4, Source: SourceUnknown}, FromUsage("p", "m", metrics.TokenUsage{Input: 3}, true))
	got := Sum(run.Calls())
	if got.Input != 27 || got.Output != 3 || got.CacheWrite != 6 || got.CacheWrite1h != 5 || got.Unpriced != 1 || got.USD != .005 || got.InputUSD != .004 || got.OutputUSD != .001 {
		t.Fatal(got)
	}
}

func TestDistinctSelfHostedDispatchesStayDistinct(t *testing.T) {
	var r Recorder
	for range 2 {
		_, d := Capture(t.Context())
		r.Add(d.FinishChat("provider", "model", &gw.Usage{PromptTokens: 500, CompletionTokens: 12}, false)...)
	}
	got := r.Calls()
	if len(got) != 2 || got[0].ID == got[1].ID || Sum(got).Input != 1000 || Sum(got).Unpriced != 2 {
		t.Fatal(got)
	}
}

func TestReceiptPreservesExplicitFreeAndUnknown(t *testing.T) {
	hit := FromUsage("p", "m", metrics.TokenUsage{Input: 20}, true)
	missing := FromUsage("missing", "m", metrics.TokenUsage{Input: 30}, false)
	free := Receipt([]Call{hit})
	if free.EstimatedUsd == nil || *free.EstimatedUsd != 0 || free.Calls[0].EstimatedUsd == nil {
		t.Fatal(free)
	}
	partial := Receipt([]Call{hit, missing})
	if partial.EstimatedUsd != nil || partial.UnpricedCalls != 1 || partial.Calls[1].EstimatedUsd != nil {
		t.Fatal(partial)
	}
	if StoredReceipt(nil) != nil || StoredReceipt([]byte("invalid")) != nil {
		t.Fatal("missing evidence became a price")
	}
}
