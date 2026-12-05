// Package recovery contains versioned recovery policies and shadow accounting.
// None of these proposed prices debit customer balances or create invoices.
package recovery

import (
	"errors"
	"math/big"
	"time"
)

const PriceVersion = "proposal-2026-11-30-v2"
const GiB int64 = 1 << 30
const monthSeconds int64 = 30 * 24 * 60 * 60

type Allowance struct {
	Tier            string        `json:"tier"`
	RetainedBytes   int64         `json:"retained_bytes"`
	WorkBytes       int64         `json:"work_bytes"`
	ScanBytes       int64         `json:"scan_bytes"`
	Retention       time.Duration `json:"-"`
	RecoveryPoints  int           `json:"recovery_points"`
	CapturesPerDay  int           `json:"captures_per_day"`
	Concurrency     int           `json:"concurrency"`
	MinimumInterval time.Duration `json:"-"`
}

// ProposedAllowance is an organization-wide experimental budget. It does not
// change existing latest-workspace persistence or purchased compute limits.
func ProposedAllowance(tier string) (Allowance, error) {
	switch tier {
	case "free":
		return Allowance{tier, GiB, 32 * GiB, 100 * GiB, 24 * time.Hour, 3, 5, 1, 0}, nil
	case "basic":
		return Allowance{tier, 10 * GiB, 100 * GiB, 1024 * GiB, 7 * 24 * time.Hour, 100, 24, 2, 24 * time.Hour}, nil
	case "pro":
		return Allowance{tier, 50 * GiB, 1000 * GiB, 16 * 1024 * GiB, 30 * 24 * time.Hour, 1000, 240, 4, time.Hour}, nil
	default:
		return Allowance{}, errors.New("recovery allowances require an explicit contract for this tier")
	}
}

type Usage struct {
	// RetainedByteSeconds is an integral of uniquely referenced stored bytes.
	// It can exceed int64, so wire/storage aggregations use a decimal string.
	RetainedByteSeconds string
	// Overage integrates max(unique retained bytes - included pool, 0)
	// over time. Idle days cannot bank capacity for a later storage burst.
	StorageOverageByteSeconds string
	MaterializedBytes         int64
	RestoredBytes             int64
	PeriodSeconds             int64
}

type Estimate struct {
	PriceVersion string    `json:"price_version"`
	Shadow       bool      `json:"shadow"`
	StorageUSD   string    `json:"storage_usd"`
	WorkUSD      string    `json:"work_usd"`
	TotalUSD     string    `json:"total_usd"`
	ChargeUSD    string    `json:"charge_usd"`
	Allowance    Allowance `json:"allowance"`
}

// EstimateUsage prices unique retained bytes and successful new/restore work.
// Scans, retries, failed jobs and internal replicas are intentionally absent.
// Integer/rational arithmetic avoids intermediate overflow and float drift.
func EstimateUsage(tier string, u Usage) (Estimate, error) {
	a, err := ProposedAllowance(tier)
	if err != nil {
		return Estimate{}, err
	}
	retained, ok := new(big.Int).SetString(u.RetainedByteSeconds, 10)
	if !ok || retained.Sign() < 0 || u.MaterializedBytes < 0 || u.RestoredBytes < 0 || u.PeriodSeconds <= 0 || u.PeriodSeconds > 366*24*60*60 {
		return Estimate{}, errors.New("invalid recovery usage")
	}
	storageUnits, ok := new(big.Int).SetString(u.StorageOverageByteSeconds, 10)
	if !ok || storageUnits.Sign() < 0 || storageUnits.Cmp(retained) > 0 {
		return Estimate{}, errors.New("invalid recovery storage overage")
	}
	storage := new(big.Rat).SetFrac(storageUnits, new(big.Int).Mul(big.NewInt(GiB), big.NewInt(monthSeconds*10))) // $0.10/GiB-month
	workUnits := new(big.Int).Add(big.NewInt(u.MaterializedBytes), big.NewInt(u.RestoredBytes))
	workUnits.Sub(workUnits, big.NewInt(a.WorkBytes))
	if workUnits.Sign() < 0 {
		workUnits.SetInt64(0)
	}
	work := new(big.Rat).SetFrac(workUnits, big.NewInt(GiB*100)) // $0.01/GiB successful work
	total := new(big.Rat).Add(storage, work)
	return Estimate{PriceVersion: PriceVersion, Shadow: true, StorageUSD: storage.FloatString(6), WorkUSD: work.FloatString(6), TotalUSD: total.FloatString(6), ChargeUSD: "0.000000", Allowance: a}, nil
}

type BackupPolicy struct {
	Enabled           bool          `json:"enabled"`
	Interval          time.Duration `json:"interval"`
	Retention         time.Duration `json:"retention"`
	MaxRecoveryPoints int           `json:"max_recovery_points"`
	MaxStoredBytes    int64         `json:"max_stored_bytes"`
	MaxWorkBytes      int64         `json:"max_work_bytes"`
	BeforeRiskyAction bool          `json:"before_risky_action"`
	Required          bool          `json:"required"`
}

func ValidatePolicy(tier string, p BackupPolicy) error {
	a, err := ProposedAllowance(tier)
	if err != nil {
		return err
	}
	if !p.Enabled {
		return nil
	}
	if p.Retention <= 0 || p.Retention > a.Retention || p.MaxRecoveryPoints <= 0 || p.MaxRecoveryPoints > a.RecoveryPoints || p.MaxStoredBytes <= 0 || p.MaxStoredBytes > a.RetainedBytes || p.MaxWorkBytes <= 0 || p.MaxWorkBytes > a.ScanBytes {
		return errors.New("backup policy exceeds experimental recovery allowance")
	}
	if p.Interval < 0 || (p.Interval > 0 && (a.MinimumInterval == 0 || p.Interval < a.MinimumInterval)) {
		return errors.New("backup interval is not supported by this tier")
	}
	if p.BeforeRiskyAction && a.MinimumInterval == 0 {
		return errors.New("automatic protection is not supported by this tier")
	}
	if p.Required && !p.BeforeRiskyAction {
		return errors.New("required protection needs before_risky_action")
	}
	return nil
}
