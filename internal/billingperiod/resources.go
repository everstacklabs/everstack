package billingperiod

import "time"

// ResourceCounts is a snapshot of per-instance resource counts that gets
// piggybacked on usage reports for historical chart data in the cloud.
type ResourceCounts struct {
	ObservedAt time.Time
	// Missing readings are never used to start or advance a meter.
	UnavailableMetrics  []string
	Agents              int64
	PersistentAgents    int64
	ConcurrentRunning   int64
	ConcurrentSandboxes int64
	DatasetItems        int64
	EvalRunsMonthly     int64
	AnnotationQueues    int64
	ChannelBindings     int64
	MessagesMonthly     int64
	StorageBytes        int64
	// Cumulative sandbox network data transfer this period (bytes).
	// These are flow metrics (period totals), not point-in-time gauges.
	NetworkRxBytes int64
	NetworkTxBytes int64
	// Lifetime-monotonic sandbox compute meters. The central billing service
	// converts these to billing-period deltas using a durable watermark.
	SandboxComputeSeconds    int64
	SandboxComputeCostMicros int64
	// Lifetime-monotonic hosted-browser lease meters. Idle pool capacity is
	// excluded; a lease starts when a session binds and ends on release.
	BrowserRuntimeSeconds    int64
	BrowserRuntimeCostMicros int64
}

// UnavailableResources returns a fresh set when the reporter has no
// database or resource collector at all.
func UnavailableResources() ResourceCounts {
	return ResourceCounts{UnavailableMetrics: []string{
		"AGENTS", "PERSISTENT_AGENTS", "CONCURRENT_RUNNING", "CONCURRENT_SANDBOXES",
		"DATASET_ITEMS", "EVAL_RUNS_MONTHLY", "ANNOTATION_QUEUES", "CHANNEL_BINDINGS",
		"MESSAGES_MONTHLY", "STORAGE_BYTES", "network_rx_bytes", "network_tx_bytes",
		"sandbox_compute_seconds", "sandbox_compute_cost_micros", "browser_runtime_seconds", "browser_runtime_cost_micros",
	}}
}
