package sandbox

import (
	"context"
	"time"

	"github.com/everstacklabs/everstack/pkg/plans"
	"github.com/shopspring/decimal"
)

// ProfileRate is a current, pre-credit estimate for a new managed machine.
// Existing allocations continue to use the terms pinned at allocation time.
type ProfileRate struct {
	CPUMillis, MemoryMiB          int64
	Tier, HourMicros, MonthMicros string
}

// CurrentProfileRates resolves the caller's terms once and prices the exact
// managed sizes, including their root disks. An unavailable meter is not a
// promise of free compute. The caller must never share these across tenants.
func (m *SandboxManager) CurrentProfileRates(ctx context.Context, tenant string, month time.Time) []ProfileRate {
	if month.IsZero() {
		return nil
	}
	terms, err := m.currentComputeTerms(ctx, tenant)
	if err != nil || !terms.Pricing.Enabled {
		return nil
	}
	// Unknown tiers may be negotiated or newer than this gateway. Only
	// display their rate if the operator has explicitly configured one.
	if terms.Pricing.TierMultipliers[terms.Tier] <= 0 {
		catalog, err := plans.Embedded()
		if err != nil {
			return nil
		}
		if _, ok := catalog.GetPlan(plans.CanonicalTier(terms.Tier)); !ok {
			return nil
		}
	}
	month = month.UTC()
	start := time.Date(month.Year(), month.Month(), 1, 0, 0, 0, 0, time.UTC)
	rates := make([]ProfileRate, 0, len(ManagedMachineProfiles))
	for _, p := range ManagedMachineProfiles {
		cfg := InstanceConfig{CPULimit: p.CPU, MemoryMB: p.MemoryMB, DiskMB: p.DiskMB}
		micros := func(end time.Time) string {
			cost, _ := accrueCompute(cfg, start, end, terms.Pricing, terms.multiplier())
			return cost.total().Shift(6).DivRound(secondsPerHour, 0).String()
		}
		cpu := decimal.NewFromFloat(p.CPU).Shift(3)
		if !cpu.IsInteger() {
			continue
		}
		rates = append(rates, ProfileRate{
			CPUMillis: cpu.IntPart(), MemoryMiB: p.MemoryMB, Tier: terms.Tier,
			HourMicros: micros(start.Add(time.Hour)), MonthMicros: micros(start.AddDate(0, 1, 0)),
		})
	}
	return rates
}
