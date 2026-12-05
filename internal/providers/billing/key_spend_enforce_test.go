package billing

import (
	"connectrpc.com/connect"
	"context"
	"errors"
	"github.com/everstacklabs/everstack/internal/billingmeter"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"testing"
	"time"
)

type durableKeySink struct {
	*budgetSink
	admittedIDs []string
}

func (*durableKeySink) RecordFailedAttempts() bool { return true }
func (s *durableKeySink) AcquireSpend(_ context.Context, a billingmeter.SpendAttempt) (billingmeter.PendingSpend, error) {
	s.admittedIDs = append(s.admittedIDs, a.AttemptID)
	return billingmeter.PendingSpend{}, nil
}
func TestDurableKeyReservationSettlesOnUntaggedFailure(t *testing.T) {
	sink := &durableKeySink{budgetSink: &budgetSink{fakeSink: newSink()}}
	inner := &fakeProvider{err: errors.New("provider rejected request")}
	p := Wrap(inner, byokCfg(sink, attributionCatalog(t)))
	_, err := p.Chat(keyCtx("key-a"), gw.ChatCompletionRequest{Model: "priced-1"})
	if err == nil {
		t.Fatal("expected provider failure")
	}
	units := sink.settled()
	if len(units) != 1 || len(sink.admittedIDs) != 1 || sink.admittedIDs[0] == "" || units[0].ID != sink.admittedIDs[0] {
		t.Fatalf("completed failure left its durable reservation open: admits=%v units=%+v", sink.admittedIDs, units)
	}
	if units[0].Attempt.APIKeyID != "key-a" || units[0].Attempt.EstCostMicros == nil || *units[0].Attempt.EstCostMicros != 0 || units[0].Micros != 0 {
		t.Fatal("failed self-hosted attempt must settle once, at zero cost, without a wallet charge")
	}
}

type enforcingKeySink struct {
	*budgetSink
	calls int
}

func (s *enforcingKeySink) AcquireSpend(_ context.Context, a billingmeter.SpendAttempt) (billingmeter.PendingSpend, error) {
	s.calls++
	return billingmeter.PendingSpend{}, billingmeter.SpendV2LimitError(billingmeter.SpendV2Limit{APIKeyID: a.APIKeyID, Period: "monthly", LimitMicros: 1_000_000}, time.Now())
}
func TestKeySpendRefusesBothProvenancesBeforeProviderDispatch(t *testing.T) {
	for _, byok := range []bool{false, true} {
		sink := &enforcingKeySink{budgetSink: &budgetSink{fakeSink: newSink()}}
		inner := &fakeProvider{}
		cfg := platformCfg(sink, attributionCatalog(t))
		if byok {
			cfg = byokCfg(sink, attributionCatalog(t))
		}
		provider := Wrap(inner, cfg)
		_, err := provider.Chat(keyCtx("limited-key"), gw.ChatCompletionRequest{Model: "priced-1"})
		if connect.CodeOf(err) != connect.CodeResourceExhausted || inner.calls != 0 || len(sink.settled()) != 0 || sink.calls != 1 {
			t.Fatalf("byok=%v calls=%d admission=%d settled=%d err=%v", byok, inner.calls, sink.calls, len(sink.settled()), err)
		}
		if sink.open() != 0 {
			t.Fatal("failed admission leaked pending budget")
		}
	}
}
