import { describe, expect, it, vi } from 'vitest'

vi.mock('./posthog', () => ({ captureEvent: vi.fn() }))

import {
  createFirstResponseReporter,
  reportOwnKeyAdded,
  reportPlaygroundOpened,
} from './onboarding-events'

describe('onboarding events', () => {
  it('reports the playground opening from Cloud onboarding', () => {
    const capture = vi.fn()
    reportPlaygroundOpened(capture)
    expect(capture).toHaveBeenCalledWith('playground_opened', {
      from: 'cloud_onboarding',
    })
  })

  it('reports the first free-request reply once', () => {
    const capture = vi.fn()
    const report = createFirstResponseReporter(capture)
    expect(report(true)).toBe(true)
    expect(report(true)).toBe(false)
    expect(capture).toHaveBeenCalledTimes(1)
    expect(capture).toHaveBeenCalledWith('trial_first_response', {})
  })

  it('reports the first reply on the own key separately from free requests', () => {
    const capture = vi.fn()
    const report = createFirstResponseReporter(capture)
    report(true)
    expect(report(false)).toBe(true)
    expect(report(false)).toBe(false)
    expect(capture.mock.calls.map((c) => c[0])).toEqual([
      'trial_first_response',
      'first_own_key_response',
    ])
  })

  it('names only the provider when a key is added', () => {
    const capture = vi.fn()
    reportOwnKeyAdded('anthropic', capture)
    expect(capture).toHaveBeenCalledWith('own_key_added', {
      provider: 'anthropic',
    })
  })

  it('never throws when capture does', () => {
    const capture = vi.fn(() => {
      throw new Error('blocked')
    })
    expect(() => reportPlaygroundOpened(capture)).not.toThrow()
    expect(() => reportOwnKeyAdded('openai', capture)).not.toThrow()
    expect(createFirstResponseReporter(capture)(true)).toBe(true)
  })
})
