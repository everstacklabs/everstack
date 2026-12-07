// The console map (docs/design/onboarding-map.md) ships behind the
// `onboarding_map` flag, default on. With it off, Home falls back to the
// launch center exactly as before.
//
// Two switches, checked in this order:
//   1. A per-browser override in localStorage (`evs:flag:onboarding_map`),
//      for support and for checking the fallback on a live build.
//   2. The build-time constant VITE_ONBOARDING_MAP.
// Anything that is not a clear yes or no falls through to the next switch.

export const ONBOARDING_MAP_FLAG = 'onboarding_map'
export const ONBOARDING_MAP_STORAGE_KEY = `evs:flag:${ONBOARDING_MAP_FLAG}`

const YES = ['1', 'true', 'yes', 'on']
const NO = ['0', 'false', 'no', 'off']

export function parseFlag(value: unknown): boolean | null {
  if (typeof value === 'boolean') return value
  if (typeof value !== 'string') return null
  const v = value.trim().toLowerCase()
  if (YES.includes(v)) return true
  if (NO.includes(v)) return false
  return null
}

type FlagStorage = Pick<Storage, 'getItem'>

function browserStorage(): FlagStorage | null {
  try {
    return typeof window === 'undefined' ? null : window.localStorage
  } catch {
    return null
  }
}

function readOverride(storage: FlagStorage | null): boolean | null {
  if (!storage) return null
  try {
    return parseFlag(storage.getItem(ONBOARDING_MAP_STORAGE_KEY))
  } catch {
    // Storage can throw (private mode, blocked cookies): no override then.
    return null
  }
}

export function isOnboardingMapEnabled(
  buildValue: unknown = import.meta.env?.VITE_ONBOARDING_MAP,
  storage: FlagStorage | null = browserStorage(),
): boolean {
  return readOverride(storage) ?? parseFlag(buildValue) ?? true
}
