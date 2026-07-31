package enterprise

var CEUsageLimits = map[UsageType]int64{
	UsageTypeRPM:                 60,
	UsageTypeTokens:              1_000_000,
	UsageTypeRequests:            10_000,
	UsageTypeStorageBytes:        524_288_000,
	UsageTypeHostedSites:         3,
	UsageTypeHostingStorageBytes: 524_288_000,
	UsageTypeDatasetItems:        1_000,
	UsageTypeEvalRunsMonthly:     5,
	UsageTypeAnnotationQueues:    1,
	UsageTypeAgents:              3,
	UsageTypePersistentAgents:    1,
	UsageTypeConcurrentRunning:   1,
	UsageTypeConcurrentSandboxes: 10,
	UsageTypeConcurrentBrowsers:  2,
	UsageTypeBrowserSessionMax:   900,
	UsageTypeSandboxMemoryMB:     512,
	UsageTypeSpawnDepth:          1,
	UsageTypeSessionRetention:    7,
}

var ceFeatures = map[string]bool{
	"core_api":            true,
	"persistent_agents":   true,
	"persistent_troopers": true, // legacy alias of persistent_agents
	"browser_headed":      false,
	"evaluations":         true, // free plan grants DATASET_ITEMS/EVAL_RUNS limits
	"alerts":              false,
	"sandbox_firecracker": true,
	"memory_external":     false,
}

// CEFeatureEnabled reports whether a feature key is available under CE
// entitlements (no license). Registered keys follow the free plan's flags;
// unregistered keys default to enabled so an incomplete feature registry
// cannot brick free instances.
func CEFeatureEnabled(key string) bool {
	if enabled, ok := ceFeatures[key]; ok {
		return enabled
	}
	return true
}
