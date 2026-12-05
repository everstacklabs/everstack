package billingmeter

import (
	"context"
	"errors"
	"strings"

	"connectrpc.com/connect"
)

// AcquireSpend is the enforcing admission path. API-key budgets always block;
// the existing rollout flag still controls organization-wide v2 budgets. A cold
// or expired state is refreshed synchronously, rather than admitting the first
// request of every new process without checking its budget. On failure a known
// state remains usable with local settlements; with no state admission fails
// closed. This is a dispatch cutoff, not cancellation of already running work.
func (m *Meter) AcquireSpend(ctx context.Context, a SpendAttempt) (pending PendingSpend, err error) {
	if !m.Active() {
		return PendingSpend{}, nil
	}
	if a.APIKeyID == "" && !SpendLimitEnforced() {
		return m.AdmitSpend(ctx, a), nil
	}
	a.OrgID = strings.TrimSpace(a.OrgID)
	if a.OrgID == "" {
		return pending, spendUnavailable()
	}
	now := m.spendClock()
	st, ok, fresh, _ := m.spendV2.lookup(a.OrgID, now)
	if !fresh {
		select {
		case <-ctx.Done():
			return pending, ctx.Err()
		case res := <-m.spendV2.load(ctx, m.billingDB, a.OrgID, now, m.pruneSpendLocal):
			if res.Err == nil {
				st, ok = res.Val.(SpendV2State), true
			} else if !ok {
				return pending, spendUnavailable()
			}
		}
	}
	// New per-key limits are effective without a deployment-wide flag. Org
	// limits retain their existing rollout control. Internal calls may bypass
	// org limits, but never a key budget inherited from an authenticated call.
	limits := make([]SpendV2Limit, 0, len(st.Limits))
	for _, l := range st.Limits {
		if l.APIKeyID != "" || (SpendLimitEnforced() && !a.Internal) {
			limits = append(limits, l)
		}
	}
	st.Limits = limits
	a.EstimateMicros = max(0, a.EstimateMicros)
	orgP, keyP := m.spendPending.add(a.OrgID, a.APIKeyID, a.EstimateMicros)
	pending = PendingSpend{org: a.OrgID, key: a.APIKeyID, micros: a.EstimateMicros}
	defer func() {
		if recover() != nil {
			err = spendUnavailable()
		}
		if err != nil {
			m.ReleaseSpend(pending)
			pending = PendingSpend{}
		}
	}()
	day, month := spendPeriodStarts(now)
	local := m.spendLocal.sums(a.OrgID, a.APIKeyID, st.Watermark, day, month)
	decision := EvaluateSpendV2(st, now, a.APIKeyID, local, orgP, keyP)
	if decision.Hot {
		m.spendV2.markHot(a.OrgID)
	}
	outcome := decision.Outcome
	if decision.Limit != nil {
		outcome = SpendOutcomeBlocked
	}
	spendLimitEvaluated.WithLabelValues("enforce", outcome, decision.Scope, SpendBasisAllInference).Inc()
	if l := decision.Limit; l != nil {
		return pending, SpendV2LimitError(*l, now)
	}
	if a.Unpriced {
		for _, l := range limits {
			if l.APIKeyID == a.APIKeyID && a.APIKeyID != "" {
				return pending, connect.NewError(connect.CodeFailedPrecondition, errors.New("this operation has no spend estimate; use priced chat, Responses, or embeddings with a spend-limited API key"))
			}
		}
	}
	return pending, nil
}

func spendUnavailable() error {
	return connect.NewError(connect.CodeUnavailable, errors.New("spend limits could not be checked; retry shortly"))
}
