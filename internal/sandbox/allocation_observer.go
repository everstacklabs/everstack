package sandbox

import "time"

// AllocationProof is the limited projection available after the first stop
// has been pinned, before settlement clears the allocation's identity.
// InstanceID is the managed instance. MeterTenantID can be a legacy alias.
type AllocationProof struct {
	InstanceID, MeterTenantID, SandboxID, Incarnation string
	Start, End                                        time.Time
	Resources                                         AllocationResources
}

// AllocationResources separates physical dimensions from the immutable
// effective hourly rate. An empty rate means the opening quote was absent
// or invalid. A measured zero is "0".
type AllocationResources struct {
	Class              string
	CPU                float64
	MemoryMiB, DiskMiB int64
	HourlyUSD          string
}

// ObservedResources never resolves a new price or writes billing terms.
// Keep the same decimal numerator, billing ceilings and disk bands as the
// meter. Only these fields can leave the metering path.
func ObservedResources(cfg InstanceConfig, backend string, savedTerms []byte) AllocationResources {
	r := AllocationResources{Class: cfg.MachineClass, CPU: cfg.CPULimit, MemoryMiB: cfg.MemoryMB, DiskMiB: cfg.DiskMB}
	if r.Class == "" && (backend == "firecracker" || backend == "firecracker-agent") {
		r.Class = LinuxCPUClass
	}
	if t, err := decodeComputeTerms(savedTerms); err == nil {
		start := time.Unix(0, 0)
		a, _ := accrueCompute(cfg, start, start.Add(time.Second), t.Pricing, t.multiplier())
		r.HourlyUSD = a.total().String()
	}
	return r
}

// AllocationObserver must only enqueue a bounded in-memory observation. The
// caller may hold the manager mutex and must never wait on a database flush.
type AllocationObserver interface {
	ObserveAllocation(AllocationProof)
}

// An observer may also report which managed instances it records. Every
// other settlement derives no resources and hands over no proof.
type tenantAllocationFilter interface {
	ObservesTenant(instanceID string) bool
}

// SetAllocationObserver installs an optional observer. A nil observer keeps
// the original pin query and performs no extra work at settlement.
func SetAllocationObserver(m *SandboxManager, observer AllocationObserver) {
	if observer == nil {
		m.allocationObserver.Store(nil)
		return
	}
	m.allocationObserver.Store(&observer)
}

// HasAllocationObserver reports whether an optional observer is installed.
func (m *SandboxManager) HasAllocationObserver() bool {
	return m.allocationObserver.Load() != nil
}

func (w pinnedComputeWindow) observe(id string, cfg InstanceConfig) {
	// A fault in optional telemetry cannot prevent the billing transaction.
	defer func() { _ = recover() }()
	if f, ok := w.observer.(tenantAllocationFilter); ok && !f.ObservesTenant(w.InstanceID) {
		return
	}
	w.observer.ObserveAllocation(AllocationProof{
		InstanceID: w.InstanceID, MeterTenantID: w.TenantID, SandboxID: id, Incarnation: w.Incarnation,
		Start: w.Start, End: w.End, Resources: ObservedResources(cfg, w.Backend, w.Terms),
	})
}
