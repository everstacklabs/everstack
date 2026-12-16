package sandbox

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestCurrentProfileRates(t *testing.T) {
	// The local date is March 1. The UTC month is February in a leap year.
	when := time.Date(2028, 3, 1, 1, 0, 0, 0, time.FixedZone("east", 5*3600))
	var m *SandboxManager
	require.Nil(t, m.CurrentProfileRates(t.Context(), "one", when))
	m = &SandboxManager{}
	m.SetComputeTierResolver(func(context.Context, string) (string, error) { return "pro", nil })
	require.Empty(t, m.CurrentProfileRates(t.Context(), "one", when))
	m.globalConfig.Pricing = SandboxPricingConfig{
		Enabled: true, Currency: "USD", CPUPerHourUSD: 0.04, MemoryGBPerHourUSD: 0.02,
		DiskGBPerHourUSD: 0.001, IncludedDiskGiB: 10, PlatformFeePerHourUSD: 0.000001,
		TierMultipliers: map[string]float64{"pro": 0.5},
	}
	rates := m.CurrentProfileRates(t.Context(), "one", when)
	require.Len(t, rates, len(ManagedMachineProfiles))
	// Nano uses 0.5 CPU, 0.5 GiB memory, 20 GiB disk and a platform fee.
	// The exact hourly price is 20,000.5 micros. Round only after accrual.
	require.Contains(t, rates, ProfileRate{CPUMillis: 500, MemoryMiB: 512, Tier: "pro",
		HourMicros: "20001", MonthMicros: "13920348"})
	require.Empty(t, m.CurrentProfileRates(t.Context(), "", when))
	require.Empty(t, m.CurrentProfileRates(t.Context(), "one", time.Time{}))
	m.SetComputeTierResolver(func(context.Context, string) (string, error) { return "", errors.New("unavailable") })
	require.Empty(t, m.CurrentProfileRates(t.Context(), "one", when))
}
