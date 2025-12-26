package policy

import (
	"strings"

	"github.com/spf13/viper"
)

// Policy defines enforcement bypass rules.
type Policy struct {
	BypassPrefixes []string // HTTP path prefixes to bypass
}

func NewDefaultPolicy() *Policy {
	return &Policy{
		BypassServices: map[string]struct{}{},
		BypassPrefixes: []string{},
	}
}

// FromViper loads a policy from the provided viper instance (or global if nil) and falls back to defaults.
func FromViper(v *viper.Viper) *Policy {
	p := NewDefaultPolicy()
	vv := v
	if vv == nil {
		vv = viper.GetViper()
	}
	// Only read centralized services config
	svcBypass := vv.GetStringSlice("services.security.policy.bypass_services")
	if len(svcBypass) > 0 {
		p.BypassServices = make(map[string]struct{}, len(svcBypass))
		for _, s := range svcBypass {
			s = strings.TrimSpace(s)
			if s == "" {
				continue
			}
			p.BypassServices[s] = struct{}{}
		}
	}
	svcPrefixes := vv.GetStringSlice("services.security.policy.bypass_prefixes")
	if len(svcPrefixes) > 0 {
		p.BypassPrefixes = make([]string, 0, len(svcPrefixes))
		for _, pr := range svcPrefixes {
			pr = strings.TrimSpace(pr)
			if pr == "" {
				continue
			}
			p.BypassPrefixes = append(p.BypassPrefixes, pr)
		}
	}
	return p
}

// FromGlobal is a convenience wrapper that uses the global viper instance.
func FromGlobal() *Policy { return FromViper(nil) }

// ShouldBypassProcedure returns true if the Connect procedure belongs to a bypassed service.
// proc format: "/package.Service/Method"
func (p *Policy) ShouldBypassProcedure(proc string) bool {
	if p == nil || proc == "" {
		return false
	}
	for svc := range p.BypassServices {
		prefix := "/" + svc + "/"
		if strings.HasPrefix(proc, prefix) {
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
