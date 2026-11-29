package httpclient

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/everstacklabs/everstack/internal/lib/outboundguard"
)

// EgressFailedMessage is what a tenant is told when a call to a URL it chose
// fails before an HTTP response arrives on a gateway that serves more than
// one tenant. A guard refusal, a DNS failure, a refused connection and a TLS
// error all read the same, so the reply cannot be used to map which internal
// names exist or which addresses answer. The detail is logged server side.
const EgressFailedMessage = "destination not reachable or not allowed"

// ErrInvalidEgressURL is wrapped by every ValidateEgressURL and
// ValidateEgressBaseURL refusal.
var ErrInvalidEgressURL = errors.New("invalid destination URL")

// ValidateEgressURL checks a tenant-supplied destination URL (a webhook or a
// telemetry endpoint) when it is saved and again before it is used: it must
// parse, use http or https, name a host. When public
// endpoints are required it must carry no credentials and not name localhost or a literal
// non-public address, using the outbound guard's own classification. This is
// for an early, clear error; the guarded dialer remains the enforcement,
// since a host name can resolve to anything.
func ValidateEgressURL(raw string) error {
	_, err := validateEgressURL(raw)
	return err
}

// ValidateEgressBaseURL is ValidateEgressURL for a base URL that a path is
// appended to: a query string or fragment would swallow the appended path,
// so both are refused.
func ValidateEgressBaseURL(raw string) error {
	if strings.ContainsAny(raw, "?#") {
		return fmt.Errorf("%w: a query string or fragment is not allowed", ErrInvalidEgressURL)
	}
	_, err := validateEgressURL(raw)
	return err
}

func validateEgressURL(raw string) (*url.URL, error) {
	if raw == "" {
		return nil, fmt.Errorf("%w: URL is empty", ErrInvalidEgressURL)
	}
	if raw != strings.TrimSpace(raw) {
		return nil, fmt.Errorf("%w: URL has leading or trailing whitespace", ErrInvalidEgressURL)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: URL does not parse", ErrInvalidEgressURL)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
	default:
		return nil, fmt.Errorf("%w: scheme must be http or https", ErrInvalidEgressURL)
	}
	if u.User != nil && PublicEndpointsRequired() {
		return nil, fmt.Errorf("%w: credentials in the URL are not allowed", ErrInvalidEgressURL)
	}
	host := u.Hostname()
	if host == "" {
		return nil, fmt.Errorf("%w: URL has no host", ErrInvalidEgressURL)
	}
	if PublicEndpointsRequired() {
		name := strings.ToLower(strings.TrimSuffix(host, "."))
		if name == "localhost" || strings.HasSuffix(name, ".localhost") {
			return nil, fmt.Errorf("%w: host must be a public address", ErrInvalidEgressURL)
		}
		// http is allowed, as for every other tenant-chosen URL behind the
		// provider egress guard; only the address checks are wanted here.
		if err := outboundguard.ValidateURL(raw, true); err != nil {
			return nil, fmt.Errorf("%w: host must be a public address (%w)", ErrInvalidEgressURL, err)
		}
	}
	return u, nil
}

// RefuseRedirects is an http.Client CheckRedirect func that hands the 3xx
// response back to the caller instead of following it. For fire-and-report
// deliveries a redirect has no legitimate use, and following one would let a
// tenant's server steer the gateway elsewhere and observe the result.
func RefuseRedirects(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

// IsRedirectStatus reports whether code is a 3xx, which a client using
// RefuseRedirects returns as the response rather than following.
func IsRedirectStatus(code int) bool {
	return code >= 300 && code < 400
}

// tenantEgressError keeps the cause for errors.Is and logs while telling the
// tenant only EgressFailedMessage.
type tenantEgressError struct{ cause error }

func (e *tenantEgressError) Error() string { return EgressFailedMessage }
func (e *tenantEgressError) Unwrap() error { return e.cause }

// TenantEgressError returns the error to show a tenant for a failed call to a
// URL it chose. When public endpoints are required, the returned error's text
// is EgressFailedMessage whatever the cause (guard refusal, DNS, dial, TLS,
// invalid stored URL), so it names no internal address or host; errors.Is
// still sees the cause. Self-hosted gateways get err unchanged, because the
// operator is debugging their own network. Log err itself, not the result.
func TenantEgressError(err error) error {
	if err == nil || !PublicEndpointsRequired() {
		return err
	}
	return &tenantEgressError{cause: err}
}

// EgressBlocked reports whether err is a refusal by the outbound guard, for
// log fields; tenants must not be shown the distinction.
func EgressBlocked(err error) bool {
	return errors.Is(err, outboundguard.ErrBlocked)
}
