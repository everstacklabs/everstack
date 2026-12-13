// @vitest-environment jsdom
import { cleanup, render } from '@testing-library/react'
import { afterEach, expect, it } from 'vitest'
import { Status, statusTone, type StatusName } from './status'

afterEach(cleanup)

it('gives every state the one colour the product uses for it', () => {
  const tones = (names: StatusName[]) => [...new Set(names.map(statusTone))]
  expect(tones(['ready', 'live', 'succeeded', 'healthy'])).toEqual(['good'])
  expect(tones(['failed', 'error', 'unhealthy'])).toEqual(['bad'])
  expect(tones(['cancelled', 'skipped', 'stale', 'retired', 'pending'])).toEqual(['quiet'])
  expect(tones(['queued', 'building', 'starting', 'in_progress'])).toEqual(['busy'])
})

it('draws green, red, grey and a neutral spinner, as a word or a pill', () => {
  const html = (name: StatusName, pill = false) => render(<Status name={name} pill={pill} />).container.innerHTML
  expect(html('ready')).toContain('text-success')
  expect(html('failed')).toContain('text-danger')
  expect(html('retired')).toContain('text-brand-main-400')
  // In progress is neutral and animated, never amber.
  const building = html('building')
  expect(building).toContain('animate-spin')
  expect(building).toContain('text-brand-main-200')
  for (const name of ['ready', 'failed', 'retired', 'building'] as const) {
    expect(html(name)).not.toMatch(/warning|purple|secondary/)
    expect(html(name, true)).not.toMatch(/warning|purple|secondary/)
  }
  expect(html('failed', true)).toContain('bg-danger-surface')
})

it('says the state, or the better word a place has for it', () => {
  expect(render(<Status name="ready" />).container.textContent).toBe('Ready')
  expect(render(<Status name="building">Checking readiness</Status>).container.textContent).toBe('Checking readiness')
})
