package apps

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"

	"github.com/everstacklabs/everstack/internal/hosting/registry"
)

type ReleaseAction string

const (
	ActionDeploy   ReleaseAction = "deploy"
	ActionRedeploy ReleaseAction = "redeploy"
	ActionRetry    ReleaseAction = "retry"
	ActionRollback ReleaseAction = "rollback"
)

// Keep the original flat fields executable. Only a pending release needs
// every reader named in Requires. Each optional object has one owning reader.
type spec struct {
	Source
	Push            *pushMarker `json:"push,omitempty"`
	PushBoot        string      `json:"push_boot,omitempty"`
	Worker          bool        `json:"worker,omitempty"`
	HostingActor    string      `json:"hosting_actor,omitempty"`
	VariableVersion string      `json:"variable_version,omitempty"`
	Linked          bool        `json:"linked,omitempty"`
	VariableChanges []string    `json:"variable_changes,omitempty"`
	Port            int
	Health          string
	Machines        []machine
	Requires        []string        `json:"requires,omitempty"`
	BuildSettings   json.RawMessage `json:"build_settings,omitempty"`
	HostingPlan     json.RawMessage `json:"hosting_plan,omitempty"`
	Preview         json.RawMessage `json:"preview,omitempty"`
	Artifact        json.RawMessage `json:"artifact,omitempty"`
	Ship            json.RawMessage `json:"ship,omitempty"`
	PrivateNetwork  json.RawMessage `json:"private_network,omitempty"`
	BucketLinks     json.RawMessage `json:"bucket_links,omitempty"`
}

type SpecView struct {
	Build, Start, Ref, Health string
	Port                      int
	Worker                    bool
	Machines                  []string
}

// A v1 approval or flat replay cannot account for even an optional recipe.
// Older readers may recover a live unit using its flat fields, but may not
// authorize a successor which would silently discard the extra settings.
func (c spec) flatSettings() bool {
	return len(c.Requires) == 0 && len(c.BuildSettings) == 0 && len(c.HostingPlan) == 0 &&
		len(c.Preview) == 0 && len(c.Artifact) == 0 && len(c.Ship) == 0 &&
		len(c.PrivateNetwork) == 0 && len(c.BucketLinks) == 0
}

type SpecKey struct {
	Owner    string
	Validate func(raw json.RawMessage, flat SpecView) error
}

type SpecKeys struct {
	wiring  registry.Wiring
	readers map[string]SpecKey
}

func (c spec) extension(name string) (json.RawMessage, bool) {
	switch name {
	case "build_settings":
		return c.BuildSettings, true
	case "hosting_plan":
		return c.HostingPlan, true
	case "preview":
		return c.Preview, true
	case "artifact":
		return c.Artifact, true
	case "ship":
		return c.Ship, true
	case "private_network":
		return c.PrivateNetwork, true
	case "bucket_links":
		return c.BucketLinks, true
	default:
		return nil, false
	}
}

func (k *SpecKeys) Register(key string, d SpecKey) {
	k.wiring.Register(func() {
		if _, ok := (spec{}).extension(key); !ok || d.Owner == "" || d.Validate == nil || k.readers[key].Validate != nil {
			panic("hosting: invalid or duplicate release spec reader")
		}
		if k.readers == nil {
			k.readers = make(map[string]SpecKey)
		}
		k.readers[key] = d
	})
}

func (k *SpecKeys) names() []string {
	k.wiring.Freeze()
	return slices.Sorted(maps.Keys(k.readers))
}

// Validate only on admission and pending execution. Refuse absent or malformed
// required objects, even if a permissive owner decoder would accept JSON null.
func (k *SpecKeys) validatePending(c spec) error {
	k.wiring.Freeze()
	for i, key := range c.Requires {
		raw, _ := c.extension(key)
		if k.readers[key].Validate == nil || len(raw) == 0 || slices.Contains(c.Requires[:i], key) {
			return ErrSpec
		}
	}
	for key, reader := range k.readers {
		raw, _ := c.extension(key)
		if len(raw) == 0 {
			continue
		}
		if data := bytes.TrimSpace(raw); len(data) == 0 || data[0] != '{' || !json.Valid(data) {
			return ErrSpec
		}
		flat := SpecView{Build: c.Build, Start: c.Start, Ref: c.Ref, Health: c.Health, Port: c.Port, Worker: c.Worker}
		for _, m := range c.Machines {
			flat.Machines = append(flat.Machines, m.ID)
		}
		if reader.Validate(slices.Clone(raw), flat) != nil {
			return ErrSpec
		}
	}
	return nil
}
