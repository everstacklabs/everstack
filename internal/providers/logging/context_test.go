package logging

import (
	"context"
	"io"
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/pkg/ctxkeys"
	"github.com/sirupsen/logrus"
	"github.com/sirupsen/logrus/hooks/test"
	"go.opentelemetry.io/otel/trace"
)

func TestWithTenantPreservesRequestContext(t *testing.T) {
	l := logrus.StandardLogger()
	prevHooks, prevOut, prevLevel := l.ReplaceHooks(make(logrus.LevelHooks)), l.Out, l.GetLevel()
	l.SetOutput(io.Discard)
	l.SetLevel(logrus.InfoLevel)
	hook := test.NewGlobal()
	t.Cleanup(func() { l.ReplaceHooks(prevHooks); l.SetOutput(prevOut); l.SetLevel(prevLevel) })
	tid, _ := trace.TraceIDFromHex("0123456789abcdef0123456789abcdef")
	sid, _ := trace.SpanIDFromHex("0123456789abcdef")
	ctx := trace.ContextWithSpanContext(ctxkeys.WithTenantID(context.Background(), "tenant-a"), trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: sid}))
	withTenant(ctx, logger.WithCategory(logger.CategoryOperational)).Info("provider request")
	entries := hook.AllEntries()
	if len(entries) != 1 || entries[0].Context != ctx || entries[0].Data["tenant_id"] != "tenant-a" {
		t.Fatalf("lost provider context/tenant: %+v", entries)
	}
	if trace.SpanContextFromContext(entries[0].Context).TraceID() != tid {
		t.Fatal("lost provider trace context")
	}
}
