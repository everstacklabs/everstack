package billingmeter

import (
	"connectrpc.com/connect"
	"context"
	"errors"
	"github.com/stretchr/testify/require"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func enforcedKeyMeter(t *testing.T, spent int64) (*Meter, *atomic.Pointer[time.Time]) {
	clock := clockAt(v2Now)
	m := v2Meter(t, clock, func(ctx context.Context, org string) (SpendV2State, error) {
		return v2State(*clock.Load(), []SpendV2Limit{{ID: "limit-a", APIKeyID: "key-a", Period: "monthly", LimitMicros: 1_000_000}}, map[string]SpendV2Sums{"key-a": {Month: spent}}), nil
	})
	return m, clock
}
func TestKeySpendBlocksOnColdStartWithoutGlobalFlag(t *testing.T) {
	SetSpendLimitEnforcement(false)
	m, _ := enforcedKeyMeter(t, 1_000_000)
	hold, err := m.AcquireSpend(context.Background(), SpendAttempt{OrgID: "org-a", APIKeyID: "key-a", EstimateMicros: 100})
	require.Equal(t, connect.CodeResourceExhausted, connect.CodeOf(err))
	require.Zero(t, hold)
	var exceeded *SpendLimitExceededError
	require.ErrorAs(t, err, &exceeded)
	require.Equal(t, SpendScopeAPIKey, exceeded.Scope)
	org, key := m.spendPending.get("org-a", "key-a")
	require.Zero(t, org)
	require.Zero(t, key)
	other, err := m.AcquireSpend(context.Background(), SpendAttempt{OrgID: "org-a", APIKeyID: "key-b", EstimateMicros: 100})
	require.NoError(t, err)
	m.ReleaseSpend(other)
	// An inherited API key cannot bypass its budget by becoming an internal call.
	_, err = m.AcquireSpend(context.Background(), SpendAttempt{OrgID: "org-a", APIKeyID: "key-a", Internal: true})
	require.Equal(t, connect.CodeResourceExhausted, connect.CodeOf(err))
}
func TestKeySpendParallelAdmissionsReleaseAndReset(t *testing.T) {
	m, clock := enforcedKeyMeter(t, 0)
	var admitted atomic.Int64
	var wg sync.WaitGroup
	holds := make(chan PendingSpend, 30)
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, err := m.AcquireSpend(context.Background(), SpendAttempt{OrgID: "org-a", APIKeyID: "key-a", EstimateMicros: 1_000_000})
			if err == nil {
				admitted.Add(1)
				holds <- p
			} else {
				require.Equal(t, connect.CodeResourceExhausted, connect.CodeOf(err))
			}
		}()
	}
	wg.Wait()
	close(holds)
	require.EqualValues(t, 1, admitted.Load())
	for p := range holds {
		m.ReleaseSpend(p)
	}
	p, err := m.AcquireSpend(context.Background(), SpendAttempt{OrgID: "org-a", APIKeyID: "key-a", EstimateMicros: 1})
	require.NoError(t, err)
	m.ReleaseSpend(p)
	// Old local usage never carries into the next UTC month.
	m.spendLocal.add("org-a", "key-a", *clock.Load(), 1_000_000)
	_, err = m.AcquireSpend(context.Background(), SpendAttempt{OrgID: "org-a", APIKeyID: "key-a"})
	require.Error(t, err)
	next := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	clock.Store(&next)
	p, err = m.AcquireSpend(context.Background(), SpendAttempt{OrgID: "org-a", APIKeyID: "key-a"})
	require.NoError(t, err)
	m.ReleaseSpend(p)
}
func TestKeySpendStoreUnavailableAndUnpricedFailClosed(t *testing.T) {
	m := v2Meter(t, clockAt(v2Now), func(context.Context, string) (SpendV2State, error) { return SpendV2State{}, errors.New("offline") })
	_, err := m.AcquireSpend(context.Background(), SpendAttempt{OrgID: "org-a", APIKeyID: "key-a"})
	require.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
	m, _ = enforcedKeyMeter(t, 0)
	_, err = m.AcquireSpend(context.Background(), SpendAttempt{OrgID: "org-a", APIKeyID: "key-a", Unpriced: true})
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
}
