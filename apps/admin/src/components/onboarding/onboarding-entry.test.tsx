// @vitest-environment jsdom

import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ONBOARDING_MAP_STORAGE_KEY } from '@/lib/onboarding-map/flag'
import { OnboardingEntry } from './onboarding-entry'

vi.mock('./launch-center', () => ({
  LaunchCenter: () => <div data-testid="launch-center" />,
}))
vi.mock('./map/onboarding-map', () => ({
  default: () => <div data-testid="onboarding-map" />,
}))

// A plain in-memory localStorage, so the test does not lean on the runner's.
const store = new Map<string, string>()
beforeEach(() => {
  store.clear()
  vi.stubGlobal('localStorage', {
    getItem: (k: string) => store.get(k) ?? null,
    setItem: (k: string, v: string) => void store.set(k, v),
  })
})

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

describe('OnboardingEntry', () => {
  it('shows the map by default', async () => {
    render(<OnboardingEntry />)
    expect(await screen.findByTestId('onboarding-map')).toBeTruthy()
    expect(screen.queryByTestId('launch-center')).toBeNull()
  })

  it('falls back to the launch center when the flag is off', () => {
    store.set(ONBOARDING_MAP_STORAGE_KEY, 'off')
    render(<OnboardingEntry />)
    expect(screen.getByTestId('launch-center')).toBeTruthy()
    expect(screen.queryByTestId('onboarding-map')).toBeNull()
  })
})
