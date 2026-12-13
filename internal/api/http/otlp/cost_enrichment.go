package otlp

import (
	"github.com/everstacklabs/everstack/internal/telemetry/metrics"
	"github.com/everstacklabs/everstack/internal/telemetry/modelusage"
)

// enrichSpanCost prices an individual model call using the same conventions as
// read-time attribution of legacy telemetry. Supplied amounts always win.
func enrichSpanCost(attrs map[string]string) {
	modelusage.Enrich(attrs, "catalog.ingest", metrics.CalculateUsageCost)
}
