import { describe, expect, it } from 'vitest'
import { deltaBadge, deltaTone, formatDelta } from './delta'

describe('deltaBadge', () => {
  it('shows no percentage when the previous value is 0 or absent', () => {
    expect(deltaBadge(10, 0, true)).toEqual({ kind: 'new' })
    expect(deltaBadge(10, undefined, null)).toEqual({ kind: 'new' })
    expect(deltaBadge(10, null, false)).toEqual({ kind: 'new' })
    expect(deltaBadge(0, 0, true)).toBeNull()
    expect(deltaBadge(0, undefined, true)).toBeNull()
  })

  it('shows nothing when the current value is unknown', () => {
    expect(deltaBadge(null, 5, true)).toBeNull()
    expect(deltaBadge(undefined, 5, true)).toBeNull()
  })

  it('colours a rise as bad when lower is better (errors, latency, cost)', () => {
    expect(deltaBadge(120, 100, true)).toEqual({ kind: 'change', text: '+20.0%', tone: 'bad' })
    expect(deltaBadge(80, 100, true)).toEqual({ kind: 'change', text: '-20.0%', tone: 'good' })
  })

  it('colours a rise as good when higher is better', () => {
    expect(deltaBadge(120, 100, false)).toMatchObject({ tone: 'good' })
    expect(deltaBadge(80, 100, false)).toMatchObject({ tone: 'bad' })
  })

  it('is neutral for neutral metrics and for no change', () => {
    expect(deltaBadge(120, 100, null)).toMatchObject({ tone: 'neutral' })
    expect(deltaBadge(100, 100, true)).toEqual({ kind: 'change', text: '0%', tone: 'neutral' })
  })
})

describe('formatDelta / deltaTone', () => {
  it.each([
    [0.123, '+12.3%'],
    [-0.5, '-50.0%'],
    [1.5, '+150%'],
    [0.0001, '0%'],
  ])('%s -> %s', (d, out) => {
    expect(formatDelta(d)).toBe(out)
  })

  it('maps direction and preference to a tone', () => {
    expect(deltaTone(0.1, true)).toBe('bad')
    expect(deltaTone(-0.1, true)).toBe('good')
    expect(deltaTone(0.1, false)).toBe('good')
    expect(deltaTone(0.1, null)).toBe('neutral')
    expect(deltaTone(0, true)).toBe('neutral')
  })
})
