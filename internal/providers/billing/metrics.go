package billing

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	// unpricedRejected counts platform attempts refused before dispatch
	// because the catalog has no price for the model (reason unpriced_model).
	unpricedRejected = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "billing_unpriced_model_rejected_total",
		Help: "Platform-key attempts refused before dispatch because the model has no catalog price.",
	}, []string{"provider", "modality"})
	// unpricedAfterDispatch counts served platform attempts whose response
	// could not be priced after all: spend that went unbilled. Must stay 0.
	unpricedAfterDispatch = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "billing_unpriced_after_dispatch_total",
		Help: "Served platform-key attempts that could not be priced after dispatch; spend unbilled.",
	}, []string{"provider", "modality"})
	// usageEstimated counts served platform attempts that reported no
	// usage and were settled on the gateway's character estimate instead.
	usageEstimated = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "billing_usage_estimated_total",
		Help: "Served platform-key attempts settled on an estimate because the provider reported no usage.",
	}, []string{"provider", "modality"})
	// abortedStreamSettled counts platform streams that ended abnormally
	// (client disconnect, cancellation, timeout, upstream error) after
	// content was produced and were settled anyway. usage is "reported"
	// when the provider's usage chunk had arrived, "estimated" when the
	// character estimate was billed instead.
	abortedStreamSettled = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "billing_aborted_stream_settled_total",
		Help: "Platform-key streams that ended abnormally after producing content and were settled, by usage source.",
	}, []string{"provider", "modality", "usage"})
)
