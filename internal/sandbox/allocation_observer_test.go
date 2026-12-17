package sandbox

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func TestObservedResourcesUsesMeterTerms(t *testing.T) {
	p := DefaultGlobalSandboxConfig().Pricing
	p.Enabled = true
	for _, tier := range []string{"free", "basic", "pro", "enterprise"} {
		terms := computeTerms{Version: 1, Tier: tier, Pricing: p}
		raw, err := json.Marshal(terms)
		require.NoError(t, err)
		for _, shape := range ManagedMachineProfiles {
			cfg := InstanceConfig{CPULimit: shape.CPU, MemoryMB: shape.MemoryMB, DiskMB: shape.DiskMB}
			for _, ceiling := range []*MeteredResources{nil, {CPULimit: .125, MemoryMB: 256, DiskMB: 1024}} {
				cfg.Metered = ceiling
				r := ObservedResources(cfg, "firecracker-agent", raw)
				require.Equal(t, shape.CPU, r.CPU)
				require.Equal(t, shape.MemoryMB, r.MemoryMiB)
				require.Equal(t, shape.DiskMB, r.DiskMiB)
				require.Equal(t, LinuxCPUClass, r.Class)
				hourly, err := decimal.NewFromString(r.HourlyUSD)
				require.NoError(t, err)
				start := time.Date(2028, time.February, 1, 0, 0, 0, 0, time.UTC)
				for _, end := range []time.Time{start.Add(time.Nanosecond), start.Add(1537 * time.Millisecond), start.Add(time.Hour), start.AddDate(0, 1, 0)} {
					a, seconds := accrueCompute(cfg, start, end, p, terms.multiplier())
					require.True(t, a.total().Equal(hourly.Mul(decimal.NewFromInt(seconds))))
				}
			}
		}
	}
	require.Empty(t, ObservedResources(InstanceConfig{}, "docker", nil).HourlyUSD)
	require.Empty(t, ObservedResources(InstanceConfig{}, "docker", []byte("{}")).Class)
}

type failingAllocationObserver struct{}

func (failingAllocationObserver) ObserveAllocation(AllocationProof) { panic("telemetry failure") }

func TestAllocationObserverNilAndFaultIsolation(t *testing.T) {
	m := &SandboxManager{}
	require.Nil(t, m.allocationObserver.Load())
	SetAllocationObserver(m, failingAllocationObserver{})
	w := pinnedComputeWindow{observer: *m.allocationObserver.Load()}
	require.NotPanics(t, func() { w.observe("id", InstanceConfig{}) })
	SetAllocationObserver(m, nil)
	require.Nil(t, m.allocationObserver.Load())
}

type tenantAllocationObserver struct {
	tenant string
	proofs []AllocationProof
}

func (o *tenantAllocationObserver) ObservesTenant(tenant string) bool { return tenant == o.tenant }
func (o *tenantAllocationObserver) ObserveAllocation(p AllocationProof) {
	o.proofs = append(o.proofs, p)
}

// A settlement for an instance the observer does not record derives no
// resources and hands over no proof.
func TestAllocationObserverSkipsUnobservedInstances(t *testing.T) {
	o := &tenantAllocationObserver{tenant: "one"}
	start := time.Date(2028, time.February, 1, 0, 0, 0, 0, time.UTC)
	w := pinnedComputeWindow{observer: o, InstanceID: "two", TenantID: "legacy", Incarnation: "inc", Start: start, End: start.Add(time.Hour)}
	w.observe("id", InstanceConfig{CPULimit: 1, MemoryMB: 512})
	require.Empty(t, o.proofs)
	w.InstanceID = "one"
	w.observe("id", InstanceConfig{CPULimit: 1, MemoryMB: 512})
	require.Len(t, o.proofs, 1)
	require.Equal(t, "one", o.proofs[0].InstanceID)
}
