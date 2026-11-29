package v1

import (
	"fmt"
	"net"
	"strings"
	"unicode"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/enterprise"
	"github.com/everstacklabs/everstack/internal/sandbox"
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
		if enterprise.ManagedGateway() {
			if err := validateManagedAllowedHost(host); err != nil {
				return "", connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("invalid allowed host %q: %w", host, err))
			}
		}
	}
	return mode, nil
}

func validateIsolatedNetworkUpdate(config *functionspb.IsolatedConfig) (*string, *[]string, error) {
	mode := strings.ToLower(strings.TrimSpace(config.GetNetworkMode()))
	if mode == "" {
		if len(config.GetAllowedHosts()) > 0 {
			return nil, nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("allowed_hosts requires an explicit network_mode"))
		}
		return nil, nil, nil
	}
	normalized, err := validateIsolatedNetwork(config)
	if err != nil {
		return nil, nil, err
	}
	hosts := append([]string(nil), config.GetAllowedHosts()...)
	if normalized == "deny" {
		hosts = []string{}
	}
	return &normalized, &hosts, nil
}

func validateManagedAllowedHost(host string) error {
	if sandbox.IsRestrictedFunctionNetworkTarget(host) {
		return fmt.Errorf("private or special IP ranges are not allowed on a managed gateway")
	}
	if net.ParseIP(host) != nil {
		return nil
	}
	if _, _, err := net.ParseCIDR(host); err == nil {
		return nil
	}
	lower := strings.ToLower(host)
	if lower == "localhost" || lower == "metadata" || lower == "metadata.google.internal" {
		return fmt.Errorf("internal hostnames are not allowed on a managed gateway")
	}
	for _, suffix := range []string{".local", ".internal", ".svc", ".cluster.local"} {
		if strings.HasSuffix(lower, suffix) {
			return fmt.Errorf("internal hostnames are not allowed on a managed gateway")
		}
	}
	return nil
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
