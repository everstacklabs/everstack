import { describe, expect, it } from 'vitest'
import { ONBOARDING_MAP_STORAGE_KEY, isOnboardingMapEnabled, parseFlag } from './flag'

const storage = (value: string | null) => ({ getItem: () => value })

describe('parseFlag', () => {
  it('reads the usual spellings and nothing else', () => {
    for (const on of ['1', 'true', 'on', 'yes', ' ON ', true]) expect(parseFlag(on)).toBe(true)
    for (const off of ['0', 'false', 'off', 'no', 'False', false]) expect(parseFlag(off)).toBe(false)
    for (const unset of ['', 'maybe', undefined, null, 2]) expect(parseFlag(unset)).toBeNull()
  })
})

describe('isOnboardingMapEnabled', () => {
  it('is on by default', () => {
    expect(isOnboardingMapEnabled(undefined, storage(null))).toBe(true)
    expect(isOnboardingMapEnabled('', null)).toBe(true)
  })

  it('can be turned off at build time', () => {
    expect(isOnboardingMapEnabled('false', storage(null))).toBe(false)
    expect(isOnboardingMapEnabled('0', null)).toBe(false)
  })

  it('lets one browser override the build either way', () => {
    expect(isOnboardingMapEnabled('true', storage('off'))).toBe(false)
    expect(isOnboardingMapEnabled('false', storage('on'))).toBe(true)
    expect(isOnboardingMapEnabled('false', storage('nonsense'))).toBe(false)
  })

  it('reads the override under the documented key', () => {
    const seen: string[] = []
    isOnboardingMapEnabled(undefined, {
      getItem: (k) => {
        seen.push(k)
        return null
      },
    })
    expect(seen).toEqual([ONBOARDING_MAP_STORAGE_KEY])
    expect(ONBOARDING_MAP_STORAGE_KEY).toBe('evs:flag:onboarding_map')
  })

  it('stays on when storage throws', () => {
    const broken = {
      getItem: () => {
        throw new Error('blocked')
      },
    }
    expect(isOnboardingMapEnabled(undefined, broken)).toBe(true)
    expect(isOnboardingMapEnabled('off', broken)).toBe(false)
  })
})
