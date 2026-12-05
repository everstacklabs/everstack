package telemetry

import (
	"context"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/retention"
	retentionsettings "github.com/everstacklabs/everstack/internal/retention/settings"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

func TestStartHeartbeatEmitsSpans(t *testing.T) {
	tp := sdktrace.NewTracerProvider()
	defer func() { _ = tp.Shutdown(t.Context()) }()

	spans := make(chan string, 8)
	tp.RegisterSpanProcessor(simpleProcessorFunc(func(s sdktrace.ReadOnlySpan) {
		spans <- s.Name()
	}))

	tel := &Telemetry{TracerProvider: tp}
	stop := StartHeartbeat(tel, 20*time.Millisecond)
	defer stop()

	select {
	case name := <-spans:
		if name != heartbeatSpanName {
			t.Fatalf("first span = %q, want %q", name, heartbeatSpanName)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("heartbeat did not emit its first span")
	}

	select {
	case <-spans: // second tick proves the loop keeps running
	case <-time.After(2 * time.Second):
		t.Fatal("heartbeat stopped emitting after the first span")
	}
}

func TestStartHeartbeatNoopWhenTracingDisabled(t *testing.T) {
	tel := &Telemetry{TracerProvider: trace.NewNoopTracerProvider()}

	stop := StartHeartbeat(tel, 0)
	if stop == nil {
		t.Fatal("StartHeartbeat() stop = nil, want non-nil no-op func")
	}
	stop()
}

func TestStartHeartbeatNoopWithoutTracerProvider(t *testing.T) {
	stop := StartHeartbeat(&Telemetry{}, time.Minute)
	stop()
	stop = StartHeartbeat(nil, time.Minute)
	stop()
}

// simpleProcessorFunc adapts an OnEnd callback into a SpanProcessor.
type simpleProcessorFunc func(sdktrace.ReadOnlySpan)

func (f simpleProcessorFunc) OnStart(context.Context, sdktrace.ReadWriteSpan) {}
func (f simpleProcessorFunc) OnEnd(s sdktrace.ReadOnlySpan)                   { f(s) }
func (simpleProcessorFunc) Shutdown(context.Context) error                    { return nil }
func (simpleProcessorFunc) ForceFlush(context.Context) error                  { return nil }

// Production installs retention resolution after telemetry startup. Heartbeats
// have no tenant identity and must remain available to the ingestion monitor.
func TestHeartbeatSurvivesRetentionResolver(t *testing.T) {
	retention.SetResolver(nil)
	t.Cleanup(func() { retention.SetResolver(nil) })
	tp := sdktrace.NewTracerProvider(sdktrace.WithSampler(retentionSampler{}))
	defer func() { _ = tp.Shutdown(t.Context()) }()
	spans := make(chan sdktrace.ReadOnlySpan, 8)
	tp.RegisterSpanProcessor(simpleProcessorFunc(func(s sdktrace.ReadOnlySpan) { spans <- s }))
	tracer := tp.Tracer("heartbeat-test")
	emitHeartbeat(tracer, time.Now(), DefaultHeartbeatInterval)
	<-spans // The synchronous startup heartbeat precedes policy initialization.
	store := retentionsettings.NewStore(nil, nil, true)
	retention.SetResolver(store.Resolve, store.AnyEnabled)
	// Exercise the same emission used by every later tick, without timer races.
	emitHeartbeat(tracer, time.Now(), DefaultHeartbeatInterval)
	select {
	case s := <-spans:
		if s.Name() != heartbeatSpanName || s.Parent().IsValid() {
			t.Fatalf("unexpected heartbeat: %s, parent %v", s.Name(), s.Parent())
		}
		allowed := map[string]bool{"telemetry.heartbeat": true, "telemetry.heartbeat.interval_ms": true, "process.uptime_seconds": true}
		if len(s.Attributes()) != len(allowed) {
			t.Fatalf("heartbeat attributes: %v", s.Attributes())
		}
		for _, attr := range s.Attributes() {
			if !allowed[string(attr.Key)] {
				t.Fatalf("unexpected heartbeat attribute: %s", attr.Key)
			}
		}
	default:
		t.Fatal("heartbeat stopped after retention resolution was installed")
	}
	// A span name alone cannot exempt customer telemetry from policy checks.
	for _, ctx := range []context.Context{context.Background(), retention.WithPolicy(t.Context(), true)} {
		_, s := tp.Tracer("customer").Start(ctx, heartbeatSpanName)
		if s.IsRecording() {
			t.Error("customer span bypassed retention policy")
		}
		s.End()
	}
}
