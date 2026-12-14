package sandbox

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/pkg/plans"
)

// An allocation's rates belong to its durable billing window. They are
// never decoded from customer-provided sandbox configuration or a backend.
// Closed rows retain the full audit snapshot in sandbox_usage_records.
type computeTerms struct {
	Version int                  `json:"version"`
	Tier    string               `json:"tier"`
	Pricing SandboxPricingConfig `json:"pricing"`
}

func (t computeTerms) multiplier() float64 {
	if rate := t.Pricing.TierMultipliers[t.Tier]; rate > 0 {
		return rate
	}
	return 1
}

func (t computeTerms) validate() error {
	p := t.Pricing
	if t.Version != 1 || strings.TrimSpace(t.Tier) == "" || p.Currency != "USD" {
		return errors.New("unknown sandbox pricing terms")
	}
	for _, v := range []float64{p.CPUPerHourUSD, p.MemoryGBPerHourUSD, p.DiskGBPerHourUSD, p.PlatformFeePerHourUSD, p.IncludedDiskGiB, p.DiskTier2ThresholdGiB, p.DiskTier2Multiplier, p.TierMultipliers[t.Tier]} {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			return errors.New("invalid sandbox rate")
		}
	}
	return nil
}

func decodeComputeTerms(raw []byte) (computeTerms, error) {
	var t computeTerms
	if err := json.Unmarshal(raw, &t); err != nil {
		return computeTerms{}, fmt.Errorf("decode sandbox pricing: %w", err)
	}
	return t, t.validate()
}

// Only the billing resolver distinguishes a failed managed tier lookup
// from a verified free tenant. A soft-deleted installation can still own
// an outstanding charge. Admission continues to require an active owner.
func (m *SandboxManager) SetComputeTierResolver(fn func(context.Context, string) (string, error)) {
	if fn == nil {
		m.computeTierResolver.Store(nil)
		return
	}
	m.computeTierResolver.Store(&fn)
}

// Honor an explicit deployment override before translating a public label
// to its catalog key. Existing opening quotes always keep their saved key.
func rateTier(pricing SandboxPricingConfig, tier string) string {
	if _, ok := pricing.TierMultipliers[tier]; ok {
		return tier
	}
	return plans.CanonicalTier(tier)
}

func (m *SandboxManager) currentComputeTerms(ctx context.Context, tenant string) (computeTerms, error) {
	if m == nil || tenant == "" {
		return computeTerms{}, errors.New("missing sandbox pricing source or tenant")
	}
	pricing, err := m.readSandboxPricing(ctx, m.globalConfig.Pricing)
	if err != nil {
		return computeTerms{}, err
	}
	if pricing.Currency == "" {
		pricing.Currency = "USD"
	}
	tier := ""
	if fn := m.computeTierResolver.Load(); fn != nil {
		tier, err = (*fn)(ctx, tenant)
		if err != nil {
			return computeTerms{}, fmt.Errorf("resolve compute tier: %w", err)
		}
	} else {
		tier = m.resolveTenantTier(tenant)
	}
	terms := computeTerms{Version: 1, Tier: rateTier(pricing, tier), Pricing: pricing}
	return terms, terms.validate()
}

// Prefer a durable start without a quote to losing the allocation when
// the pricing store is temporarily unavailable. The first successful meter
// observation must acquire a quote before it can publish that window.
func (m *SandboxManager) openingTerms(ctx context.Context, tenant string) []byte {
	terms, err := m.currentComputeTerms(ctx, tenant)
	if err == nil {
		var raw []byte
		raw, err = json.Marshal(terms)
		if err == nil {
			return raw
		}
	}
	logger.WithError(err).Warn("sandbox: unable to capture opening rates, will retry before metering")
	return nil
}

// Pinned terms are read without consulting today's plan or runtime_config.
// On upgrade or a failed opening lookup, compare against both ownership
// and the start. A racing closer or another gateway can win the first read.
func (m *SandboxManager) termsForMeter(ctx context.Context, db *sqlx.DB, id, tenant string, started time.Time, raw []byte) (computeTerms, error) {
	if len(raw) > 0 {
		return decodeComputeTerms(raw)
	}
	terms, err := m.currentComputeTerms(ctx, tenant)
	if err != nil {
		return computeTerms{}, err
	}
	candidate, err := json.Marshal(terms)
	if err != nil {
		return computeTerms{}, err
	}
	err = db.GetContext(ctx, &raw, `UPDATE sandbox_instances SET billing_terms=COALESCE(billing_terms,$4::jsonb)
  WHERE id=$1 AND tenant_id=$2 AND billing_started_at=$3
  RETURNING billing_terms`, id, tenant, started, candidate)
	if errors.Is(err, sql.ErrNoRows) {
		return computeTerms{}, err
	}
	if err != nil {
		return computeTerms{}, fmt.Errorf("capture sandbox rates: %w", err)
	}
	return decodeComputeTerms(raw)
}

// Only manager-created quotes for this exact allocation can cross the
// reconciler's VM-to-database boundary. A reused instance id is a new run.
type allocationQuote struct {
	start time.Time
	raw   []byte
}

func storedQuote(start time.Time, raw []byte) *allocationQuote {
	if start.IsZero() || len(raw) == 0 {
		return nil
	}
	return &allocationQuote{start: start, raw: raw}
}

func (m *SandboxManager) captureOpeningTerms(ctx context.Context, inst *Instance, tenant string) {
	inst.openingQuote = &allocationQuote{inst.BillingStartedAt, m.openingTerms(ctx, tenant)}
}

func (inst *Instance) OpeningRates() []byte {
	if inst == nil || inst.BillingStartedAt.IsZero() || inst.openingQuote == nil || !inst.openingQuote.start.Equal(inst.BillingStartedAt) {
		return nil
	}
	return inst.openingQuote.raw
}
