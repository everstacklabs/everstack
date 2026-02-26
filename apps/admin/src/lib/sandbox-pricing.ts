
export interface SandboxPricingConfig {
  enabled: boolean
  currency: string
  cpuPerHourUsd: number
  memoryGbPerHourUsd: number
  diskGbPerHourUsd: number
  platformFeePerHourUsd: number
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
    tierMultipliers: parseTierMultipliers(
    ),
  }
}
