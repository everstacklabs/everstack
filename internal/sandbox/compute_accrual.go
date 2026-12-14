package sandbox

import (
	"errors"
	"math"
	"time"

	"github.com/shopspring/decimal"
)

// Keep (hourly USD × billable seconds) as a decimal until all windows
// have been added. Dividing by 3600 earlier loses ties even with a decimal
// if an operator chooses a rate with a recurring per-second expansion.
type computeAccrual struct {
	cpu, memory, disk, platform decimal.Decimal
}

var secondsPerHour = decimal.NewFromInt(3600)

func accrueCompute(cfg InstanceConfig, start, end time.Time, p SandboxPricingConfig, multiplier float64) (computeAccrual, int64) {
	if start.IsZero() || end.IsZero() || !end.After(start) {
		return computeAccrual{}, 0
	}
	elapsed := end.Sub(start)
	seconds := int64(elapsed / time.Second)
	if elapsed%time.Second != 0 {
		seconds++
	}
	if !p.Enabled {
		return computeAccrual{}, seconds
	}
	if multiplier <= 0 {
		multiplier = 1
	}
	factor := decimal.NewFromInt(seconds).Mul(decimal.NewFromFloat(multiplier))
	cpu, mem, disk := cfg.BillableResources()
	return computeAccrual{
		cpu:      decimal.NewFromFloat(cpu).Mul(decimal.NewFromFloat(p.CPUPerHourUSD)).Mul(factor),
		memory:   billableGiB(mem).Mul(decimal.NewFromFloat(p.MemoryGBPerHourUSD)).Mul(factor),
		disk:     diskHourlyUSD(disk, p).Mul(factor),
		platform: decimal.NewFromFloat(p.PlatformFeePerHourUSD).Mul(factor),
	}, seconds
}

func billableGiB(mib int64) decimal.Decimal {
	// 1 / 1024 has exactly ten decimal places.
	return decimal.NewFromInt(mib).DivRound(decimal.NewFromInt(1024), 10)
}

// The first band is included and the premium applies only above its
// threshold. A legacy configuration with no bands bills at the base rate.
func diskHourlyUSD(diskMB int64, p SandboxPricingConfig) decimal.Decimal {
	if diskMB <= 0 || p.DiskGBPerHourUSD <= 0 {
		return decimal.Zero
	}
	included := decimal.NewFromFloat(math.Max(0, p.IncludedDiskGiB))
	threshold := decimal.NewFromFloat(p.DiskTier2ThresholdGiB)
	size := billableGiB(diskMB)
	if size.LessThanOrEqual(included) {
		return decimal.Zero
	}
	units := size.Sub(included)
	if threshold.GreaterThan(included) && size.GreaterThan(threshold) && p.DiskTier2Multiplier > 0 {
		units = threshold.Sub(included).Add(size.Sub(threshold).Mul(decimal.NewFromFloat(p.DiskTier2Multiplier)))
	}
	return units.Mul(decimal.NewFromFloat(p.DiskGBPerHourUSD))
}

func (a computeAccrual) total() decimal.Decimal {
	return a.cpu.Add(a.memory).Add(a.disk).Add(a.platform)
}

// The JSON supplement lets a closed row replace its live contribution
// exactly. Keep the original dollar fields for older readers and exports.
func (a computeAccrual) stored() map[string]string {
	return map[string]string{
		"gross":  a.total().String(),
		"cpu":    a.cpu.String(),
		"memory": a.memory.String(),
		"other":  a.disk.Add(a.platform).String(),
	}
}

func displayUSD(accrual decimal.Decimal) float64 {
	return accrual.DivRound(secondsPerHour, 24).InexactFloat64()
}

func (a computeAccrual) breakdown() sandboxUsageCostBreakdown {
	return sandboxUsageCostBreakdown{
		CPUUSD: displayUSD(a.cpu), MemoryUSD: displayUSD(a.memory), DiskUSD: displayUSD(a.disk),
		PlatformUSD: displayUSD(a.platform), TotalUSD: displayUSD(a.total()),
	}
}

func computeMicros(accrual decimal.Decimal) (int64, error) {
	rounded := accrual.Shift(6).DivRound(secondsPerHour, 0)
	if rounded.IsNegative() || rounded.GreaterThan(decimal.NewFromInt(math.MaxInt64)) {
		return 0, errors.New("invalid cumulative compute price")
	}
	return rounded.IntPart(), nil
}
