package retrypolicy

import (
	"context"
	"errors"
	"strings"

	mf "github.com/everstacklabs/everstack/internal/lib/mferrors"
)

// IsRetryable returns true for errors that are safe to retry or fallback on.
// Heuristics: timeouts, unavailable, resource exhausted (rate limit), transient internal.
func IsRetryable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return true
	}
	if mf.IsUnavailable(err) || mf.IsDeadlineExceeded(err) || mf.IsResourceExhausted(err) {
		return true
	}
	// Consider generic internal errors retryable unless caller specifies otherwise
	if mf.IsInternal(err) {
		return true
	}
	// Fuzzy checks for common transient strings
	msg := err.Error()
	if strings.Contains(strings.ToLower(msg), "timeout") ||
		strings.Contains(strings.ToLower(msg), "temporar") ||
		strings.Contains(strings.ToLower(msg), "rate limit") ||
		strings.Contains(strings.ToLower(msg), "too many requests") ||
		strings.Contains(strings.ToLower(msg), "unavailable") {
		return true
	}
	return false
}
