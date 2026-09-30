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
)
