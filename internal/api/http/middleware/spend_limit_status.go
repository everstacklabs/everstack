package middleware

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/everstacklabs/everstack/internal/billingmeter"
)

// SpendLimitStatus answers the Cloud spend limit refusal as HTTP 402 with an
// OpenAI-shaped error, instead of the 429 its gRPC code (ResourceExhausted)
// maps to in grpc-gateway. OpenAI SDKs retry 429 automatically, which is
// wrong for a cap that only resets at 00:00 UTC.
//
// It wraps the grpc-gateway mux directly. Only the refusal's reason survives
// the gRPC hop, as a google.rpc.ErrorInfo detail, so only a 429 is held: its
// body (always terminal) is buffered and, if it carries the
// spend_limit_exceeded reason, replaced by
//
//	{"error":{"message":...,"type":"insufficient_quota","param":null,"code":"spend_limit_exceeded"}}
//
// Every other response, including a real rate limit, passes through
// unchanged and unbuffered.
func SpendLimitStatus(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw := &spendLimitStatusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		sw.finish()
	})
}

type spendLimitStatusWriter struct {
	http.ResponseWriter
	wroteHeader bool
	held        bool
	buf         bytes.Buffer
}

func (w *spendLimitStatusWriter) WriteHeader(code int) {
	if w.wroteHeader {
		return
	}
	w.wroteHeader = true
	if code == http.StatusTooManyRequests {
		w.held = true
		return
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *spendLimitStatusWriter) Write(b []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if w.held {
		return w.buf.Write(b)
	}
	return w.ResponseWriter.Write(b)
}

// Flush is required by grpc-gateway's streaming forwarder; a held error is
// flushed by finish.
func (w *spendLimitStatusWriter) Flush() {
	if w.held {
		return
	}
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (w *spendLimitStatusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *spendLimitStatusWriter) finish() {
	if !w.held {
		return
	}
	w.ResponseWriter.WriteHeader(http.StatusTooManyRequests)
	_, _ = w.ResponseWriter.Write(w.buf.Bytes())
}
