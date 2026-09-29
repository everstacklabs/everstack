package sandbox

import (
	"errors"
	"fmt"
	"strings"
)

// ErrUnsupportedSandboxSize is returned when managed Everstack compute does
// not match one of the public, priced machine profiles or exceeds the plan's
// maximum profile. Self-hosted runtimes do not enable this policy.
var ErrUnsupportedSandboxSize = errors.New("unsupported managed sandbox size")

// MachineProfile is a priced managed-compute resource tuple. Keep this list in
// lockstep with pkg/plans/plans.json sandbox_compute_pricing.
type MachineProfile struct {
	ID       string
	CPU      float64
	MemoryMB int64
	DiskMB   int64
}

var ManagedMachineProfiles = []MachineProfile{
	{ID: "nano", CPU: 0.5, MemoryMB: 512, DiskMB: 20 * 1024},
	{ID: "small", CPU: 1, MemoryMB: 1024, DiskMB: 20 * 1024},
	{ID: "medium", CPU: 2, MemoryMB: 2048, DiskMB: 20 * 1024},
	{ID: "large", CPU: 4, MemoryMB: 4096, DiskMB: 20 * 1024},
	{ID: "xlarge", CPU: 8, MemoryMB: 8192, DiskMB: 20 * 1024},
}

var maxManagedMemoryByTier = map[string]int64{
	"free":       512,
	"basic":      1024,
	"pro":        4096,
	"enterprise": 8192,
}

func MatchManagedMachineProfile(config SandboxConfig) (MachineProfile, bool) {
	for _, profile := range ManagedMachineProfiles {
		if config.CPULimit == profile.CPU &&
			config.MemoryMB == profile.MemoryMB &&
			config.DiskMB == profile.DiskMB {
			return profile, true
		}
	}
	return MachineProfile{}, false
}

func ValidateManagedMachineProfile(config SandboxConfig, tier string) error {
	profile, ok := MatchManagedMachineProfile(config)
	if !ok {
		return fmt.Errorf(
			"%w: choose nano, small, medium, large, or xlarge; custom CPU, memory, and root disk combinations are available only on self-hosted runtimes",
			ErrUnsupportedSandboxSize,
		)
	}

	normalizedTier, maxMemory := managedMemoryCap(tier)
	if profile.MemoryMB > maxMemory {
		return fmt.Errorf(
			"%w: %s is not available on the %s plan",
			ErrUnsupportedSandboxSize,
			profile.ID,
			normalizedTier,
		)
	}
	return nil
}

// validateInstanceMachineProfile applies the same managed-compute policy to a
// persisted InstanceConfig. Create requests are validated before persistence,
// but revive and internal reprovision paths load this shape directly from the
// database and must not bypass the priced fixed-size catalog.
// NearestManagedMachineProfile returns the largest managed profile that uses
// no more CPU and no more memory than config, falling back to the smallest
// profile when config is below every one. It never sizes up: sandboxes are
// metered per vCPU-hour and GiB-hour, so rounding up would bill more than
// the stored configuration asked for. Disk is always the profile's disk,
// because managed profiles fix it.
func NearestManagedMachineProfile(config SandboxConfig) MachineProfile {
	nearest := ManagedMachineProfiles[0]
	for _, profile := range ManagedMachineProfiles[1:] {
		if profile.CPU <= config.CPULimit && profile.MemoryMB <= config.MemoryMB {
			nearest = profile
		}
	}
	return nearest
}

// NormalizeStoredMachineProfile maps a persisted sandbox size that predates
// managed machine profiles onto the nearest profile, so agents created with
// legacy sizes (for example 1 vCPU / 512 MB / 1 GB) can still be provisioned
// on managed runtimes instead of failing with ErrUnsupportedSandboxSize on
// every attempt. It is for sizes read back from storage only; explicit API
// requests must keep going through ValidateSandboxMachineProfile so callers
// learn their size is unsupported. Self-hosted runtimes accept custom sizes,
// so the config is returned unchanged there, as it is when unset (all zero)
// or already a profile. The tier check still runs afterwards, so a stored
// size above the plan's limit is reported rather than silently shrunk.
func (m *SandboxManager) NormalizeStoredMachineProfile(config SandboxConfig) (SandboxConfig, bool) {
	if m == nil || !m.managedMachineProfiles.Load() {
		return config, false
	}
	if config.CPULimit == 0 && config.MemoryMB == 0 && config.DiskMB == 0 {
		return config, false
	}
	if _, ok := MatchManagedMachineProfile(config); ok {
		return config, false
	}
	profile := NearestManagedMachineProfile(config)
	config.CPULimit = profile.CPU
	config.MemoryMB = profile.MemoryMB
	config.DiskMB = profile.DiskMB
	return config, true
}

func managedMemoryCap(tier string) (string, int64) {
	normalizedTier := strings.ToLower(strings.TrimSpace(tier))
	maxMemory, ok := maxManagedMemoryByTier[normalizedTier]
	if !ok {
		maxMemory = maxManagedMemoryByTier["free"]
	}
	return normalizedTier, maxMemory
}

// ValidateExistingManagedMachineProfile is the policy for bringing back a
// sandbox that already exists (revive, restore, repo re-prepare) rather than
// allocating a new one. Sandboxes created before managed profiles existed
// keep their saved size: resizing a snapshotted root disk is unsafe (some
// are larger than any profile's disk), and usage is metered per resource,
// so an off-catalog size still bills correctly. The plan's memory cap still
// applies. Sizes that do match a profile get the normal check.
func ValidateExistingManagedMachineProfile(config SandboxConfig, tier string) error {
	if _, ok := MatchManagedMachineProfile(config); ok {
		return ValidateManagedMachineProfile(config, tier)
	}
	normalizedTier, maxMemory := managedMemoryCap(tier)
	if config.MemoryMB > maxMemory {
		return fmt.Errorf(
			"%w: this sandbox's %d MB of memory is above the %s plan limit",
			ErrUnsupportedSandboxSize,
			config.MemoryMB,
			normalizedTier,
		)
	}
	return nil
}

func (m *SandboxManager) validateExistingInstanceMachineProfile(config InstanceConfig) error {
	if m == nil || !m.managedMachineProfiles.Load() {
		return nil
	}
	return ValidateExistingManagedMachineProfile(SandboxConfig{
		CPULimit: config.CPULimit,
		MemoryMB: config.MemoryMB,
		DiskMB:   config.DiskMB,
	}, m.resolveTenantTier(config.TenantID))
}

func (m *SandboxManager) validateInstanceMachineProfile(config InstanceConfig) error {
	return m.ValidateSandboxMachineProfile(SandboxConfig{
		CPULimit: config.CPULimit,
		MemoryMB: config.MemoryMB,
		DiskMB:   config.DiskMB,
	}, config.TenantID)
}
