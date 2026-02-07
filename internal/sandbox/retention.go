package sandbox

import "time"

// RetentionResolver resolves the idle retention duration for a given tenant.
// Implementations can look up the tenant's plan tier and return the
// corresponding retention. When no resolver is wired the manager falls back
// to GlobalSandboxConfig.DefaultIdleRetentionSecs.
type RetentionResolver interface {
	ResolveIdleRetention(tenantID string) time.Duration
}

// DefaultRetentionMap maps plan tiers to their idle retention durations.
var DefaultRetentionMap = map[string]time.Duration{
	"free":  30 * 24 * time.Hour,  // 30 days
	"basic": 90 * 24 * time.Hour,  // 90 days
	"pro":   180 * 24 * time.Hour, // 6 months
}

// StaticRetentionResolver is a simple fallback that always returns the same
// duration regardless of tenant. Used when no license monitor is wired.
type StaticRetentionResolver struct {
	Duration time.Duration
}

func (s *StaticRetentionResolver) ResolveIdleRetention(_ string) time.Duration {
	return s.Duration
}
