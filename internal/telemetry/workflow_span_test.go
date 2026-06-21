package telemetry

import (
	"context"
	"testing"

	attrs "github.com/everstacklabs/everstack/internal/telemetry/attributes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestStartWorkflowNodeSpan(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	prev := GetGlobalTracerProvider()
	SetGlobalTracerProvider(tp)
	defer SetGlobalTracerProvider(prev)

	_, span := StartWorkflowNodeSpan(context.Background(), "n1", "provider", "LLM Call")
	span.End()

	spans := exporter.GetSpans()
	if len(spans) != 1 {
		t.Fatalf("expected 1 span, got %d", len(spans))
	}
	s := spans[0]
	if s.Name != "workflow.node.provider" {
		t.Errorf("span name = %q, want workflow.node.provider", s.Name)
	}
	got := map[string]string{}
	for _, a := range s.Attributes {
		got[string(a.Key)] = a.Value.AsString()
	}
	if got[attrs.ObservationType] != string(ObservationTypeGeneration) {
		t.Errorf("observation.type = %q, want GENERATION", got[attrs.ObservationType])
	}
	if got[attrs.NodeID] != "n1" || got[attrs.NodeType] != "provider" || got[attrs.NodeName] != "LLM Call" {
		t.Errorf("node attrs wrong: %+v", got)
	}
}

func TestStartMemorySpan(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	prev := GetGlobalTracerProvider()
	SetGlobalTracerProvider(tp)
	defer SetGlobalTracerProvider(prev)

	_, span := StartMemorySpan(context.Background(), "retrieve", "agent-1")
	span.End()

	spans := exporter.GetSpans()
	if len(spans) != 1 {
		t.Fatalf("expected 1 span, got %d", len(spans))
	}
	s := spans[0]
	if s.Name != "memory.retrieve" {
		t.Errorf("span name = %q, want memory.retrieve", s.Name)
	}
	got := map[string]string{}
	for _, a := range s.Attributes {
		got[string(a.Key)] = a.Value.AsString()
	}
	if got[attrs.ObservationType] != string(ObservationTypeRetriever) {
		t.Errorf("observation.type = %q, want RETRIEVER", got[attrs.ObservationType])
	}
	if got[attrs.AgentID] != "agent-1" || got[attrs.MemoryOperation] != "retrieve" {
		t.Errorf("memory attrs wrong: %+v", got)
	}
}

func TestStartBrowserSpan(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	prev := GetGlobalTracerProvider()
	SetGlobalTracerProvider(tp)
	defer SetGlobalTracerProvider(prev)

	_, span := StartBrowserSpan(context.Background(), "navigate")
	span.End()

	spans := exporter.GetSpans()
	if len(spans) != 1 || spans[0].Name != "browser.navigate" {
		t.Fatalf("expected browser.navigate span, got %+v", spans)
	}
	got := map[string]string{}
	for _, a := range spans[0].Attributes {
		got[string(a.Key)] = a.Value.AsString()
	}
	if got[attrs.ObservationType] != string(ObservationTypeBrowser) {
		t.Errorf("observation.type = %q, want BROWSER", got[attrs.ObservationType])
	}
	if got[attrs.BrowserAction] != "navigate" {
		t.Errorf("browser.action = %q, want navigate", got[attrs.BrowserAction])
	}
}

func TestStartSandboxFSSpan(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	prev := GetGlobalTracerProvider()
	SetGlobalTracerProvider(tp)
	defer SetGlobalTracerProvider(prev)

	_, span := StartSandboxFSSpan(context.Background(), "write", "sb-1")
	span.End()

	spans := exporter.GetSpans()
	if len(spans) != 1 || spans[0].Name != "sandbox.fs.write" {
		t.Fatalf("expected sandbox.fs.write span, got %+v", spans)
	}
	got := map[string]string{}
	for _, a := range spans[0].Attributes {
		got[string(a.Key)] = a.Value.AsString()
	}
	if got[attrs.ObservationType] != string(ObservationTypeSandbox) {
		t.Errorf("observation.type = %q, want SANDBOX", got[attrs.ObservationType])
	}
	if got[attrs.SandboxID] != "sb-1" {
		t.Errorf("sandbox.id = %q, want sb-1", got[attrs.SandboxID])
	}
}

func TestStartHarnessRunSpan(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	prev := GetGlobalTracerProvider()
	SetGlobalTracerProvider(tp)
	defer SetGlobalTracerProvider(prev)

	_, span := StartHarnessRunSpan(context.Background(), "tenant-x")
	span.End()

	spans := exporter.GetSpans()
	if len(spans) != 1 || spans[0].Name != "harness.run" {
		t.Fatalf("expected harness.run span, got %+v", spans)
	}
	got := map[string]string{}
	for _, a := range spans[0].Attributes {
		got[string(a.Key)] = a.Value.AsString()
	}
	if got[attrs.ObservationType] != string(ObservationTypeHarness) {
		t.Errorf("observation.type = %q, want HARNESS", got[attrs.ObservationType])
	}
	if got[attrs.RootType] != string(RootTypeHarness) || got[attrs.TenantID] != "tenant-x" {
		t.Errorf("harness attrs wrong: %+v", got)
	}
}

func TestStartWorkflowRunSpan(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	prev := GetGlobalTracerProvider()
	SetGlobalTracerProvider(tp)
	defer SetGlobalTracerProvider(prev)

	_, span := StartWorkflowRunSpan(context.Background(), "wf1", "run1", "tenant1")
	span.End()

	spans := exporter.GetSpans()
	if len(spans) != 1 {
		t.Fatalf("expected 1 span, got %d", len(spans))
	}
	s := spans[0]
	if s.Name != "workflow.run" {
		t.Errorf("span name = %q, want workflow.run", s.Name)
	}
	got := map[string]string{}
	for _, a := range s.Attributes {
		got[string(a.Key)] = a.Value.AsString()
	}
	if got[attrs.RootType] != string(RootTypeWorkflow) {
		t.Errorf("root_type = %q, want workflow", got[attrs.RootType])
	}
	if got[attrs.RunID] != "run1" || got[attrs.WorkflowID] != "wf1" || got[attrs.TenantID] != "tenant1" {
		t.Errorf("run attrs wrong: %+v", got)
	}
}
