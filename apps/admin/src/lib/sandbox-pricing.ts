import plansConfig from '../../../../pkg/plans/plans.json'

export interface SandboxPricingConfig {
  enabled: boolean
  currency: string
  cpuPerHourUsd: number
  memoryGbPerHourUsd: number
  diskGbPerHourUsd: number
  platformFeePerHourUsd: number
  /** GiB of root disk included in the fixed-size compute rate. */
  includedDiskGib: number
  /** GiB above which the marginal storage rate rises. */
  diskTier2ThresholdGib: number
  /** Multiplier applied to the storage rate beyond the tier-2 threshold. */
  diskTier2Multiplier: number
  tierMultipliers: Record<string, number>
}

export interface SandboxMachineProfile {
  id: string
  label: string
  cpu: number
  memoryMb: number
  diskMb: number
}

const rawPlansPricing = plansConfig.sandbox_compute_pricing
const DEFAULT_TIER_MULTIPLIERS = rawPlansPricing.tier_multipliers

function asRecord(value: unknown): Record<string, unknown> | undefined {
  return value && typeof value === 'object' && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : undefined
}

// mergeSandboxPricing in the gateway checks snake_case first and skips
// invalid values before trying the UI alias.
function toNumber(config: unknown, alias: unknown, fallback: number): number {
  for (const value of [config, alias]) {
    if (typeof value === 'number' && Number.isFinite(value)) return value
  }
  return fallback
}

function toBoolean(value: unknown, fallback: boolean): boolean {
  if (typeof value === 'boolean') return value
  return fallback
}

function parseTierMultipliers(value: unknown): Record<string, number> {
  const raw = asRecord(value)
  if (!raw) return DEFAULT_TIER_MULTIPLIERS

  const parsed: Record<string, number> = { ...DEFAULT_TIER_MULTIPLIERS }
  for (const [tier, multiplier] of Object.entries(raw)) {
    if (typeof multiplier === 'number' && Number.isFinite(multiplier)) {
      parsed[tier] = multiplier
    }
  }
  return parsed
}

function formatProfileLabel(profile: SandboxMachineProfile): string {
  const memory =
    profile.memoryMb < 1024
      ? `${profile.memoryMb} MB`
      : `${profile.memoryMb / 1024} GiB`
  return `${profile.label} (${profile.cpu} vCPU, ${memory}, ${profile.diskMb / 1024} GiB)`
}

/** The managed machine catalog, sourced from the same plan config as pricing. */
export const SANDBOX_MACHINE_PROFILES = rawPlansPricing.sizes
  .map((size) => ({
    id: size.id,
    label: size.label,
    cpu: size.vcpu,
    memoryMb: size.memory_gib * 1024,
    diskMb: size.disk_gib * 1024,
  }))
  .map((profile) => ({
    ...profile,
    label: formatProfileLabel(profile),
  }))

const rawPlans = (
  plansConfig as unknown as {
    plans?: Record<
      string,
      {
        usage_limits?: Array<{ type?: string; value?: number }>
      }
    >
  }
).plans

/**
 * Returns the fixed machine sizes permitted by a platform tier. A negative
 * SANDBOX_MEMORY_MB limit means unlimited. Unknown tiers fail safely to the
 * Free limit in the UI; the runtime independently enforces the same policy.
 */
export function sandboxMachineProfilesForTier(
  tier: string,
): SandboxMachineProfile[] {
  const normalizedTier = tier.trim().toLowerCase()
  const plan = rawPlans?.[normalizedTier] ?? rawPlans?.free
  const memoryLimit = plan?.usage_limits?.find(
    (limit) => limit.type === 'SANDBOX_MEMORY_MB',
  )?.value

  if (memoryLimit === -1) return SANDBOX_MACHINE_PROFILES
  const effectiveLimit =
    typeof memoryLimit === 'number' && memoryLimit > 0 ? memoryLimit : 512
  return SANDBOX_MACHINE_PROFILES.filter(
    (profile) => profile.memoryMb <= effectiveLimit,
  )
}

const DEFAULT_SANDBOX_PRICING: SandboxPricingConfig = {
  enabled: true,
  currency: rawPlansPricing.currency,
  cpuPerHourUsd: rawPlansPricing.cpu_per_vcpu_hour,
  memoryGbPerHourUsd: rawPlansPricing.memory_per_gib_hour,
  diskGbPerHourUsd: rawPlansPricing.disk_per_gib_hour,
  platformFeePerHourUsd: rawPlansPricing.platform_per_sandbox_hour,
  includedDiskGib: rawPlansPricing.included_disk_gib,
  diskTier2ThresholdGib: rawPlansPricing.disk_tier2_threshold_gib,
  diskTier2Multiplier: rawPlansPricing.disk_tier2_multiplier,
  tierMultipliers: DEFAULT_TIER_MULTIPLIERS,
}

/** Match tieredDiskCostUSD, which charges the higher rate only on the
 * portion of root disk above the second threshold. */
export function sandboxDiskBands(
  diskGib: number,
  pricing: SandboxPricingConfig,
) {
  const included = Math.max(0, pricing.includedDiskGib)
  const rate = pricing.diskGbPerHourUsd
  if (!Number.isFinite(diskGib) || diskGib <= included || rate <= 0) return []

  const threshold = pricing.diskTier2ThresholdGib
  const mult = pricing.diskTier2Multiplier
  const premium =
    threshold > included && mult > 0 ? Math.max(0, diskGib - threshold) : 0
  const bands = [{ gib: diskGib - included - premium, rate }]
  if (premium > 0) bands.push({ gib: premium, rate: rate * mult })
  return bands
}

export function estimateDiskHourlyUsd(
  diskGib: number,
  pricing: SandboxPricingConfig,
): number {
  return sandboxDiskBands(diskGib, pricing).reduce(
    (sum, band) => sum + band.rate * band.gib,
    0,
  )
}

/** Estimated hourly cost before applying any Cloud allowances. */
export function estimateSandboxHourlyUsd(
  shape: Pick<SandboxMachineProfile, 'cpu' | 'memoryMb' | 'diskMb'>,
  pricing: SandboxPricingConfig,
  tier: string,
): number {
  if (!pricing.enabled) return 0
  const raw =
    shape.cpu * pricing.cpuPerHourUsd +
    (shape.memoryMb / 1024) * pricing.memoryGbPerHourUsd +
    estimateDiskHourlyUsd(shape.diskMb / 1024, pricing) +
    pricing.platformFeePerHourUsd
  const multiplier = pricing.tierMultipliers[tier] ?? 1
  return raw * (Number.isFinite(multiplier) && multiplier > 0 ? multiplier : 1)
}

export function resolveSandboxPricing(
  featuresConfig: unknown,
): SandboxPricingConfig {
  const root = asRecord(featuresConfig)
  const sandbox = asRecord(root?.sandbox)
  const pricing = asRecord(sandbox?.pricing)

  if (!pricing) {
    return DEFAULT_SANDBOX_PRICING
  }

  const currency =
    typeof pricing.currency === 'string' && pricing.currency !== ''
      ? pricing.currency
      : DEFAULT_SANDBOX_PRICING.currency

  return {
    enabled: toBoolean(pricing.enabled, DEFAULT_SANDBOX_PRICING.enabled),
    currency,
    cpuPerHourUsd: toNumber(
      pricing.cpu_per_hour_usd,
      pricing.cpuPerHourUsd,
      DEFAULT_SANDBOX_PRICING.cpuPerHourUsd,
    ),
    memoryGbPerHourUsd: toNumber(
      pricing.memory_gb_per_hour_usd,
      pricing.memoryGbPerHourUsd,
      DEFAULT_SANDBOX_PRICING.memoryGbPerHourUsd,
    ),
    diskGbPerHourUsd: toNumber(
      pricing.disk_gb_per_hour_usd,
      pricing.diskGbPerHourUsd,
      DEFAULT_SANDBOX_PRICING.diskGbPerHourUsd,
    ),
    platformFeePerHourUsd: toNumber(
      pricing.platform_fee_per_hour_usd,
      pricing.platformFeePerHourUsd,
      DEFAULT_SANDBOX_PRICING.platformFeePerHourUsd,
    ),
    includedDiskGib: toNumber(
      pricing.included_disk_gib,
      pricing.includedDiskGib,
      DEFAULT_SANDBOX_PRICING.includedDiskGib,
    ),
    diskTier2ThresholdGib: toNumber(
      pricing.disk_tier2_threshold_gib,
      pricing.diskTier2ThresholdGib,
      DEFAULT_SANDBOX_PRICING.diskTier2ThresholdGib,
    ),
    diskTier2Multiplier: toNumber(
      pricing.disk_tier2_multiplier,
      pricing.diskTier2Multiplier,
      DEFAULT_SANDBOX_PRICING.diskTier2Multiplier,
    ),
    tierMultipliers: parseTierMultipliers(
      asRecord(pricing.tier_multipliers) ?? pricing.tierMultipliers,
    ),
  }
}
