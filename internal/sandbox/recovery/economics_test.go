package recovery

import (
	"math/big"
	"testing"
	"time"
)

func TestEstimateUsageOnlySuccessfulWorkAndRetainedBytes(t *testing.T) {
	retained := new(big.Int).Mul(big.NewInt(11*GiB), big.NewInt(monthSeconds)).String()
	overage := new(big.Int).Mul(big.NewInt(GiB), big.NewInt(monthSeconds)).String()
	e, err := EstimateUsage("basic", Usage{retained, overage, 100 * GiB, GiB, monthSeconds})
	if err != nil {
		t.Fatal(err)
	}
	if e.StorageUSD != "0.100000" || e.WorkUSD != "0.010000" || e.TotalUSD != "0.110000" {
		t.Fatalf("wrong estimate: %+v", e)
	}
	if !e.Shadow || e.ChargeUSD != "0.000000" {
		t.Fatal("proposal activated customer charges")
	}
	zero, err := EstimateUsage("free", Usage{"0", "0", 0, 0, monthSeconds})
	if err != nil || zero.TotalUSD != "0.000000" {
		t.Fatal("idle organization has usage")
	}
}

func TestEstimateUsageRejectsInvalidValues(t *testing.T) {
	for _, u := range []Usage{{"-1", "0", 0, 0, 1}, {"invalid", "0", 0, 0, 1}, {"0", "0", -1, 0, 1}, {"0", "0", 0, -1, 1}, {"0", "0", 0, 0, 0}, {"0", "1", 0, 0, 1}, {"0", "-1", 0, 0, 1}} {
		if _, err := EstimateUsage("free", u); err == nil {
			t.Fatalf("accepted %+v", u)
		}
	}
	if _, err := EstimateUsage("enterprise", Usage{"0", "0", 0, 0, 1}); err == nil {
		t.Fatal("invented enterprise contract")
	}
}

func TestBackupPolicyFreeManualOnlyAndPaidBudgetCaps(t *testing.T) {
	p := BackupPolicy{Enabled: true, Retention: 24 * time.Hour, MaxRecoveryPoints: 3, MaxStoredBytes: GiB, MaxWorkBytes: 10 * GiB}
	if err := ValidatePolicy("free", p); err != nil {
		t.Fatal(err)
	}
	p.Interval = time.Hour
	if err := ValidatePolicy("free", p); err == nil {
		t.Fatal("free tier admitted scheduled cost")
	}
	p.Interval = 24 * time.Hour
	if err := ValidatePolicy("basic", p); err != nil {
		t.Fatal(err)
	}
	p.MaxStoredBytes = 11 * GiB
	if err := ValidatePolicy("basic", p); err == nil {
		t.Fatal("uncapped paid storage")
	}
}
