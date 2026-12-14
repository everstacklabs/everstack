// Package plans owns the canonical plans configuration schema and parsing.
package plans

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"strings"
	"sync"

	licv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/license/v1"
)

// DefaultPath is the repository and runtime location of the canonical plans file.
const DefaultPath = "pkg/plans/plans.json"

//go:embed plans.json
var embeddedPlansJSON []byte

var (
	embeddedOnce   sync.Once
	embeddedConfig *PlansConfig
	embeddedErr    error
)

// PlansConfig holds all plan definitions and shared pricing configuration.
type PlansConfig struct {
	Plans                 map[string]Plan        `json:"plans"`
	SiteDeliveryPricing   *SiteDeliveryPricing   `json:"site_delivery_pricing,omitempty"`
	BrowserRuntimePricing *BrowserRuntimePricing `json:"browser_runtime_pricing,omitempty"`
	SandboxComputePricing *SandboxComputePricing `json:"sandbox_compute_pricing,omitempty"`
	CreditPricing         *CreditPricing         `json:"credit_pricing,omitempty"`

	// FreeInferenceAllowlist is the cheap-model allowlist for platform-key
	// inference by a free organization (docs/design/prepaid-credits-v2.md
	// 6.8). Each entry is a "provider/model" glob (path.Match syntax,
	// case-insensitive); the provider part is the gateway provider name, so
	// a pattern never matches the same model served by another provider.
	// BYOK is never subject to it. An absent list allows nothing.
	FreeInferenceAllowlist []string `json:"free_inference_allowlist,omitempty"`
	// Guardrails are flat operational limits that apply to every
	// organization regardless of tier (6.8). S9 moves the remaining
	// hardcoded guardrails here.
	Guardrails *Guardrails `json:"guardrails,omitempty"`
}

// Guardrails are flat per-organization limits, the same for every tier.
type Guardrails struct {
	// MaxInflightPlatformRequests bounds concurrent platform-key provider
	// attempts per organization per gateway replica. It bounds the total
	// estimator error in flight and the crash-window settle loss
	// (docs/design/prepaid-credits-v2.md section 5). 0 means no cap.
	MaxInflightPlatformRequests int `json:"max_inflight_platform_requests"`
}

// CreditPricing is the machine-readable rate card for the usage-credit wallet.
// Every metered resource debits fungible credit at these rates. Rates that
// differ on Free carry a *Free variant. Retention is billed only for bytes held
// beyond the plan's retention window (its SESSION_RETENTION_DAYS usage limit).
// These values are the source of truth for the plan card's display strings,
// which used to be maintained by hand and drifted.
type CreditPricing struct {
	Currency                string  `json:"currency"`
	InferenceMarkup         float64 `json:"inference_markup"`
	ProcessedDataPerGiB     float64 `json:"processed_data_per_gib"`
	ProcessedDataPerGiBFree float64 `json:"processed_data_per_gib_free"`
	RetentionPerGiBMonth    float64 `json:"retention_per_gib_month"`
	ScoresPer1k             float64 `json:"scores_per_1k"`
	ScoresPer1kFree         float64 `json:"scores_per_1k_free"`
	// ExtraInstancePerMonth is the monthly wallet debit for each managed
	// instance an organization keeps running beyond its plan's instance
	// limit (docs/design/instance-over-limit.md): $10 per instance per
	// month, decided 2026-09-30. 0 disables the pay option.
	ExtraInstancePerMonth float64 `json:"extra_instance_per_month"`
	// Self-serve credit top-up policy (docs/design/prepaid-credits-v2.md
	// 6.3, decided 2026-09-29): presets and floor are pre-tax USD; tax is
	// added on top at checkout. The server rejects any amount below the floor
	// or above the ceiling; the ceiling defaults to $5,000 pending a fraud
	// review.
	TopUpPresetsUSD []int64 `json:"topup_presets_usd,omitempty"`
	TopUpMinUSD     int64   `json:"topup_min_usd,omitempty"`
	TopUpMaxUSD     int64   `json:"topup_max_usd,omitempty"`
}

// Plan defines a license and billing tier.
type Plan struct {
	Tier        string `json:"tier"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Deprecated: never populated in plans.json, so it is zero for every plan
	// and every consumer fell back to a private default. Use Trial.
	TrialDurationDays int `json:"trial_duration_days,omitempty"`
	// Trial is the plan's trial contract, or nil for a perpetual plan.
	// `"trial": null` is required rather than omitted so that "decided: no
	// trial" is distinguishable from "nobody decided".
	Trial         *TrialPolicy `json:"trial"`
	Pricing       Pricing      `json:"pricing"`
	Highlight     bool         `json:"highlight"`
	SeatLimit     int          `json:"seat_limit"`
	InstanceLimit int          `json:"instance_limit"`
	// InstanceIdleDays is the rolling inactivity window for managed instances.
	// Zero or absent means exempt. Never fall back to Starter for a missing tier.
	InstanceIdleDays int `json:"instance_idle_days,omitempty"`
	// Backups are the plan's application-backup caps. Plan fields rather
	// than usage_limits: license activation rejects unknown hard-cap types.
	Backups *BackupEntitlements `json:"backups,omitempty"`
	// Alerts are plan fields because license activation rejects unknown usage limit types.
	Alerts      *AlertEntitlements `json:"alerts,omitempty"`
	Features    []Feature          `json:"features"`
	UsageLimits []UsageLimit       `json:"usage_limits"`

	// CreditGrantUSD is the monthly grant for eligible self-hosted
	// subscriptions only. Cloud uses per-resource UsageLimits. Its one-time
	// signup credit comes from SandboxComputePricing.StarterCreditUSD.
	// InferenceCapUSD caps the share of the grant spendable
	// on platform-key inference. The retention window is the plan's
	// SESSION_RETENTION_DAYS usage limit; retention beyond it bills at
	// CreditPricing.RetentionPerGiBMonth.
	CreditGrantUSD  float64 `json:"credit_grant_usd,omitempty"`
	InferenceCapUSD float64 `json:"inference_cap_usd,omitempty"`
	CreditRollover  bool    `json:"credit_rollover,omitempty"`
}

// BackupEntitlements caps application backups for a plan
// (docs/design/backups-2026-11-30/pricing.md). -1 is unlimited.
// MaxPointsPerInstance 0 means only the organization caps apply.
type BackupEntitlements struct {
	ScheduleAllowed         bool  `json:"schedule_allowed"`
	ManualPerInstancePerDay int   `json:"manual_per_instance_per_day"`
	MaxRetentionDays        int   `json:"max_retention_days"`
	MaxPointsPerInstance    int   `json:"max_points_per_instance"`
	MaxPointsPerOrg         int   `json:"max_points_per_org"`
	MaxStorageBytesPerOrg   int64 `json:"max_storage_bytes_per_org"`
}

// BackupsForTier returns the backup caps for tier and the tier they came
// from. It fails closed: an unknown tier, or a plan without a backups
// block, gets the free plan's caps.
func (pc *PlansConfig) BackupsForTier(tier string) (BackupEntitlements, string) {
	if p, ok := pc.GetPlan(tier); ok && p.Backups != nil {
		return *p.Backups, p.Tier
	}
	if p, ok := pc.GetPlan("free"); ok && p.Backups != nil {
		return *p.Backups, p.Tier
	}
	return BackupEntitlements{ManualPerInstancePerDay: 1, MaxRetentionDays: 1, MaxPointsPerInstance: 1, MaxPointsPerOrg: 1, MaxStorageBytesPerOrg: 32 << 20}, "free"
}

// AlertEntitlements defines enabled rule caps and permitted notification targets.
// MaxEnabledRules is -1 for unlimited rules.
type AlertEntitlements struct {
	MaxEnabledRules int      `json:"max_enabled_rules"`
	TargetTypes     []string `json:"target_types"`
}

// Unlimited reports whether the plan allows unlimited enabled rules.
func (a AlertEntitlements) Unlimited() bool { return a.MaxEnabledRules == -1 }

// AllowsTargetType reports whether the notification target type is permitted.
func (a AlertEntitlements) AllowsTargetType(t string) bool {
	for _, allowed := range a.TargetTypes {
		if allowed == t {
			return true
		}
	}
	return false
}

// AlertsForTier fails closed to the free plan for unknown or unconfigured tiers.
func (pc *PlansConfig) AlertsForTier(tier string) AlertEntitlements {
	if p, ok := pc.GetPlan(tier); ok && p.Alerts != nil {
		return *p.Alerts
	}
	if p, ok := pc.GetPlan("free"); ok && p.Alerts != nil {
		return *p.Alerts
	}
	return AlertEntitlements{MaxEnabledRules: 1, TargetTypes: []string{"email"}}
}

// Feature represents a feature flag for a plan.
type Feature struct {
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
}

// UsageLimit represents a named plan usage limit. A value of -1 is unlimited.
//
// Billing says what crossing the limit means. Absent (the default) it is a
// hard cap that credit cannot buy past. UsageLimitBillingAllowance marks a
// Cloud usage allowance: usage up to Value each period is included in the
// plan and usage beyond it is paid from prepaid credit at OverageRateUSD per
// Unit (docs/design/cloud-plan-allowances.md). Allowances are a Cloud wallet
// concept, so they never travel in a license (ToProtoUsageLimits skips them).
type UsageLimit struct {
	Type    string `json:"type"`
	Value   int64  `json:"value"`
	SubText string `json:"subText,omitempty"`

	Unit           string  `json:"unit,omitempty"`
	Billing        string  `json:"billing,omitempty"`
	OverageRateUSD float64 `json:"overage_rate_usd,omitempty"`
}

// UsageLimitBillingAllowance is the UsageLimit.Billing value of a Cloud usage
// allowance (included each period, overage paid from credit).
const UsageLimitBillingAllowance = "allowance"

// Cloud compute allowance limit types (docs/design/cloud-plan-allowances.md).
const (
	UsageLimitSandboxVCPUHours      = "SANDBOX_VCPU_HOURS"
	UsageLimitSandboxMemoryGiBHours = "SANDBOX_MEMORY_GIB_HOURS"
	UsageLimitBrowserHours          = "BROWSER_HOURS"
)

// IsAllowance reports whether the limit is a Cloud usage allowance rather
// than a hard cap.
func (l UsageLimit) IsAllowance() bool {
	return strings.EqualFold(strings.TrimSpace(l.Billing), UsageLimitBillingAllowance)
}

// Pricing represents plan pricing for the supported billing periods.
type Pricing struct {
	Display    string          `json:"display,omitempty"`
	Monthly    string          `json:"monthly"`
	Yearly     string          `json:"yearly"`
	Discounted string          `json:"discounted,omitempty"`
	Suggested  string          `json:"suggested,omitempty"`
	PerSeat    *PerSeatPricing `json:"per_seat,omitempty"`
}

// PerSeatPricing represents pricing for each additional admin seat.
type PerSeatPricing struct {
	Monthly string `json:"monthly"`
	Yearly  string `json:"yearly"`
	SubText string `json:"subText,omitempty"`
}

// BrowserRuntimePricing defines the public hosted-browser meter. Browser time
// is separate from sandbox compute because the managed runtime reserves an
// additional tenant-isolated Chromium pod.
type BrowserRuntimePricing struct {
	Currency                string  `json:"currency"`
	BrowserHour             float64 `json:"browser_hour"`
	BillingIncrementSeconds int64   `json:"billing_increment_seconds"`
	MinimumSessionSeconds   int64   `json:"minimum_session_seconds"`
	IdlePoolBilling         bool    `json:"idle_pool_billing"`
}

// SiteDeliveryPricing is the reference delivery schedule. Its decimal byte
// amounts are independent of the HOSTING_STORAGE_BYTES publishing quota.
// OverageEnabled describes the schedule only. It does not activate charging.
type SiteDeliveryPricing struct {
	Currency               string                           `json:"currency"`
	EdgeRequestsPerMillion float64                          `json:"edge_requests_per_million"`
	TransferPerGB          float64                          `json:"transfer_per_gb"`
	StoragePerGBMonth      float64                          `json:"storage_per_gb_month"`
	Plans                  map[string]SiteDeliveryAllowance `json:"plans"`
}

type SiteDeliveryAllowance struct {
	EdgeRequests   int64 `json:"edge_requests"`
	TransferBytes  int64 `json:"transfer_bytes"`
	StorageBytes   int64 `json:"storage_bytes"`
	OverageEnabled bool  `json:"overage_enabled"`
	Custom         bool  `json:"custom"`
}

// SandboxComputePricing contains the canonical sandbox compute and storage rates.
type SandboxComputePricing struct {
	Currency               string             `json:"currency"`
	StarterCreditUSD       float64            `json:"starter_credit_usd"`
	CPUPerVCPUHour         float64            `json:"cpu_per_vcpu_hour"`
	MemoryPerGiBSecond     float64            `json:"memory_per_gib_second"`
	MemoryPerGiBHour       float64            `json:"memory_per_gib_hour"`
	DiskPerGiBSecond       float64            `json:"disk_per_gib_second"`
	DiskPerGiBHour         float64            `json:"disk_per_gib_hour"`
	PlatformPerSandboxHour float64            `json:"platform_per_sandbox_hour"`
	IncludedDiskGiB        float64            `json:"included_disk_gib"`
	DiskTier2ThresholdGiB  float64            `json:"disk_tier2_threshold_gib"`
	DiskTier2Multiplier    float64            `json:"disk_tier2_multiplier"`
	TierMultipliers        map[string]float64 `json:"tier_multipliers"`
	Sizes                  []SandboxSize      `json:"sizes"`
}

// SandboxSize is one supported CPU/memory shape. Customer-facing estimates
// and runtime validation should use these shapes instead of arbitrary mixes.
type SandboxSize struct {
	ID        string  `json:"id"`
	Label     string  `json:"label"`
	VCPU      float64 `json:"vcpu"`
	MemoryGiB float64 `json:"memory_gib"`
	DiskGiB   float64 `json:"disk_gib"`
}

// PlanLimits is the enforcement-oriented projection of a plan. UsageLimits
// includes every named entry in the plan's usage_limits block.
type PlanLimits struct {
	UsageLimits   map[string]int64
	InstanceLimit int
	SeatLimit     int
}

// Embedded parses and caches the plans configuration compiled into this package.
func Embedded() (*PlansConfig, error) {
	embeddedOnce.Do(func() {
		embeddedConfig, embeddedErr = Parse(embeddedPlansJSON)
	})
	return embeddedConfig, embeddedErr
}

// Parse parses plans configuration JSON.
func Parse(data []byte) (*PlansConfig, error) {
	var config PlansConfig
	if err := json.Unmarshal(data, &config); err != nil {
		return nil, fmt.Errorf("failed to parse plans config: %w", err)
	}
	return &config, nil
}

// LoadFromFile parses plans configuration from an on-disk override.
func LoadFromFile(path string) (*PlansConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read plans config: %w", err)
	}
	return Parse(data)
}

// Load uses an existing on-disk override when path is non-empty. If path is
// empty or does not exist, it falls back to the embedded configuration.
func Load(path string) (*PlansConfig, error) {
	if path == "" {
		return Embedded()
	}
	if _, err := os.Stat(path); err == nil {
		return LoadFromFile(path)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("failed to stat plans config: %w", err)
	}
	return Embedded()
}

// GetPlan returns the plan definition for tier.
func (pc *PlansConfig) GetPlan(tier string) (*Plan, bool) {
	if pc == nil {
		return nil, false
	}
	plan, ok := pc.Plans[tier]
	return &plan, ok
}

// GetAllPlans returns plans in the stable free, basic, pro, enterprise order,
// followed by any additional tiers.
func (pc *PlansConfig) GetAllPlans() []Plan {
	if pc == nil {
		return nil
	}

	result := make([]Plan, 0, len(pc.Plans))
	ordered := map[string]struct{}{}
	for _, tier := range []string{"free", "basic", "pro", "enterprise"} {
		if plan, ok := pc.Plans[tier]; ok {
			result = append(result, plan)
			ordered[tier] = struct{}{}
		}
	}
	for tier, plan := range pc.Plans {
		if _, ok := ordered[tier]; !ok {
			result = append(result, plan)
		}
	}
	return result
}

// CanonicalTier maps public plan names to their catalog keys. Unrecognized
// tiers are preserved after normalization so catalog lookups still fail closed.
func CanonicalTier(tier string) string {
	tier = strings.ToLower(strings.TrimSpace(tier))
	switch tier {
	case "starter":
		return "free"
	case "build":
		return "basic"
	case "scale":
		return "pro"
	default:
		return tier
	}
}

// GetPlanLimits returns all usage and top-level limits for tier.
func (pc *PlansConfig) GetPlanLimits(tier string) *PlanLimits {
	plan, ok := pc.GetPlan(tier)
	if !ok {
		return nil
	}

	limits := &PlanLimits{
		UsageLimits:   make(map[string]int64, len(plan.UsageLimits)),
		InstanceLimit: plan.InstanceLimit,
		SeatLimit:     plan.SeatLimit,
	}
	for _, limit := range plan.UsageLimits {
		limits.UsageLimits[limit.Type] = limit.Value
	}
	return limits
}

// GetCreditPricing returns the usage-credit rate card, or nil when unset.
func (pc *PlansConfig) GetCreditPricing() *CreditPricing {
	if pc == nil {
		return nil
	}
	return pc.CreditPricing
}

// FreeInferenceAllowed reports whether a free organization may be served
// model on provider's platform key. Matching is case-insensitive against
// "provider/model"; a malformed pattern matches nothing. Nil config or an
// empty list allows nothing (fail closed).
func (pc *PlansConfig) FreeInferenceAllowed(provider, model string) bool {
	if pc == nil {
		return false
	}
	provider = strings.ToLower(strings.TrimSpace(provider))
	model = strings.ToLower(strings.TrimSpace(model))
	if provider == "" || model == "" {
		return false
	}
	subject := provider + "/" + model
	for _, pattern := range pc.FreeInferenceAllowlist {
		if ok, err := path.Match(strings.ToLower(strings.TrimSpace(pattern)), subject); err == nil && ok {
			return true
		}
	}
	return false
}

// MaxInflightPlatformRequests returns the per-organization, per-replica
// in-flight platform-key attempt cap, or 0 when unset (no cap).
func (pc *PlansConfig) MaxInflightPlatformRequests() int {
	if pc == nil || pc.Guardrails == nil || pc.Guardrails.MaxInflightPlatformRequests < 0 {
		return 0
	}
	return pc.Guardrails.MaxInflightPlatformRequests
}

// GetUsageLimit returns a named usage limit and whether the plan defined it.
func (limits *PlanLimits) GetUsageLimit(limitType string) (int64, bool) {
	if limits == nil {
		return 0, false
	}
	value, ok := limits.UsageLimits[limitType]
	return value, ok
}

// ToProtoFeatures converts plan features to license protobuf feature flags.
func (p *Plan) ToProtoFeatures() []*licv1.FeatureFlag {
	features := make([]*licv1.FeatureFlag, 0, len(p.Features))
	for _, feature := range p.Features {
		features = append(features, &licv1.FeatureFlag{
			Name:    feature.Name,
			Enabled: feature.Enabled,
		})
	}
	return features
}

// ToProtoUsageLimits converts catalog limits without dropping their identity.
// STORAGE is the legacy wire name for the catalog's object STORAGE_BYTES.
// Cloud usage allowances (UsageLimit.IsAllowance) are not license limits and
// are left out.
func (p *Plan) ToProtoUsageLimits() ([]*licv1.UsageLimits, error) {
	limits := make([]*licv1.UsageLimits, 0, len(p.UsageLimits))
	seen := make(map[licv1.UsageLimitsType]bool, len(p.UsageLimits))
	for _, limit := range p.UsageLimits {
		if limit.IsAllowance() {
			// A Cloud wallet allowance, not a license limit: self-hosted
			// gateways have no compute wallet to apply it to.
			continue
		}
		name := limit.Type
		if name == "STORAGE_BYTES" {
			name = "STORAGE"
		}
		value, ok := licv1.UsageLimitsType_value["USAGE_LIMITS_TYPE_"+name]
		if !ok || value == 0 {
			return nil, fmt.Errorf("plan %q: unsupported usage limit %q", p.Tier, limit.Type)
		}
		kind := licv1.UsageLimitsType(value)
		if seen[kind] {
			return nil, fmt.Errorf("plan %q: duplicate usage limit %q", p.Tier, limit.Type)
		}
		if limit.Value < -1 {
			return nil, fmt.Errorf("plan %q: usage limit %q must be -1 or nonnegative", p.Tier, limit.Type)
		}
		seen[kind] = true
		limits = append(limits, &licv1.UsageLimits{Type: kind, Value: limit.Value})
	}
	return limits, nil
}
