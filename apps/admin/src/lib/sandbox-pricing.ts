
export interface SandboxPricingConfig {
  enabled: boolean
  currency: string
  cpuPerHourUsd: number
  memoryGbPerHourUsd: number
  diskGbPerHourUsd: number
  platformFeePerHourUsd: number
  includedDiskGib: number
  /** GiB above which the marginal storage rate rises. */
  diskTier2ThresholdGib: number
  /** Multiplier applied to the storage rate beyond the tier-2 threshold. */
  diskTier2Multiplier: number
  tierMultipliers: Record<string, number>
}


function asRecord(value: unknown): Record<string, unknown> | undefined {
  return value && typeof value === 'object' && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : undefined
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


const DEFAULT_SANDBOX_PRICING: SandboxPricingConfig = {
  enabled: true,
  tierMultipliers: DEFAULT_TIER_MULTIPLIERS,
}

export function estimateDiskHourlyUsd(
  diskGib: number,
  pricing: SandboxPricingConfig,
): number {
  const included = Math.max(0, pricing.includedDiskGib)

  const threshold = pricing.diskTier2ThresholdGib
  const mult = pricing.diskTier2Multiplier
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


  return {
    enabled: toBoolean(pricing.enabled, DEFAULT_SANDBOX_PRICING.enabled),
    currency,
    cpuPerHourUsd: toNumber(
      DEFAULT_SANDBOX_PRICING.cpuPerHourUsd,
    ),
    memoryGbPerHourUsd: toNumber(
      DEFAULT_SANDBOX_PRICING.memoryGbPerHourUsd,
    ),
    diskGbPerHourUsd: toNumber(
      DEFAULT_SANDBOX_PRICING.diskGbPerHourUsd,
    ),
    platformFeePerHourUsd: toNumber(
      DEFAULT_SANDBOX_PRICING.platformFeePerHourUsd,
    ),
    includedDiskGib: toNumber(
      DEFAULT_SANDBOX_PRICING.includedDiskGib,
    ),
    diskTier2ThresholdGib: toNumber(
      DEFAULT_SANDBOX_PRICING.diskTier2ThresholdGib,
    ),
    diskTier2Multiplier: toNumber(
      DEFAULT_SANDBOX_PRICING.diskTier2Multiplier,
    ),
    tierMultipliers: parseTierMultipliers(
    ),
  }
}
