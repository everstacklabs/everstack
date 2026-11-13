package v1

import (
	"fmt"
	"net"
	"strings"
	"unicode"

	"connectrpc.com/connect"
	functionspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/functions/v1"
)

const (
	maxAllowedHosts = 50
	maxHostLength   = 253
)

func validateIsolatedNetwork(config *functionspb.IsolatedConfig) (string, error) {
	mode := strings.ToLower(strings.TrimSpace(config.GetNetworkMode()))
	if mode == "" {
		mode = "deny"
	}
	if mode != "deny" && mode != "whitelist" && mode != "allow" {
		return "", connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("network_mode must be deny, whitelist, or allow"))
	}
	hosts := config.GetAllowedHosts()
	if len(hosts) > maxAllowedHosts {
		return "", connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("allowed_hosts must contain at most %d entries", maxAllowedHosts))
	}
	if mode == "whitelist" && len(hosts) == 0 {
		return "", connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("allowed_hosts is required when network_mode is whitelist"))
	}
	for _, host := range hosts {
		if err := validateAllowedHost(host); err != nil {
			return "", connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("invalid allowed host %q: %w", host, err))
		}
	}
	return mode, nil
}

func validateAllowedHost(host string) error {
	if host == "" || len(host) > maxHostLength {
		return fmt.Errorf("must be between 1 and %d characters", maxHostLength)
	}
	if strings.TrimSpace(host) != host || strings.Contains(host, "://") || strings.ContainsAny(host, "/?#") {
		if _, _, err := net.ParseCIDR(host); err != nil {
			return fmt.Errorf("must be a hostname, IP address, or CIDR without a scheme or path")
		}
	}
	for _, r := range host {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return fmt.Errorf("must not contain whitespace or control characters")
		}
	}
	if net.ParseIP(host) != nil {
		return nil
	}
	if _, _, err := net.ParseCIDR(host); err == nil {
		return nil
	}
	if strings.Contains(host, ":") {
		return fmt.Errorf("must be a valid IP address")
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return fmt.Errorf("must be a valid hostname")
		}
		for _, r := range label {
			if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-') {
				return fmt.Errorf("must be a valid hostname")
			}
		}
	}
	return nil
}
