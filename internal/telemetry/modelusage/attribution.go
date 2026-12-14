package modelusage

import (
	"math"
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
	USD, Savings                             float64
	Priced, Unpriced                         uint32
	Input, Output, Tokens, Cached, Reasoning int64
}

type reading struct {
	Span
	usage                                   Measurement
	cost                                    float64
	savings                                 float64
	hasSavings, hasSavingsChild             bool
	priced                                  bool
	source                                  string
	missing, hasMissingChild                bool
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
	r.usage = Tokens(a)
	r.readPrice()
	if raw := First(a, "cost.savings_usd", "cache.savings"); raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil && v >= 0 && !math.IsInf(v, 0) {
			r.savings, r.hasSavings = v, true
		}
	}
}

// A turn can be the only surviving measurement after sampling. Retain its
// known amount for the trace subtotal, without making that amount a price
// for the entire call in Price, enrichment, alerts or downstream billing.
func (r *reading) readPrice() {
	r.cost, r.source, r.priced = Price(r.Attrs)
	if !r.priced && r.Attrs["cost.unpriced"] == "true" {
		const key = "cost.known_subtotal_usd"
		v, err := strconv.ParseFloat(strings.TrimSpace(r.Attrs[key]), 64)
		if err == nil && v > 0 && !math.IsInf(v, 0) {
			r.cost, r.source, r.priced = v, key, true
		}
	}
}

func (r *reading) markPriceParents(byID map[string]*reading) {
	if !r.priced {
		return
	}
	for p := byID[r.Parent]; p != nil && p != r && !p.hasPriceChild; p = byID[p.Parent] {
		p.hasPriceChild = true
	}
}

func (r *reading) covered(byID map[string]*reading) bool {
	// A discarded wrapper cannot price an unmeasured sibling. A partial
	// subtotal cannot cover the missing calls that produced it either.
	for p, n := byID[r.Parent], 0; p != nil && p != r && n < len(byID); p, n = byID[p.Parent], n+1 {
		if p.hasPriceChild {
			return false
		}
		if p.priced {
			return p.Attrs["cost.unpriced"] != "true"
		}
	}
	return false
}

// Prefer positive evidence of a missing price over a copy with no
// measurement. Any complete price, even zero, supersedes a subtotal.
func (r *reading) priceRank() int {
	switch {
	case r.priced && r.Attrs["cost.unpriced"] != "true":
		return 3
	case r.priced:
		return 2
	case r.Attrs["cost.unpriced"] == "true":
		return 1
	default:
		return 0
	}
}

func (u Measurement) tokenRank() int {
	switch {
	case !u.HasUsage:
		return 0
	case !u.Valid || u.Total == 0:
		return 1
	case u.Incomplete:
		return 2
	default:
		return 3
	}
}

// One copy can carry a complete price and another a better token split.
// Keep the entire partition together. Never merge unrelated span metadata.
func (r *reading) absorbReplay(other *reading) {
	// Cache savings can be reported on a different copy from the actual
	// price, including when the price was explicitly zero.
	if !r.hasSavings && other.hasSavings {
		r.hasSavings, r.savings = true, other.savings
		if r.Attrs != nil {
			r.Attrs["cost.savings_usd"] = First(other.Attrs, "cost.savings_usd", "cache.savings")
		}
	}
	if r.Attrs != nil && r.Attrs["cost.unpriced_cached_calls"] == "" && other.Attrs["cost.unpriced_cached_calls"] != "" {
		r.Attrs["cost.unpriced_cached_calls"] = other.Attrs["cost.unpriced_cached_calls"]
	}
	if other.usage.tokenRank() > r.usage.tokenRank() {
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
		if other.Attrs["cost.unpriced"] == "true" {
			other.Attrs["cost.unpriced_included"] = "false"
		}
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
			if r.priceRank() > prev.priceRank() || (r.priceRank() == prev.priceRank() && r.usage.tokenRank() > prev.usage.tokenRank()) {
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
		if r.duplicate {
			continue
		}
		r.markPriceParents(byID)
		if r.hasSavings {
			for p := byID[r.Parent]; p != nil && p != r && !p.hasSavingsChild; p = byID[p.Parent] {
				p.hasSavingsChild = true
			}
		}
		if !r.usage.HasUsage {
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
		if !r.hasTokenChild && !r.hasPriceChild && r.usage.HasUsage && !r.priced {
			Enrich(r.Attrs, "catalog.read", calculate)
			r.readPrice()
			r.markPriceParents(byID)
		}
	}
	// Missing-price evidence is independent of token evidence. A call can
	// lack both a rate and a token split, while its wrapper still has usage.
	for i := range rows {
		r := &rows[i]
		if r.duplicate || r.Name == "gateway.response.process" {
			continue
		}
		r.missing = r.Attrs["cost.unpriced"] == "true" ||
			(!r.priced && !r.hasPriceChild && !r.hasTokenChild && r.usage.HasUsage && r.modelCall())
		if !r.missing {
			continue
		}
		for p := byID[r.Parent]; p != nil && p != r && !p.hasMissingChild; p = byID[p.Parent] {
			p.hasMissingChild = true
		}
	}
	var total Total
	for i := range rows {
		r := &rows[i]
		if r.duplicate {
			continue
		}
		if r.hasSavings && !r.hasSavingsChild {
			total.Savings += r.savings
		}
		if r.priced {
			contributes := !r.hasPriceChild
			r.Attrs["cost.included"] = strconv.FormatBool(contributes)
			if contributes {
				total.USD += r.cost
				total.Priced++
				if r.Attrs["cost.source"] == "" {
					r.Attrs["cost.source"] = r.source
				}
			}
		}
		if r.missing {
			included := !r.hasMissingChild && !r.covered(byID)
			r.Attrs["cost.unpriced_included"] = strconv.FormatBool(included)
			if included {
				r.Attrs["cost.unpriced"] = "true"
				total.Unpriced++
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
	}
	return total
}
