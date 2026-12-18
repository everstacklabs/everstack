// Package pricing defines the optional price view used by hosting reports.
// Raw resource measurements are available even when no price book exists.
package pricing

import (
	"math/big"
	"time"
)

type Pin struct {
	Version int64  `json:"version"`
	SHA256  string `json:"sha256"`
}

// Selector excludes root disk. Database sizes are catalog IDs, never inferred
// from compute or disk. Other metrics select a single rate by key.
type Selector struct {
	Class     string `json:"class,omitempty"`
	CPUMillis int64  `json:"cpu_millis,omitempty"`
	MemoryMiB int64  `json:"memory_mib,omitempty"`
	Engine    string `json:"engine,omitempty"`
	SizeID    string `json:"size_id,omitempty"`
	Metric    string `json:"metric,omitempty"`
}

type Formula struct {
	CPU string `json:"cpu"`
	RAM string `json:"ram"`
}

type Allowance struct {
	Key                   string    `json:"key"`
	PlanID                string    `json:"plan_id"`
	Metric                string    `json:"metric"`
	Quantity              string    `json:"quantity"`
	Unit                  string    `json:"unit"`
	Scope                 string    `json:"scope"`
	Period                string    `json:"period"`
	PooledAcrossInstances bool      `json:"pooled_across_instances"`
	Selector              *Selector `json:"selector,omitempty"`
	OverageRateKey        string    `json:"overage_rate_key,omitempty"`
	Active                bool      `json:"active"`
}

// Measurement is an already attributed physical quantity in a single UTC
// month. Quantity is signed to support corrections. A missing reading is nil.
type Measurement struct {
	RateKey       string
	VerifiedShape *Selector
	Unit          string
	Quantity      *big.Int
}

// SandboxRates is supplied per request by the existing sandbox meter for
// the verified tenant. Resolve terms once, then accrue each exact profile
// for an hour and for [monthStart, monthStart + 1 UTC month).
type SandboxRates func(shape Selector, monthStart time.Time) (SandboxToday, bool)

type SandboxToday struct {
	HourMicros      string `json:"hour_micros"`
	FullMonthMicros string `json:"full_month_micros"`
	PlanTier        string `json:"plan_tier"`
}

type Projection struct {
	SchemaVersion int `json:"schema_version"`
	Pin
	EffectiveMonth string      `json:"effective_month"`
	Month          string      `json:"month"`
	Currency       string      `json:"currency"`
	Tentative      bool        `json:"tentative"`
	ShowPrices     bool        `json:"show_prices"`
	Basis          string      `json:"basis"`
	Rates          []Rate      `json:"rates"`
	Allowances     []Allowance `json:"allowances"`
}

type Rate struct {
	Key             string        `json:"key"`
	Selector        Selector      `json:"selector"`
	Unit            string        `json:"unit"`
	Mode            string        `json:"mode"`
	UnitMicros      *string       `json:"unit_micros"`
	Formula         *Formula      `json:"formula,omitempty"`
	Label           string        `json:"label,omitempty"`
	BundleBytes     string        `json:"bundle_bytes,omitempty"`
	FullMonthMicros *string       `json:"full_month_micros"`
	Basis           string        `json:"basis,omitempty"`
	SandboxToday    *SandboxToday `json:"sandbox_today"`
	Reason          string        `json:"reason,omitempty"`
}
