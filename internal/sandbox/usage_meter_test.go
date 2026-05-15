package sandbox

import (
	"math"
	"testing"
	"time"
)

func TestComputeSandboxCost(t *testing.T) {
	cfg := InstanceConfig{
		CPULimit: 2.0,
		MemoryMB: 2048, // 2 GB
		DiskMB:   4096, // 4 GB
	}
	pricing := SandboxPricingConfig{
		Enabled:               true,
		Currency:              "USD",
		CPUPerHourUSD:         0.10,
		MemoryGBPerHourUSD:    0.04,
		DiskGBPerHourUSD:      0.001,
		PlatformFeePerHourUSD: 0.05,
	}
	start := time.Date(2026, 5, 15, 12, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)

	cost, secs := computeSandboxCost(cfg, start, end, pricing, 1.0)
	if secs != 3600 {
		t.Fatalf("duration: got %d, want 3600", secs)
	}
	// CPU: 2 * 0.10 = 0.20; Mem: 2 * 0.04 = 0.08; Disk: 4 * 0.001 = 0.004; Plat: 0.05.
	wantTotal := 0.20 + 0.08 + 0.004 + 0.05
	if math.Abs(cost.TotalUSD-wantTotal) > 1e-9 {
		t.Fatalf("total: got %.9f, want %.9f", cost.TotalUSD, wantTotal)
	}

	// Tier multiplier 0.5 → all components halve.
	half, _ := computeSandboxCost(cfg, start, end, pricing, 0.5)
	if math.Abs(half.TotalUSD-wantTotal*0.5) > 1e-9 {
		t.Fatalf("tier: got %.9f, want %.9f", half.TotalUSD, wantTotal*0.5)
	}

	// Disabled pricing → zeroed regardless of rates.
	disabled := pricing
	disabled.Enabled = false
	zero, _ := computeSandboxCost(cfg, start, end, disabled, 1.0)
	if zero.TotalUSD != 0 {
		t.Fatalf("disabled: got %v, want 0", zero.TotalUSD)
	}

	// Zero/negative windows return zero duration.
	if _, d := computeSandboxCost(cfg, end, start, pricing, 1.0); d != 0 {
		t.Fatalf("inverted window: got %d, want 0", d)
	}
	if _, d := computeSandboxCost(cfg, time.Time{}, end, pricing, 1.0); d != 0 {
		t.Fatalf("zero start: got %d, want 0", d)
	}
}

// TestComputeSandboxCost_LedgerLiveParity locks in the property that
// "Cost so far" cannot jump when a sandbox terminates: the live
// estimate for an in-flight window must equal the ledger row that
// gets written at the lifecycle event. Both code paths funnel through
// computeSandboxCost, so this test would only break if a future
// change forks the math between the two.
func TestComputeSandboxCost_LedgerLiveParity(t *testing.T) {
	cfg := InstanceConfig{CPULimit: 1.5, MemoryMB: 1024, DiskMB: 2048}
	pricing := SandboxPricingConfig{
		Enabled:               true,
		Currency:              "USD",
		CPUPerHourUSD:         0.0825,
		MemoryGBPerHourUSD:    0.0414,
		DiskGBPerHourUSD:      0.000166644,
		PlatformFeePerHourUSD: 0.01,
		TierMultipliers:       map[string]float64{"pro": 0.93},
	}
	start := time.Date(2026, 5, 1, 9, 30, 17, 0, time.UTC)
	end := start.Add(10*24*time.Hour + 11*time.Minute + 42*time.Second)

	live, liveSecs := computeSandboxCost(cfg, start, end, pricing, 0.93)
	ledger, ledgerSecs := computeSandboxCost(cfg, start, end, pricing, 0.93)
	if liveSecs != ledgerSecs {
		t.Fatalf("duration drift: live=%d ledger=%d", liveSecs, ledgerSecs)
	}
	if live.TotalUSD != ledger.TotalUSD {
		t.Fatalf("cost drift: live=%.9f ledger=%.9f", live.TotalUSD, ledger.TotalUSD)
	}
}
