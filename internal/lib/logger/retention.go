package logger

import (
	"context"
	"io"
	stdlog "log"
	"log/slog"
	"sync"

	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/sirupsen/logrus"
)

const omittedLogMessage = "log content omitted by zero data retention policy"

type retentionHook struct{}

func (retentionHook) Levels() []logrus.Level { return logrus.AllLevels }
func (retentionHook) Fire(entry *logrus.Entry) error {
	if !retention.ProtectLogs(entry.Context) {
		return nil
	}
	entry.Message = omittedLogMessage
	fields := logrus.Fields{}
	for key, value := range entry.Data {
		if retention.NumericMetadata(key) && numericLogValue(value) {
			fields[key] = value
		}
		if retention.IdentityMetadata(key) {
			if text, ok := value.(string); ok {
				fields[key] = text
			}
		}
	}
	// Do not mutate maps shared with a caller or another log entry.
	entry.Data = fields
	return nil
}

func numericLogValue(value any) bool {
	switch value.(type) {
	case bool, int, int32, int64, uint, uint32, uint64, float32, float64:
		return true
	}
	return false
}

func init() { logrus.AddHook(retentionHook{}) }

var installRetentionLogging sync.Once

// InstallRetentionLogging covers standard-library logging in addition to the
// logrus hook. Call before starting workers. The wrappers check the policy on
// each write, so owners can change policy without replacing the handlers.
func InstallRetentionLogging() {
	installRetentionLogging.Do(func() {
		// SetDefault redirects stdlog into slog. Capture the original writer
		// first, otherwise wrapping that redirect creates a logging cycle when
		// slog still uses its original stdlog-backed default handler.
		writer := stdlog.Writer()
		slog.SetDefault(slog.New(retentionSlogHandler{next: slog.Default().Handler()}))
		stdlog.SetOutput(retentionLogWriter{next: writer})
	})
}

// RetentionWriter protects independent stdlib loggers, such as reverse-proxy
// error logs, which do not use the process default logger.
func RetentionWriter(next io.Writer) io.Writer { return retentionLogWriter{next: next} }

type retentionLogWriter struct{ next io.Writer }

func (w retentionLogWriter) Write(p []byte) (int, error) {
	if !retention.ProtectLogs(context.Background()) {
		return w.next.Write(p)
	}
	_, err := io.WriteString(w.next, omittedLogMessage+"\n")
	if err != nil {
		return 0, err
	}
	return len(p), nil
}

type retentionSlogHandler struct {
	next     slog.Handler
	decorate []func(slog.Handler) slog.Handler
}

func (h retentionSlogHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}
func (h retentionSlogHandler) Handle(ctx context.Context, r slog.Record) error {
	next := h.next
	if retention.ProtectLogs(ctx) {
		r = slog.NewRecord(r.Time, r.Level, omittedLogMessage, r.PC)
	} else {
		for _, decorate := range h.decorate {
			next = decorate(next)
		}
	}
	return next.Handle(ctx, r)
}
func (h retentionSlogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	attrs = append([]slog.Attr(nil), attrs...)
	h.decorate = append(append([]func(slog.Handler) slog.Handler(nil), h.decorate...), func(next slog.Handler) slog.Handler { return next.WithAttrs(attrs) })
	return h
}
func (h retentionSlogHandler) WithGroup(name string) slog.Handler {
	h.decorate = append(append([]func(slog.Handler) slog.Handler(nil), h.decorate...), func(next slog.Handler) slog.Handler { return next.WithGroup(name) })
	return h
}
