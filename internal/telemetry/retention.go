package telemetry

import (
	"context"

	"github.com/everstacklabs/everstack/internal/retention"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// Check the server's request policy before recording or queueing any content.
// An upstream sampled traceparent cannot override the organization's policy.
type retentionSampler struct{}

func (retentionSampler) ShouldSample(p sdktrace.SamplingParameters) sdktrace.SamplingResult {
	if retention.Enabled(p.ParentContext) {
		return sdktrace.SamplingResult{Decision: sdktrace.Drop}
	}
	return sdktrace.AlwaysSample().ShouldSample(p)
}

func (retentionSampler) Description() string { return "OrganizationDataRetention" }

type retentionLogProcessor struct{ sdklog.Processor }

func (p retentionLogProcessor) OnEmit(ctx context.Context, record *sdklog.Record) error {
	if retention.ProtectLogs(ctx) {
		return nil
	}
	return p.Processor.OnEmit(ctx, record)
}
