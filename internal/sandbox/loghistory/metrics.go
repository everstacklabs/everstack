package loghistory

import "github.com/prometheus/client_golang/prometheus"

type recorderMetric struct {
	desc  *prometheus.Desc
	value func(Stats) int64
}

var recorderMetrics = []recorderMetric{
	{historyMetric("rows_written", "Sandbox log history rows written."), func(s Stats) int64 { return s.RowsWritten }},
	{historyMetric("blocks_dropped", "Sandbox log history event or exec blocks dropped."), func(s Stats) int64 { return s.BlocksDropped }},
	{historyMetric("rows_dropped", "Sandbox log history rendered rows dropped."), func(s Stats) int64 { return s.RowsDropped }},
	{historyMetric("budget_hits", "Sandbox log history output budget hits."), func(s Stats) int64 { return s.BudgetHits }},
	{historyMetric("flush_errors", "Sandbox log history flushes that failed."), func(s Stats) int64 { return s.FlushErrors }},
	{historyMetric("policy_skipped", "Sandbox log history policy checks that declined persistence."), func(s Stats) int64 { return s.PolicySkipped }},
}

func historyMetric(name, help string) *prometheus.Desc {
	return prometheus.NewDesc("everstack_sandbox_log_history_"+name+"_total", help, nil, nil)
}

type recorderCollector struct{ recorder *Recorder }

// MetricsCollector exports recorder counters to the gateway's metrics registry.
func (r *Recorder) MetricsCollector() prometheus.Collector {
	return recorderCollector{recorder: r}
}

func (c recorderCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, metric := range recorderMetrics {
		ch <- metric.desc
	}
}

func (c recorderCollector) Collect(ch chan<- prometheus.Metric) {
	stats := c.recorder.Stats()
	for _, metric := range recorderMetrics {
		ch <- prometheus.MustNewConstMetric(metric.desc, prometheus.CounterValue, float64(metric.value(stats)))
	}
}
