package logger

import (
	"bytes"
	"context"
	"errors"
	stdlog "log"
	"log/slog"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/sirupsen/logrus"
)

func TestZeroRetentionLogging(t *testing.T) {
	ctx := retention.WithPolicy(t.Context(), true)
	var output bytes.Buffer
	l := logrus.New()
	l.SetOutput(&output)
	l.SetFormatter(&logrus.JSONFormatter{})
	l.AddHook(retentionHook{})
	l.WithContext(ctx).WithFields(logrus.Fields{"error": errors.New("private-canary"), "payload": "private-canary", "unknown": "private-canary", "input_tokens": 17, "tenant_id": "tenant-123", "cost_usd": "private-canary"}).Error("private-canary")
	got := output.String()
	if strings.Contains(got, "private-canary") || !strings.Contains(got, `"input_tokens":17`) || !strings.Contains(got, "tenant-123") {
		t.Fatalf("unsafe projection: %s", got)
	}
	output.Reset()
	sl := slog.New(retentionSlogHandler{next: slog.NewJSONHandler(&output, nil)}).With("private-canary", "private-canary").WithGroup("private-canary")
	sl.ErrorContext(ctx, "private-canary", "error", errors.New("private-canary"))
	if strings.Contains(output.String(), "private-canary") {
		t.Fatal(output.String())
	}
	output.Reset()
	retention.SetResolver(func(context.Context) (bool, error) { return false, errors.New("no scope") })
	t.Cleanup(func() { retention.SetResolver(nil) })
	n, err := (retentionLogWriter{next: &output}).Write([]byte("private-canary"))
	if err != nil || n != len("private-canary") || strings.Contains(output.String(), "private-canary") {
		t.Fatal("standard logger leaked")
	}
	ctx = retention.WithPolicy(t.Context(), false)
	output.Reset()
	l.WithContext(ctx).Info("normal-message")
	if !strings.Contains(output.String(), "normal-message") {
		t.Fatal("default logging changed")
	}
}

func TestInstalledLoggingHandlesDefaultSlogWithoutRecursion(t *testing.T) {
	oldSlog, oldWriter := slog.Default(), stdlog.Writer()
	var output bytes.Buffer
	stdlog.SetOutput(&output)
	retention.SetResolver(func(context.Context) (bool, error) { return true, nil })
	t.Cleanup(func() {
		retention.SetResolver(nil)
		slog.SetDefault(oldSlog)
		stdlog.SetOutput(oldWriter)
	})
	InstallRetentionLogging()
	stdlog.Print("private-canary")
	slog.Error("private-canary")
	if strings.Contains(output.String(), "private-canary") || output.Len() == 0 {
		t.Fatalf("unsafe standard logging: %s", output.String())
	}
}
