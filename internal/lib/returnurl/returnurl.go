// Package returnurl decides where the auth service may redirect a browser
// when the destination comes from request input (returnUrl, OAuth state).
package returnurl

import (
	"net/url"
	"strings"
)

// Resolve returns a redirect target for raw, or fallback when raw is not
// safe. Accepted targets are rebuilt from the parsed URL, never echoed:
//
//   - a same-origin relative path: one leading "/", not "//", and no
//     backslash, control character, or percent-encoded slash/backslash
//     that would spell an authority once decoded;
//   - an https URL without userinfo whose host shares the cloud's
//     registrable domain (see SameRegistrableDomain).
func Resolve(raw, cloudExternalURL, fallback string) string {
	if raw == "" || raw != strings.TrimSpace(raw) || hasUnsafeByte(raw) {
		return fallback
	}

	if strings.HasPrefix(raw, "/") {
		if strings.HasPrefix(raw, "//") || hasEncodedAuthorityPrefix(raw) {
			return fallback
		}
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Scheme != "" || parsed.Host != "" || parsed.User != nil || parsed.Opaque != "" {
			return fallback
		}
		return parsed.String()
	}

	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.Opaque != "" {
		return fallback
	}
	if hasEncodedAuthorityPrefix(parsed.EscapedPath()) {
		return fallback
	}
	cloud, err := url.Parse(strings.TrimSpace(cloudExternalURL))
	if err != nil || cloud.Host == "" {
		return fallback
	}
	if !SameRegistrableDomain(parsed.Host, cloud.Host) {
		return fallback
	}
	parsed.Host = strings.ToLower(parsed.Host)
	return parsed.String()
}

// Path returns raw rebuilt as a same-origin relative path, or fallback. Use it
// for post-login "next" parameters that must never leave the current host.
func Path(raw, fallback string) string {
	return Resolve(raw, "", fallback)
}

// SameRegistrableDomain reports whether a and b share their last two DNS
// labels (e.g. "tenant.eu-gra-1.everstack.ai" and "app.everstack.ai" both
// map to "everstack.ai"). Labels are compared whole, so "evil-everstack.ai"
// does not match. It does not handle multi-label public suffixes such as
// "co.uk"; the platform uses single-label suffixes only.
func SameRegistrableDomain(a, b string) bool {
	return registrableSuffix(a) == registrableSuffix(b)
}

func registrableSuffix(host string) string {
	host = strings.ToLower(host)
	if h, _, ok := strings.Cut(host, ":"); ok {
		host = h
	}
	parts := strings.Split(host, ".")
	if len(parts) < 2 {
		return host
	}
	return strings.Join(parts[len(parts)-2:], ".")
}

func hasUnsafeByte(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x20 || c == 0x7f || c == '\\' {
			return true
		}
	}
	return false
}

// "/%2F/host" and "/%5Chost" are inert to url.Parse but some clients decode
// the path before resolving it, so reject the authority they spell.
func hasEncodedAuthorityPrefix(value string) bool {
	path := value
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	decoded, err := url.PathUnescape(path)
	if err != nil {
		return true
	}
	return strings.HasPrefix(decoded, "//") || strings.HasPrefix(decoded, "/\\")
}
