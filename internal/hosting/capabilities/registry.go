// Package capabilities projects the verified caller's Hosting access onto
// the gateway response. Feature providers can only set their declared keys.
package capabilities

import (
	"context"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
)

type Input struct {
	Tenant  string
	Access  projects.Permissions
	Enabled bool // the project store is available for this instance
}

type Provider func(context.Context, Input) (map[string]bool, error)

type provider struct {
	keys []string
	run  Provider
	only projects.Instances // nil serves every instance
}

// The zero value supplies the original six keys. Register features during
// gateway wiring, then Freeze before sharing the registry with requests.
type Registry struct {
	owners    map[string]string
	providers []provider
	requires  map[string][]string
	frozen    bool
}

func base(in Input) map[string]bool {
	enabled := in.Enabled && in.Access.Read
	return map[string]bool{
		"enabled":               enabled,
		"hosting_redesign":      enabled,
		"can_write":             enabled && in.Access.Write,
		"can_place":             enabled && in.Access.Production,
		"can_change_production": enabled && in.Access.Production,
		"can_delete":            enabled && in.Access.Delete,
	}
}

var keyPattern = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z][a-z0-9]*)*$`)

func validateFeature(key string) {
	if _, reserved := base(Input{})[key]; reserved || !keyPattern.MatchString(key) ||
		(strings.HasPrefix(key, "can_") && strings.Count(key, "_") < 2) {
		panic("invalid or reserved Hosting capability: " + key)
	}
}

func (r *Registry) Provide(owner string, keys []string, p Provider) {
	r.provide(owner, keys, p, nil)
}

// ProvideFor emits the keys only for the listed instances. Every other
// instance gets the response it had before the feature was registered.
func (r *Registry) ProvideFor(owner string, keys []string, instances projects.Instances, p Provider) {
	if len(instances) == 0 {
		panic("Hosting capability provider without instances: " + owner)
	}
	r.provide(owner, keys, p, instances)
}

func (r *Registry) provide(owner string, keys []string, p Provider, only projects.Instances) {
	if r.frozen || strings.TrimSpace(owner) == "" || len(keys) == 0 || p == nil {
		panic("late or invalid Hosting capability provider: " + owner)
	}
	if r.owners == nil {
		r.owners = make(map[string]string)
	}
	for _, key := range keys {
		validateFeature(key)
		if previous := r.owners[key]; previous != "" {
			panic("Hosting capability " + key + " already owned by " + previous)
		}
		r.owners[key] = owner
	}
	r.providers = append(r.providers, provider{slices.Clone(keys), p, maps.Clone(only)})
}

// Requires is independent of registration order. A missing dependency denies
// the dependent key, including when only some features have shipped.
func (r *Registry) Requires(key, dependency string) {
	if r.frozen {
		panic("late Hosting capability dependency: " + key)
	}
	validateFeature(key)
	if _, builtIn := base(Input{})[dependency]; !builtIn {
		validateFeature(dependency)
	}
	if r.requires == nil {
		r.requires = make(map[string][]string)
	}
	r.requires[key] = append(r.requires[key], dependency)
}

func (r *Registry) Freeze() { r.frozen = true }

func (r *Registry) Compute(ctx context.Context, in Input) map[string]bool {
	out := base(in)
	if !in.Enabled {
		return out
	}
	for _, p := range r.providers {
		if p.only != nil && !p.only.Contains(in.Tenant) {
			continue
		}
		var values map[string]bool
		var err error
		if in.Access.Read {
			values, err = p.run(ctx, in)
		}
		for _, key := range p.keys {
			out[key] = err == nil && values[key]
		}
	}
	// Resolve after all providers finish. Temporarily clearing the current
	// key also makes a dependency cycle fail closed.
	var allowed func(string) bool
	allowed = func(key string) bool {
		if !out[key] || len(r.requires[key]) == 0 {
			return out[key]
		}
		out[key] = false
		for _, dependency := range r.requires[key] {
			if !allowed(dependency) {
				return false
			}
		}
		out[key] = true
		return true
	}
	for key := range r.requires {
		allowed(key)
	}
	return out
}
