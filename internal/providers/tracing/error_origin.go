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

// ErrorOrigin decides whose fault a failed provider call was. ctx is the
// request context the call ran under; callbackFailed is true when our own
// stream callback (the client side) returned the error.
func ErrorOrigin(ctx context.Context, err error, callbackFailed bool) string {
	if err == nil {
		return ""
	}
	if callbackFailed {
		return OriginCaller
	}
	if ctx != nil {
		switch ctxErr := ctx.Err(); {
		case errors.Is(ctxErr, context.Canceled):
			// The client went away (cancellation reaches the attempt
			// context from the inbound request).
			return OriginCaller
		case errors.Is(ctxErr, context.DeadlineExceeded):
			// The gateway's own step or first-byte timeout fired: the
			// provider did not answer in time. A client-set deadline lands
			// here too; it is rare and a slow provider is the likelier cause.
			return OriginProvider
		}
	}
	if errors.Is(err, context.Canceled) {
		return OriginCaller
	}
	if status, ok := upstreamStatus(err); ok {
		return statusOrigin(status)
	}
	// Adapters that fold the response body into a plain error lose the
	// status; the instrumented transport recorded it on the way in.
	if status := attrs.UpstreamStatusFrom(ctx); status >= 400 {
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

	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, context.DeadlineExceeded) {
		return OriginProvider
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return OriginProvider
	}
	for _, marker := range []string{"unexpected eof", "connection reset by peer", "stream error", "client.timeout exceeded"} {
		if strings.Contains(lower, marker) {
			return OriginProvider
		}
	}
	return OriginUnknown
}

func upstreamStatus(err error) (int, bool) {
	var se httpStatusError
	if errors.As(err, &se) && se.HTTPStatusCode() > 0 {
		return se.HTTPStatusCode(), true
	}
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
func recordErrorOrigin(ctx context.Context, span trace.Span, err error, callbackFailed bool) {
	if origin := ErrorOrigin(ctx, err, callbackFailed); origin != "" {
		span.SetAttributes(attribute.String(AttrErrorOrigin, origin))
	}
}
