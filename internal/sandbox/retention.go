package sandbox

import "time"

// RetentionResolver resolves the idle retention duration for a given tenant.
// Implementations can look up the tenant's plan tier and return the
// corresponding retention. When no resolver is wired the manager falls back
// to GlobalSandboxConfig.DefaultIdleRetentionSecs.
type RetentionResolver interface {
	ResolveIdleRetention(tenantID string) time.Duration
}

// StopRetentionResolver resolves how long a stopped sandbox remains revivable.
// This is optional; when not provided, manager lifecycle logic falls back to
// tier defaults.
type StopRetentionResolver interface {
	ResolveStopRetention(tenantID string) time.Duration
}

// DefaultRetentionMap maps plan tiers to their idle retention durations.
// A value of 0 means no expiration (sandbox lives forever until manually destroyed).
var DefaultRetentionMap = map[string]time.Duration{
	"free":       1 * 24 * time.Hour, // 1 day
	"basic":      7 * 24 * time.Hour, // 7 days
	"pro":        0,                  // no expiration
	"enterprise": 0,                  // no expiration
}

// DefaultStopRetentionMap maps plan tiers to the duration a stopped sandbox
// remains revivable before being automatically terminated.
var DefaultStopRetentionMap = map[string]time.Duration{
	"free":  3 * 24 * time.Hour,  // 3 days
	"basic": 30 * 24 * time.Hour, // 30 days
	"pro":   90 * 24 * time.Hour, // 90 days
}

// StaticRetentionResolver is a simple fallback that always returns the same
// duration regardless of tenant. Used when no license monitor is wired.
type StaticRetentionResolver struct {
	Duration time.Duration
}

func (s *StaticRetentionResolver) ResolveIdleRetention(_ string) time.Duration {
	return s.Duration
}

// ResolveStopRetention returns the revivable-until duration for a stopped sandbox.
func ResolveStopRetention(planTier string) time.Duration {
	if d, ok := DefaultStopRetentionMap[planTier]; ok {
		return d
	}
	return DefaultStopRetentionMap["free"]
}
