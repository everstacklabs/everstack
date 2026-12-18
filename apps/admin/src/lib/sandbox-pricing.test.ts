import { describe, expect, it } from 'vitest'
import {
  SANDBOX_MACHINE_PROFILES,
  estimateSandboxHourlyUsd,
  resolveSandboxPricing,
  sandboxMachineProfilesForTier,
} from './sandbox-pricing'

describe('sandbox runtime pricing', () => {
  const shape = { cpu: 1, memoryMb: 1024, diskMb: 100 * 1024 }

  it('mirrors the gateway overlay and prices the marginal disk bands', () => {
    const card = resolveSandboxPricing({
      sandbox: {
        pricing: {
          currency: '',
          cpuPerHourUsd: 25,
          cpu_per_hour_usd: 1,
          memoryGbPerHourUsd: 2,
          memory_gb_per_hour_usd: 'invalid',
          platformFeePerHourUsd: 0.5,
          disk_gb_per_hour_usd: 0.1,
          tierMultipliers: { basic: 0.1 },
          tier_multipliers: { basic: 0.5 },
        },
      },
    })
    expect(card.currency).toBe('USD')
    const gross = 1 + 2 + 0.5 + (30 + 50 * 1.25) * 0.1
    expect(estimateSandboxHourlyUsd(shape, card, 'basic')).toBeCloseTo(
      gross * 0.5,
      10,
    )
    expect(estimateSandboxHourlyUsd(shape, card, 'pro')).toBeCloseTo(
      gross * 0.93,
      10,
    )
    expect(
      estimateSandboxHourlyUsd(shape, { ...card, enabled: false }, 'pro'),
    ).toBe(0)
  })
})

describe('managed sandbox machine profiles', () => {
  it('uses the five fixed priced sizes with a 20 GiB root disk', () => {
    expect(
      SANDBOX_MACHINE_PROFILES.map(({ id, cpu, memoryMb, diskMb }) => ({
        id,
        cpu,
        memoryMb,
        diskMb,
      })),
    ).toEqual([
      { id: 'nano', cpu: 0.5, memoryMb: 512, diskMb: 20480 },
      { id: 'small', cpu: 1, memoryMb: 1024, diskMb: 20480 },
      { id: 'medium', cpu: 2, memoryMb: 2048, diskMb: 20480 },
      { id: 'large', cpu: 4, memoryMb: 4096, diskMb: 20480 },
      { id: 'xlarge', cpu: 8, memoryMb: 8192, diskMb: 20480 },
    ])
  })

  it('limits sizes by plan without treating Free as free compute', () => {
    expect(
      sandboxMachineProfilesForTier('free').map((size) => size.id),
    ).toEqual(['nano'])
    expect(
      sandboxMachineProfilesForTier('basic').map((size) => size.id),
    ).toEqual(['nano', 'small'])
    expect(sandboxMachineProfilesForTier('pro').map((size) => size.id)).toEqual(
      ['nano', 'small', 'medium', 'large'],
    )
    expect(
      sandboxMachineProfilesForTier('enterprise').map((size) => size.id),
    ).toEqual(['nano', 'small', 'medium', 'large', 'xlarge'])
  })
})
