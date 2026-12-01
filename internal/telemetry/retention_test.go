package telemetry

import (
	"context"
	"github.com/everstacklabs/everstack/internal/retention"
	"go.opentelemetry.io/otel/attribute"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"testing"
)

func TestZeroRetentionTelemetryIsRequestScoped(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSampler(retentionSampler{}), sdktrace.WithSyncer(exporter))
	defer tp.Shutdown(t.Context())
	sampledParent := trace.NewSpanContext(trace.SpanContextConfig{TraceID: trace.TraceID{1}, SpanID: trace.SpanID{1}, TraceFlags: trace.FlagsSampled, Remote: true})
	ctx := trace.ContextWithRemoteSpanContext(retention.WithPolicy(t.Context(), true), sampledParent)
	_, span := tp.Tracer("test").Start(ctx, "private-canary", trace.WithAttributes(attribute.String("body", "private-canary")))
	if span.IsRecording() {
		t.Fatal("sampled parent bypassed retention policy")
	}
	span.End()
	_, normal := tp.Tracer("test").Start(retention.WithPolicy(t.Context(), false), "normal-request")
	if !normal.IsRecording() {
		t.Fatal("another organization's telemetry was disabled")
	}
	normal.End()
	spans := exporter.GetSpans()
	if len(spans) != 1 || spans[0].Name != "normal-request" {
		t.Fatalf("exported spans: %+v", spans)
	}
	sink := &retentionTestLogProcessor{}
	p := retentionLogProcessor{Processor: sink}
	if err := p.OnEmit(ctx, &sdklog.Record{}); err != nil {
		t.Fatal(err)
	}
	if err := p.OnEmit(retention.WithPolicy(t.Context(), false), &sdklog.Record{}); err != nil {
		t.Fatal(err)
	}
	if sink.count != 1 {
		t.Fatalf("queued %d records", sink.count)
	}
}

type retentionTestLogProcessor struct{ count int }

func (p *retentionTestLogProcessor) OnEmit(context.Context, *sdklog.Record) error {
	p.count++
	return nil
}
func (*retentionTestLogProcessor) Shutdown(context.Context) error   { return nil }
func (*retentionTestLogProcessor) ForceFlush(context.Context) error { return nil }
