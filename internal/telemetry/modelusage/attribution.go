package modelusage

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/everstacklabs/everstack/internal/telemetry/metrics"
)

// Span is the minimal graph needed to distinguish a mirrored measurement
// from a second, equally priced call. Attrs must be a read-model copy.
type Span struct {
	ID, Parent, Name string
	Attrs            map[string]string
}

type Total struct {
	USD                                      float64
	Priced, Unpriced                         uint32
	Input, Output, Tokens, Cached, Reasoning int64
}

type reading struct {
	Span
	usage                                   Measurement
	cost                                    float64
	priced                                  bool
	duplicate, hasTokenChild, hasPriceChild bool
}

func (r *reading) modelCall() bool {
	name := strings.ToLower(r.Name)
	typ := strings.ToLower(r.Attrs["span.type"])
	obs := strings.ToLower(r.Attrs["observation.type"])
	return strings.HasPrefix(name, "provider.") || strings.HasPrefix(name, "agent.turn.") ||
		strings.HasPrefix(name, "gen_ai") || strings.Contains(name, "llm_request") ||
		typ == "generation" || typ == "llm" || typ == "llm_request" || obs == "generation" || obs == "llm" ||
		First(r.Attrs, "gen_ai.operation.name", "gen_ai.usage.input_tokens", "gen_ai.usage.output_tokens", "cost.unpriced") != "" ||
		First(r.Attrs, ModelKeys...) != ""
}

// Attribute calculates one trace. Price and usage can live on different
// levels. Keep the deepest available measurement of each on each branch.
// A wrapper never wins over a child just because that child reported zero.
// Equal sibling attempts are distinct. A replay of the same span is not.
func Attribute(spans []Span) Total {
	return attribute(spans, metrics.CalculateUsageCost)
}

// read handles only the measurements. Every span, even one with no
// attributes or a legacy response formatter, still connects its descendants
// to their parents.
func (r *reading) read(s Span) {
	r.Span = s
	a := s.Attrs
	if a == nil {
		return
	}
	if s.Name == "gateway.response.process" {
		a["cost.included"], a["usage.included"] = "false", "false"
		return
	}
	// Some older traces only captured the serialized breakdown.
	if raw := a["llm.cost_details"]; raw != "" && a["llm.cost.total"] == "" {
		var parts map[string]float64
		if json.Unmarshal([]byte(raw), &parts) == nil {
			if total, ok := parts["total"]; ok && total >= 0 {
				a["llm.cost.total"] = strconv.FormatFloat(total, 'f', -1, 64)
			}
		}
	}
	r.usage = Tokens(a)
	r.cost, _, r.priced = Price(a)
}

// A replay can carry a price and its earlier copy the only token
// measurement. Keep the complete token partition together. Never merge
// prompts, credentials, estimated amounts or unrelated span metadata.
func (r *reading) absorbReplay(other *reading) {
	if r.priced && !r.usage.HasUsage && other.usage.HasUsage {
		for _, k := range tokenKeys {
			if v, ok := other.Attrs[k]; ok {
				r.Attrs[k] = v
			} else {
				delete(r.Attrs, k)
			}
		}
		r.usage = other.usage
	}
	other.duplicate = true
	if other.Attrs != nil {
		other.Attrs["cost.included"], other.Attrs["usage.included"] = "false", "false"
	}
}

func attribute(spans []Span, calculate Calculator) Total {
	rows := make([]reading, len(spans))
	byID := make(map[string]*reading, len(rows))
	for i, s := range spans {
		r := &rows[i]
		r.read(s)
		if s.ID == "" {
			continue
		}
		if prev := byID[s.ID]; prev != nil {
			if (!prev.priced && r.priced) || (prev.priced == r.priced && !prev.usage.HasUsage && r.usage.HasUsage) {
				r.absorbReplay(prev)
			} else {
				prev.absorbReplay(r)
				continue
			}
		}
		byID[s.ID] = r
	}

	// Each parent is visited at most once per measurement kind. The flags
	// also terminate walks over cycles in malformed imported data.
	for i := range rows {
		r := &rows[i]
		if r.duplicate || !r.usage.HasUsage {
			continue
		}
		for p := byID[r.Parent]; p != nil && p != r && !p.hasTokenChild; p = byID[p.Parent] {
			p.hasTokenChild = true
		}
	}
	for i := range rows {
		r := &rows[i]
		if r.duplicate {
			continue
		}
		if !r.hasTokenChild && r.usage.HasUsage && !r.priced {
			Enrich(r.Attrs, "catalog.read", calculate)
			r.cost, _, r.priced = Price(r.Attrs)
		}
		if !r.priced {
			continue
		}
		for p := byID[r.Parent]; p != nil && p != r && !p.hasPriceChild; p = byID[p.Parent] {
			p.hasPriceChild = true
		}
	}
	var total Total
	for i := range rows {
		r := &rows[i]
		if r.duplicate {
			continue
		}
		if r.priced {
			contributes := !r.hasPriceChild
			r.Attrs["cost.included"] = strconv.FormatBool(contributes)
			if contributes {
				total.USD += r.cost
				total.Priced++
				if r.Attrs["cost.source"] == "" {
					_, key, _ := Price(r.Attrs)
					r.Attrs["cost.source"] = key
				}
			}
		}
		u := r.usage
		if !u.HasUsage {
			continue
		}
		contributes := !r.hasTokenChild
		r.Attrs["usage.included"] = strconv.FormatBool(contributes)
		if !contributes {
			continue
		}
		if u.Valid {
			total.Input += int64(u.Input)
			total.Output += int64(u.Output)
			total.Tokens += int64(u.Total)
			total.Cached += int64(u.CacheRead)
			total.Reasoning += int64(u.Reasoning)
		}
		if r.priced || !r.modelCall() {
			continue
		}
		// A wrapper may carry the only measurement for a sampled-out call.
		covered := false
		for p, n := byID[r.Parent], 0; p != nil && n < len(rows); p, n = byID[p.Parent], n+1 {
			if p.hasPriceChild {
				break
			}
			if p.priced {
				covered = true
				break
			}
			if p.hasTokenChild && !p.priced && p.Parent == r.ID {
				break
			}
		}
		if !covered {
			r.Attrs["cost.unpriced"] = "true"
			total.Unpriced++
		}
	}
	return total
}
