package sandbox

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"
)

const MaxNetworkAllowCIDRs = 10

var ErrNetworkAllowCIDRsInvalid = errors.New("network_allow_cidrs is invalid")

var functionEnvironmentRestrictedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("::1/128"),
	netip.MustParsePrefix("ff00::/8"),
}

// FunctionEnvironmentSetupError is safe to return to a function owner.
// Cause is retained for gateway logs only.
type FunctionEnvironmentSetupError struct {
	Message string
	Cause   error
}

func (e *FunctionEnvironmentSetupError) Error() string { return e.Message }
func (e *FunctionEnvironmentSetupError) Unwrap() error { return e.Cause }

// FunctionEnvironmentRestrictedCIDRs returns the ranges that function
// environments must not reach directly.
func FunctionEnvironmentRestrictedCIDRs() []string {
	cidrs := make([]string, len(functionEnvironmentRestrictedPrefixes))
	for i, prefix := range functionEnvironmentRestrictedPrefixes {
		cidrs[i] = prefix.String()
	}
	return cidrs
}

// IsRestrictedFunctionNetworkTarget reports whether an IP or CIDR overlaps a
// private or special range that function environments must not reach.
func IsRestrictedFunctionNetworkTarget(raw string) bool {
	var candidate netip.Prefix
	if addr, err := netip.ParseAddr(raw); err == nil {
		candidate = netip.PrefixFrom(addr, addr.BitLen())
	} else if prefix, err := netip.ParsePrefix(raw); err == nil {
		candidate = prefix.Masked()
	} else {
		return false
	}
	for _, restricted := range functionEnvironmentRestrictedPrefixes {
		if candidate.Addr().BitLen() != restricted.Addr().BitLen() {
			continue
		}
		if candidate.Contains(restricted.Addr()) || restricted.Contains(candidate.Addr()) {
			return true
		}
	}
	return false
}

func NormalizeNetworkAllowCIDRs(cidrs []string) ([]string, error) {
	if len(cidrs) == 0 {
		return nil, nil
	}
	if len(cidrs) > MaxNetworkAllowCIDRs {
		return nil, fmt.Errorf("%w: maximum of %d entries exceeded", ErrNetworkAllowCIDRsInvalid, MaxNetworkAllowCIDRs)
	}

	seen := make(map[string]struct{}, len(cidrs))
	out := make([]string, 0, len(cidrs))
	for _, raw := range cidrs {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return nil, fmt.Errorf("%w: empty CIDR", ErrNetworkAllowCIDRsInvalid)
		}
		prefix, err := netip.ParsePrefix(raw)
		if err != nil {
			return nil, fmt.Errorf("%w: %q is not a CIDR", ErrNetworkAllowCIDRsInvalid, raw)
		}
		if !prefix.Addr().Is4() {
			return nil, fmt.Errorf("%w: %q is not an IPv4 CIDR", ErrNetworkAllowCIDRsInvalid, raw)
		}
		canonical := prefix.Masked().String()
		if _, ok := seen[canonical]; ok {
			continue
		}
		seen[canonical] = struct{}{}
		out = append(out, canonical)
	}
	return out, nil
}
