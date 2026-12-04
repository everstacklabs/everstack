package tracing

import (
	"context"
	"errors"
	"io"
	"net"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/outboundguard"
	attrs "github.com/everstacklabs/everstack/internal/telemetry/attributes"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// Span attributes the public model metrics read. Endpoint says whether the
// call went to the provider's own API or to a base URL the tenant chose;
// error origin says whose fault a failed call was. Both are decided here,
// once, so the ClickHouse view never has to guess from error text.
const (
	AttrEndpoint    = "model_metrics.endpoint"
	AttrErrorOrigin = "model_metrics.error_origin"

	EndpointOfficial = "official"
	EndpointCustom   = "custom"

	// OriginProvider is a failure the provider caused: a 5xx, an overload,
	// a dropped connection or a timeout while the caller was still waiting.
	OriginProvider = "provider"
	// OriginCaller is a failure the caller caused: a bad key, a bad request,
	// a rate limit on their own key, a client that went away, a destination
	// the gateway refused, missing credentials.
	OriginCaller = "caller"
	// OriginUnknown is everything without positive evidence either way. It
	// is reported, never counted against a provider's uptime.
	OriginUnknown = "unknown"
)

type httpStatusError interface {
	error
	HTTPStatusCode() int
}

var returnedStatus = regexp.MustCompile(`returned (\d{3})\b`)

// Error envelope types Anthropic sends in the body; the adapter wraps the body
// as text without the status code.
var (
	anthropicProviderTypes = []string{`"overloaded_error"`, `"api_error"`}
	anthropicCallerTypes   = []string{
		`"authentication_error"`, `"invalid_request_error"`, `"permission_error"`,
		`"not_found_error"`, `"rate_limit_error"`, `"request_too_large"`,
		`"billing_error"`,
	}
	credentialMarkers = []string{
		"no ec2 imds role", "failed to refresh cached credentials",
		"api key not provided", "could not find default credentials",
		"missing credentials",
		// Configuration the caller owns: a base URL that cannot work, our
		// own spend limit on their key.
		"base_url must", "spend limit",
	}
)

// TimeoutFloor is the shortest wait after which a timeout counts against the
// provider. Step and first-byte timeouts are tenant configuration with no
// minimum, so a deadline that fired sooner says more about the setting than
// about the provider, and is unknown.
const TimeoutFloor = 20 * time.Second

// ErrorOrigin decides whose fault a failed provider call was. ctx is the
// context the call ran under, elapsed how long the call took, and
// callbackFailed is true when our own stream callback (the client side)
// returned the error.
//
// Evidence is taken in order of how much it can be trusted: the client's own
// actions, then the status the upstream actually sent, then a timeout, then
// the error text.
func ErrorOrigin(ctx context.Context, err error, elapsed time.Duration, callbackFailed bool) string {
	if err == nil {
		return ""
	}
	if callbackFailed {
		return OriginCaller
	}
	var ctxErr error
	if ctx != nil {
		ctxErr = ctx.Err()
	}
	if errors.Is(ctxErr, context.Canceled) || (ctxErr == nil && errors.Is(err, context.Canceled)) {
		// The client went away (cancellation reaches the attempt context
		// from the inbound request).
		return OriginCaller
	}
	// The status the transport recorded is what the upstream sent; error
	// text can quote anything, including another status.
	if status := attrs.UpstreamStatusFrom(ctx); status >= 400 {
		return statusOrigin(status)
	}
	if status, ok := typedStatus(err); ok {
		return statusOrigin(status)
	}
	if errors.Is(ctxErr, context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return timeoutOrigin(elapsed)
	}
	if status, ok := textStatus(err); ok {
		return statusOrigin(status)
	}
	if errors.Is(err, outboundguard.ErrBlocked) || errors.Is(err, outboundguard.ErrRedirect) {
		return OriginCaller
	}

	text := err.Error()
	lower := strings.ToLower(text)
	if strings.Contains(lower, "outbound guard:") {
		return OriginCaller
	}
	for _, marker := range credentialMarkers {
		if strings.Contains(lower, marker) {
			return OriginCaller
		}
	}
	for _, marker := range anthropicCallerTypes {
		if strings.Contains(text, marker) {
			return OriginCaller
		}
	}
	for _, marker := range anthropicProviderTypes {
		if strings.Contains(text, marker) {
			return OriginProvider
		}
	}

	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, syscall.ECONNRESET) {
		return OriginProvider
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return timeoutOrigin(elapsed)
	}
	// Transport failures only: HTTP/2 resets and cut connections. Adapter
	// messages such as "<provider> stream error: {...}" wrap an upstream body
	// and say nothing about whose fault it was.
	for _, marker := range []string{"unexpected eof", "connection reset by peer", "stream error: stream id", "http2: server sent goaway"} {
		if strings.Contains(lower, marker) {
			return OriginProvider
		}
	}
	for _, marker := range []string{"client.timeout exceeded", "i/o timeout"} {
		if strings.Contains(lower, marker) {
			return timeoutOrigin(elapsed)
		}
	}
	return OriginUnknown
}

func timeoutOrigin(elapsed time.Duration) string {
	if elapsed >= TimeoutFloor {
		return OriginProvider
	}
	return OriginUnknown
}

func typedStatus(err error) (int, bool) {
	var se httpStatusError
	if errors.As(err, &se) && se.HTTPStatusCode() > 0 {
		return se.HTTPStatusCode(), true
	}
	return 0, false
}

func textStatus(err error) (int, bool) {
	if match := returnedStatus.FindStringSubmatch(err.Error()); match != nil {
		if status, convErr := strconv.Atoi(match[1]); convErr == nil {
			return status, true
		}
	}
	return 0, false
}

func statusOrigin(status int) string {
	switch {
	case status >= 500:
		return OriginProvider
	case status >= 400:
		// Every 4xx is the caller's on a BYOK gateway: 401/402/403 are their
		// key and account, 429 their own rate limit, 408 their slow upload.
		return OriginCaller
	default:
		// A 2xx/3xx reported as an error is a body we could not use.
		return OriginUnknown
	}
}

// recordErrorOrigin stamps a failed provider span with ErrorOrigin.
func recordErrorOrigin(ctx context.Context, span trace.Span, err error, elapsed time.Duration, callbackFailed bool) {
	if origin := ErrorOrigin(ctx, err, elapsed, callbackFailed); origin != "" {
		span.SetAttributes(attribute.String(AttrErrorOrigin, origin))
	}
}
