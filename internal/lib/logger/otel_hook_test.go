package logger

import (
	"context"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/pkg/ctxkeys"
	pkgdb "github.com/everstacklabs/everstack/pkg/database"
	"github.com/sirupsen/logrus"
	otellog "go.opentelemetry.io/otel/log"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/trace"
)

type recordProcessor struct{ records []sdklog.Record }

func (p *recordProcessor) OnEmit(_ context.Context, r *sdklog.Record) error {
	p.records = append(p.records, r.Clone())
	return nil
}
func (*recordProcessor) Shutdown(context.Context) error   { return nil }
func (*recordProcessor) ForceFlush(context.Context) error { return nil }

func emitRecord(t *testing.T, ctx context.Context, fields logrus.Fields) sdklog.Record {
	t.Helper()
	p := &recordProcessor{}
	provider := sdklog.NewLoggerProvider(sdklog.WithProcessor(p))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
	fields["log_category"] = CategoryOperational
	h := &OTELHook{logger: provider.Logger("test")}
	if err := h.Fire(&logrus.Entry{Context: ctx, Data: fields, Time: time.Now(), Level: logrus.InfoLevel, Message: "test"}); err != nil {
		t.Fatal(err)
	}
	if len(p.records) != 1 {
		t.Fatalf("emitted %d records, want 1", len(p.records))
	}
	return p.records[0]
}

func TestOTELHookTenantKeys(t *testing.T) {
	cases := []struct {
		name   string
		ctx    context.Context
		fields logrus.Fields
		want   string
	}{
		{"canonical", nil, logrus.Fields{"tenant.id": "tenant-a"}, "tenant-a"},
		{"legacy", nil, logrus.Fields{"tenant_id": "tenant-a"}, "tenant-a"},
		{"empty legacy", nil, logrus.Fields{"tenant.id": "tenant-a", "tenant_id": ""}, "tenant-a"},
		{"empty canonical", nil, logrus.Fields{"tenant.id": "", "tenant_id": "tenant-a"}, "tenant-a"},
		{"canonical wins conflict", nil, logrus.Fields{"tenant.id": "tenant-a", "tenant_id": "other"}, "tenant-a"},
		{"tenant context", ctxkeys.WithTenantID(context.Background(), "tenant-a"), logrus.Fields{}, "tenant-a"},
		{"schema context", pkgdb.WithTenantSchema(context.Background(), "tenant-a"), logrus.Fields{}, "tenant-a"},
		{"tenant context wins schema", ctxkeys.WithTenantID(pkgdb.WithTenantSchema(context.Background(), "other"), "tenant-a"), logrus.Fields{}, "tenant-a"},
		{"tenant context wins canonical field", ctxkeys.WithTenantID(context.Background(), "tenant-a"), logrus.Fields{"tenant.id": "tenant-b"}, "tenant-a"},
		{"tenant context wins legacy field", ctxkeys.WithTenantID(context.Background(), "tenant-a"), logrus.Fields{"tenant_id": "tenant-b"}, "tenant-a"},
		{"tenant context wins both fields", ctxkeys.WithTenantID(context.Background(), "tenant-a"), logrus.Fields{"tenant.id": "tenant-b", "tenant_id": "tenant-c"}, "tenant-a"},
		{"schema context wins both fields", pkgdb.WithTenantSchema(context.Background(), "tenant-a"), logrus.Fields{"tenant.id": "tenant-b", "tenant_id": "tenant-c"}, "tenant-a"},
		{"empty fields use context", ctxkeys.WithTenantID(context.Background(), "tenant-a"), logrus.Fields{"tenant.id": "", "tenant_id": ""}, "tenant-a"},
		{"no tenant", nil, logrus.Fields{}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := emitRecord(t, tc.ctx, tc.fields)
			attrs := map[string]string{}
			r.WalkAttributes(func(kv otellog.KeyValue) bool { attrs[kv.Key] = kv.Value.AsString(); return true })
			for _, key := range []string{"tenant.id", "tenant_id"} {
				if attrs[key] != tc.want {
					t.Errorf("%s = %q, want %q", key, attrs[key], tc.want)
				}
			}
		})
	}
}

func TestOTELHookTraceContext(t *testing.T) {
	tid, _ := trace.TraceIDFromHex("0123456789abcdef0123456789abcdef")
	sid, _ := trace.SpanIDFromHex("0123456789abcdef")
	sc := trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: sid})
	cases := []struct {
		name   string
		ctx    context.Context
		fields logrus.Fields
		want   bool
	}{
		{"context", trace.ContextWithSpanContext(context.Background(), sc), logrus.Fields{}, true},
		{"fields", nil, logrus.Fields{"trace_id": tid.String(), "span_id": sid.String()}, true},
		{"empty context uses fields", context.Background(), logrus.Fields{"trace_id": tid.String(), "span_id": sid.String()}, true},
		{"context wins fields", trace.ContextWithSpanContext(context.Background(), sc), logrus.Fields{"trace_id": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "span_id": "aaaaaaaaaaaaaaaa"}, true},
		{"invalid trace", nil, logrus.Fields{"trace_id": "invalid", "span_id": sid.String()}, false},
		{"invalid span", nil, logrus.Fields{"trace_id": tid.String(), "span_id": "invalid"}, false},
		{"zero ids", nil, logrus.Fields{"trace_id": "00000000000000000000000000000000", "span_id": "0000000000000000"}, false},
		{"no ids", nil, logrus.Fields{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := emitRecord(t, tc.ctx, tc.fields)
			if tc.want {
				if r.TraceID() != tid || r.SpanID() != sid {
					t.Fatalf("ids = %s/%s, want %s/%s", r.TraceID(), r.SpanID(), tid, sid)
				}
			} else if r.TraceID().IsValid() || r.SpanID().IsValid() {
				t.Fatalf("invalid fields stamped ids: %s/%s", r.TraceID(), r.SpanID())
			}
		})
	}
}

func TestWithContextSurvivesFieldChaining(t *testing.T) {
	_, hook := atLevel(t, logrus.InfoLevel)
	ctx := ctxkeys.WithTenantID(context.Background(), "tenant-a")
	WithFields("before", 1).WithContext(ctx).WithField("after", 2).Info("context")
	if len(hook.fired) != 1 || hook.fired[0].Context != ctx || hook.fired[0].Data["before"] != 1 || hook.fired[0].Data["after"] != 2 {
		t.Fatalf("context or fields lost: %+v", hook.fired)
	}
}

func TestOTELHookPreservesOperationalFilter(t *testing.T) {
	p := &recordProcessor{}
	provider := sdklog.NewLoggerProvider(sdklog.WithProcessor(p))
	defer provider.Shutdown(context.Background())
	h := &OTELHook{logger: provider.Logger("test")}
	for _, fields := range []logrus.Fields{{}, {"log_category": CategorySystem}} {
		if err := h.Fire(&logrus.Entry{Data: fields, Level: logrus.ErrorLevel}); err != nil {
			t.Fatal(err)
		}
	}
	if len(p.records) != 0 {
		t.Fatalf("forwarded %d non-operational records", len(p.records))
	}
}
