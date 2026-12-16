// Package consentdigest defines the wire encoding of push consent. Recipe
// revisions, request IDs and other bookkeeping are not consent inputs.
package consentdigest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/everstacklabs/everstack/internal/hosting/registry"
)

type Version uint8
type Machine struct{ ID, Incarnation string }

// The field names, order, nil slices and JSON escaping are all part of v1.
type V1Fields struct {
	Build, Start, Health, Version string
	Keep                          bool
	Machines                      []Machine
	Minimum, RPM                  int
	Services                      []string
}

func V1(f V1Fields) string {
	data, _ := json.Marshal(f)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

type Part struct{ Name, Digest string }

func validName(name string) bool {
	return name != "" && !strings.ContainsAny(name, "\x00\r\n")
}

func (p Part) valid() bool {
	if !validName(p.Name) || len(p.Digest) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(p.Digest)
	return err == nil
}

// Compose returns an empty string (never a storable digest) for malformed
// input, a repeated name or an unsupported profile. Only V1 encodes v1.
func Compose(v Version, parts []Part) string {
	if v != 2 && v != 3 {
		return ""
	}
	parts = slices.Clone(parts)
	slices.SortFunc(parts, func(a, b Part) int { return strings.Compare(a.Name, b.Name) })
	h := sha256.New()
	fmt.Fprintf(h, "evs-consent-v%d\x00", v)
	for i, p := range parts {
		if !p.valid() || (i > 0 && parts[i-1].Name == p.Name) {
			return ""
		}
		fmt.Fprintf(h, "%s\x00%s\n", p.Name, p.Digest)
	}
	return hex.EncodeToString(h.Sum(nil))
}

type PartInput struct {
	Tenant, Label, Placement, ReleaseID string
	Spec                                json.RawMessage
}

type PartSource func(ctx context.Context, in PartInput) (Part, bool, error)
type source struct {
	owner string
	read  PartSource
}
type Parts struct {
	wiring  registry.Wiring
	sources map[string]source
}

func (p *Parts) Register(name, owner string, src PartSource) {
	p.wiring.Register(func() {
		if !validName(name) || owner == "" || src == nil || p.sources[name].read != nil {
			panic("hosting: invalid or duplicate consent part")
		}
		if p.sources == nil {
			p.sources = make(map[string]source)
		}
		p.sources[name] = source{owner, src}
	})
}

func (p *Parts) Freeze() { p.wiring.Freeze() }

// Collect never returns partial consent on error. An optional source may
// explicitly declare itself absent, but cannot replace another owner's part.
func (p *Parts) Collect(ctx context.Context, in PartInput) ([]Part, error) {
	p.Freeze()
	var parts []Part
	for _, name := range slices.Sorted(maps.Keys(p.sources)) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		s := p.sources[name]
		input := in
		input.Spec = slices.Clone(in.Spec)
		part, ok, err := s.read(ctx, input)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		if part.Name != name || !part.valid() {
			return nil, errors.New("invalid consent part from " + s.owner)
		}
		parts = append(parts, part)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return parts, nil
}
