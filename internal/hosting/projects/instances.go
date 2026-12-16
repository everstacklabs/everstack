package projects

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"unicode"
)

// Instances is built once at startup and shared read-only by all transports.
// A nil or empty set enables nothing. IDs are exact effective instance IDs.
type Instances map[string]struct{}

func ParseInstances(raw string) (Instances, error) {
	allowed := Instances{}
	for _, part := range strings.Split(raw, ",") {
		id := strings.TrimSpace(part)
		if id == "" {
			continue
		}
		if !validID(id) || strings.Contains(id, "*") || strings.IndexFunc(id, unicode.IsSpace) >= 0 {
			return nil, errors.New("EVS_HOSTING_PROJECTS_INSTANCES must contain explicit comma-separated instance IDs")
		}
		allowed[id] = struct{}{}
	}
	if len(allowed) == 0 {
		return nil, errors.New("EVS_HOSTING_PROJECTS_ENABLED requires a non-empty EVS_HOSTING_PROJECTS_INSTANCES")
	}
	return allowed, nil
}

func (ids Instances) IDs() []string { return slices.Sorted(maps.Keys(ids)) }

func (s *Store) EnabledFor(instance string) bool {
	if s == nil || instance == "" {
		return false
	}
	_, ok := s.Instances[instance]
	return ok
}

func (s *Store) For(instance string) *Store {
	if !s.EnabledFor(instance) {
		return nil
	}
	return s
}
