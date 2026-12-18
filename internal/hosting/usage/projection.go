package usage

import (
	"cmp"
	"math/big"
	"slices"
	"strconv"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/pricing"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
)

// Snapshot contains only the authorized projection. In particular, it never
// includes the worker's tenant-wide revision or any raw source identifiers.
type Snapshot struct {
	Month      string      `json:"month"`
	StartedAt  *time.Time  `json:"started_at"`
	AsOf       *time.Time  `json:"as_of"`
	Closed     bool        `json:"closed"`
	Revision   string      `json:"revision"`
	Pricing    *Pricing    `json:"pricing"`
	Allowances []Allowance `json:"allowances"`
}

type Pricing struct {
	pricing.Pin
	Currency  string `json:"currency"`
	Tentative bool   `json:"tentative"`
	Basis     string `json:"basis"`
}

// Allowance describes confirmed capacity. There is deliberately no usage,
// balance, plan name or sibling instance breakdown in this type.
type Allowance struct {
	Scope               string     `json:"scope"`
	Metric              string     `json:"metric"`
	Unit                string     `json:"unit"`
	Quantity            *string    `json:"quantity"`
	Unlimited           bool       `json:"unlimited"`
	PeriodStart         *time.Time `json:"period_start"`
	PeriodEnd           *time.Time `json:"period_end"`
	ChangedDuringPeriod bool       `json:"changed_during_period"`
}

type Home struct {
	Snapshot
	Projects []Summary `json:"projects"`
	// ProjectsTruncated is true when Home stopped at 100 projects. Open a
	// project left out to read its own usage.
	ProjectsTruncated bool `json:"projects_truncated"`
}

type Project struct {
	Snapshot
	Summary
	Months       []string      `json:"months"`
	Environments []Environment `json:"environments"`
	Components   []Component   `json:"components"`
	Rows         []Detail      `json:"rows"`
	Next         *string       `json:"next"`
}

type Environment struct {
	EnvironmentID string  `json:"environment_id"`
	Name          *string `json:"name"`
}

type Component struct {
	EnvironmentID string  `json:"environment_id"`
	ComponentID   string  `json:"component_id"`
	Kind          string  `json:"kind"`
	Name          *string `json:"name"`
}

type Summary struct {
	ProjectID string   `json:"project_id"`
	Totals    Totals   `json:"totals"`
	Gaps      []string `json:"gaps"`
}

type Totals struct {
	Metrics             []Line  `json:"metrics"`
	SandboxChargeMicros *string `json:"sandbox_charge_micros"`
	SandboxQuality      string  `json:"sandbox_quality"`
	EstimateMicros      *string `json:"estimate_micros"`
	EstimateQuality     string  `json:"estimate_quality"`
}

type Detail struct {
	EnvironmentID string `json:"environment_id"`
	ComponentID   string `json:"component_id"`
	Kind          string `json:"kind"`
	Line
}

type Line struct {
	Metric         string   `json:"metric"`
	Dimension      string   `json:"dimension"`
	Unit           string   `json:"unit"`
	Quantity       *string  `json:"quantity"`
	Quality        string   `json:"quality"`
	UsageMonth     string   `json:"usage_month"`
	EstimateMicros *string  `json:"estimate_micros"`
	Pricing        *Pricing `json:"pricing"`
}

func price(pin *pricing.Pin) *Pricing {
	if pin == nil {
		return nil
	}
	return &Pricing{Pin: *pin, Currency: "USD", Tentative: true, Basis: "sandbox"}
}

func (r Report) snapshot(showPrices bool, allowances []Allowance) Snapshot {
	if allowances == nil {
		allowances = []Allowance{}
	}
	out := Snapshot{Month: r.Month, StartedAt: r.StartedAt, AsOf: r.AsOf, Closed: r.Closed, Allowances: allowances}
	if showPrices {
		out.Pricing = price(r.Pricing)
	}
	return out
}

// Home consumes one ledger read, including projects with no observations.
func (r Report) Home(showPrices bool, allowances []Allowance) Home {
	out := Home{Snapshot: r.snapshot(showPrices, allowances), Projects: []Summary{}, ProjectsTruncated: r.ProjectsTruncated}
	rows := r.Rows // Both lists are in project ID order.
	for _, id := range r.Projects {
		n := 0
		for n < len(rows) && rows[n].ProjectID == id {
			n++
		}
		summary, _ := r.summarize(id, rows[:n], out.Pricing != nil, false)
		out.Projects = append(out.Projects, summary)
		rows = rows[n:]
	}
	return out
}

// Project builds a complete visible result. Hash and page it only after
// aggregation so rows=none and all pages share the same totals and revision.
func (r Report) Project(id string, showPrices bool, allowances []Allowance) (Project, error) {
	if len(r.Projects) != 1 || r.Projects[0] != id || r.projects[id] == nil {
		return Project{}, projects.ErrNotFound
	}
	out := Project{Snapshot: r.snapshot(showPrices, allowances), Months: r.Months,
		Environments: []Environment{}, Components: []Component{}}
	for _, s := range r.Scopes {
		var name *string
		if n := r.names[s]; n != "" {
			name = &n
		}
		if s.ComponentID == "" {
			out.Environments = append(out.Environments, Environment{s.EnvironmentID, name})
		} else {
			out.Components = append(out.Components, Component{s.EnvironmentID, s.ComponentID, s.Kind, name})
		}
	}
	out.Summary, out.Rows = r.summarize(id, r.Rows, out.Pricing != nil, true)
	return out, nil
}

// A missing contribution does not initialize a sum to zero. Preserve signed
// integer micros, including a genuine zero or an exact reversal.
type sum struct {
	value   big.Int
	quality string
}

func (s *sum) add(raw *string, quality string) {
	if raw == nil {
		return
	}
	n, ok := new(big.Int).SetString(*raw, 10)
	if !ok {
		return
	}
	s.value.Add(&s.value, n)
	if s.quality == "" || quality == "partial" || quality == "estimated" && s.quality == "measured" {
		s.quality = quality
	}
}

func (s *sum) result(partial bool) (*string, string) {
	if s.quality == "" {
		return nil, "unavailable"
	}
	v := s.value.String()
	if partial {
		return &v, "partial"
	}
	return &v, s.quality
}

type lineTotal struct {
	line               Line
	quantity, estimate sum
}

func (r Report) summarize(id string, rows []Row, priced, details bool) (Summary, []Detail) {
	stats := r.projects[id]
	gaps := slices.Clone(stats.gaps)
	if !priced {
		gaps = slices.DeleteFunc(gaps, func(code string) bool { return code == "sandbox_terms_unavailable" })
		gaps = compactGaps(append(gaps, "prices_unavailable"))
	}
	var incomplete, missingCharge, missingEstimate bool
	for _, code := range gaps {
		switch code {
		case "collection_interrupted", "allocation_proof_lost", "membership_gap", "catching_up", "reading_unavailable", "unobserved":
			incomplete = true
		case "sandbox_terms_unavailable":
			missingCharge = true
		case "shape_unavailable", "build_incomplete":
			missingEstimate = true
		case "correction_prices_unavailable":
			missingCharge, missingEstimate = true, true
		}
	}
	type key struct{ metric, dimension, month string }
	lines := map[key]*lineTotal{}
	detail := []Detail{}
	var sandbox, tentative sum
	for _, row := range rows {
		line := Line{Metric: row.Metric, Dimension: row.Dimension, Unit: row.Unit,
			Quantity: &row.Quantity, Quality: row.Quality, UsageMonth: row.UsageMonth}
		if priced && row.Pricing != nil {
			line.Pricing = price(row.Pricing)
			if row.Metric == "compute" || row.Metric == "build" {
				line.EstimateMicros = row.EstimateMicros
			}
		}
		switch row.Metric {
		case "compute.sandbox_charge":
			if line.Pricing == nil {
				continue
			}
			sandbox.add(line.Quantity, line.Quality)
		case "compute", "build":
			if line.EstimateMicros == nil {
				missingEstimate = true
			} else if row.Metric == "compute" || *line.EstimateMicros != "0" {
				// A known included build alone says nothing about the
				// price of its machine. Keep its zero on the build line.
				tentative.add(line.EstimateMicros, "estimated")
				if row.Quality == "partial" {
					missingEstimate = true
				}
			}
		}
		if details {
			detail = append(detail, Detail{row.EnvironmentID, row.ComponentID, row.Kind, line})
		}
		k := key{row.Metric, row.Dimension, row.UsageMonth}
		t := lines[k]
		if t == nil {
			t = &lineTotal{line: line}
			lines[k] = t
		}
		if line.Metric != "copies.peak" {
			t.quantity.add(line.Quantity, line.Quality)
		}
		t.estimate.add(line.EstimateMicros, "estimated")
	}
	out := Totals{Metrics: make([]Line, 0, len(lines))}
	for _, t := range lines {
		l := t.line
		l.Quantity, l.Quality = t.quantity.result(false)
		if l.Metric == "copies.peak" {
			n := strconv.Itoa(stats.peak)
			l.Quantity, l.Quality = &n, "measured"
		}
		if (l.Metric == "copies.current" || l.Metric == "copies.peak") && (incomplete || slices.Contains(gaps, "copies_stale")) {
			l.Quality = "partial"
		}
		l.EstimateMicros, _ = t.estimate.result(false)
		out.Metrics = append(out.Metrics, l)
	}
	slices.SortFunc(out.Metrics, func(a, b Line) int {
		return cmp.Or(cmp.Compare(a.Metric, b.Metric), cmp.Compare(a.Dimension, b.Dimension), cmp.Compare(a.UsageMonth, b.UsageMonth))
	})
	out.SandboxChargeMicros, out.SandboxQuality = sandbox.result(incomplete || missingCharge)
	out.EstimateMicros, out.EstimateQuality = tentative.result(incomplete || missingEstimate)
	return Summary{ProjectID: id, Totals: out, Gaps: gaps}, detail
}
