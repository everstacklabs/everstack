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



function formatProfileLabel(profile: SandboxMachineProfile): string {
  const memory =
    profile.memoryMb < 1024
      ? `${profile.memoryMb} MB`
      : `${profile.memoryMb / 1024} GiB`
  return `${profile.label} (${profile.cpu} vCPU, ${memory}, ${profile.diskMb / 1024} GiB)`
}


/** The managed machine catalog, sourced from the same plan config as pricing. */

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
