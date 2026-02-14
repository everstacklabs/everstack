package policy

import (
	"strings"

	"github.com/spf13/viper"
)

// Policy defines enforcement bypass rules.
type Policy struct {
	BypassServices map[string]struct{} // service FQDNs to bypass enforcement entirely
	BypassPrefixes []string            // HTTP path prefixes to bypass enforcement entirely

	// MeteredPathPrefixes are HTTP path prefixes that count against trial/usage limits.
	// Only these paths will have requests recorded for metering purposes.
	// This is an allowlist approach - if a path doesn't match, it won't be metered.
	MeteredPathPrefixes []string
}

func NewDefaultPolicy() *Policy {
	return &Policy{
		BypassServices: map[string]struct{}{
			"everstack.auth.v1.AuthService": {}, // Auth endpoints don't require API key
		},
		BypassPrefixes: []string{
			"/v1/auth/", // REST auth endpoints (grpc-gateway)

			"/everstack.gateway.v1.GatewayService/GetGatewayInstanceStatus",
			"/everstack.gateway.v1.GatewayService/ActivateGatewayInstance",
			"/everstack.gateway.v1.GatewayService/GetPlans",
			"/everstack.gateway.v1.GatewayService/GetUpgradeCallbackSecret",
			"/everstack.gateway.v1.GatewayService/StoreUpgradeCallbackSecret",
			"/everstack.gateway.v1.GatewayService/ActivationCallback",
			"/everstack.gateway.v1.GatewayService/SubscriptionStatusCallback",

			// REST equivalents (grpc-gateway) for the above
			"/v1/gateway/instance/",
			"/v1/gateway/activation-callback",
			"/v1/gateway/subscription-status-callback",
		},
		MeteredPathPrefixes: []string{
			// Only these AI Gateway proxy paths count against trial/usage limits.
			// All other endpoints (admin UI, internal services) are not metered.

			// REST/HTTP endpoints (OpenAI-compatible API)
			"/v1/chat/completions",
			"/v1/completions",
			"/v1/embeddings",
			"/v1/images",
			"/v1/audio",
			"/v1/moderations",

			// ConnectRPC/gRPC endpoints (GatewayService AI methods)
			"/everstack.gateway.v1.GatewayService/ChatCompletion",
			"/everstack.gateway.v1.GatewayService/Embeddings",
		},
	}
}

// FromViper loads a policy from the provided viper instance (or global if nil).
// Config values are MERGED with defaults, not replaced, to ensure critical internal
// endpoints are always bypassed.
func FromViper(v *viper.Viper) *Policy {
	p := NewDefaultPolicy()
	vv := v
	if vv == nil {
		vv = viper.GetViper()
	}
	// Merge bypass services from config with defaults
	svcBypass := vv.GetStringSlice("services.security.policy.bypass_services")
	for _, s := range svcBypass {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		p.BypassServices[s] = struct{}{}
	}
	// Merge bypass prefixes from config with defaults
	svcPrefixes := vv.GetStringSlice("services.security.policy.bypass_prefixes")
	for _, pr := range svcPrefixes {
		pr = strings.TrimSpace(pr)
		if pr == "" {
			continue
		}
		// Avoid duplicates
		found := false
		for _, existing := range p.BypassPrefixes {
			if existing == pr {
				found = true
				break
			}
		}
		if !found {
			p.BypassPrefixes = append(p.BypassPrefixes, pr)
		}
	}
	return p
}

// FromGlobal is a convenience wrapper that uses the global viper instance.
func FromGlobal() *Policy { return FromViper(nil) }

// ShouldBypassProcedure returns true if the Connect procedure belongs to a bypassed service
// or matches a bypass prefix.
// proc format: "/package.Service/Method"
func (p *Policy) ShouldBypassProcedure(proc string) bool {
	if p == nil || proc == "" {
		return false
	}
	// Check explicit bypass prefixes first (e.g., "/everstack.gateway.v1.GatewayService/GetTrialStatus")
	for _, pref := range p.BypassPrefixes {
		if strings.HasPrefix(proc, pref) {
			return true
		}
	}
	// Then check if procedure belongs to a bypassed service
	for svc := range p.BypassServices {
		prefix := "/" + svc + "/"
		if strings.HasPrefix(proc, prefix) {
			return true
		}
	}
	return false
}

// ShouldMeterRequest returns true if the path should count against trial/usage limits.
// Only paths matching MeteredPathPrefixes are metered (allowlist approach).
func (p *Policy) ShouldMeterRequest(path string) bool {
	if p == nil || path == "" || len(p.MeteredPathPrefixes) == 0 {
		return false
	}
	for _, prefix := range p.MeteredPathPrefixes {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

// ShouldBypassPath returns true if the HTTP path starts with any bypass prefix
// or if the path belongs to a bypassed service.
func (p *Policy) ShouldBypassPath(path string) bool {
	if p == nil || path == "" {
		return false
	}
	// Check explicit bypass prefixes
	for _, pref := range p.BypassPrefixes {
		if strings.HasPrefix(path, pref) {
			return true
		}
	}
	// Also check if path belongs to a bypassed service (e.g., "/everstack.license.v1.LicenseService/...")
	for svc := range p.BypassServices {
		prefix := "/" + svc + "/"
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}
