package tracing

import (
	"context"
	"errors"
	"testing"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/telemetry"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

type failingExplainProvider struct{ fakeStreamProvider }

func (failingExplainProvider) Chat(context.Context, gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	return gw.ChatCompletionResponse{}, errors.New("upstream failed")
}

func TestChatFeatureSpanAttribute(t *testing.T) {
	previous := telemetry.GetGlobalTracingConfig()
	telemetry.SetGlobalTracingConfig(&telemetry.TracingConfig{TraceProviderCalls: true})
	defer telemetry.SetGlobalTracingConfig(previous)
	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	previousTP := telemetry.GetGlobalTracerProvider()
	telemetry.SetGlobalTracerProvider(tp)
	defer telemetry.SetGlobalTracerProvider(previousTP)
	defer tp.Shutdown(context.Background())
	for _, feature := range []string{"", "issues.explain"} {
		ctx := contextkeys.WithTenantID(context.Background(), "tenant-a")
		if feature != "" {
			ctx = contextkeys.WithFeature(ctx, feature)
		}
		_, err := NewMiddleware(failingExplainProvider{}).Chat(ctx, gw.ChatCompletionRequest{Model: "gpt-test"})
		if err == nil {
			t.Fatal("expected upstream failure")
		}
	}
	spans := exporter.GetSpans()
	if len(spans) != 2 {
		t.Fatal(len(spans))
	}
	for n, span := range spans {
		attrs := map[string]string{}
		for _, kv := range span.Attributes {
			attrs[string(kv.Key)] = kv.Value.AsString()
		}
		want := ""
		if n == 1 {
			want = "issues.explain"
		}
		if attrs["everstack.feature"] != want || attrs["tenant.id"] != "tenant-a" {
			t.Fatalf("%v", attrs)
		}
	}
}
