import { describe, expect, it } from 'vitest'
import { durationLabel, intervalConsequence, intervalOptions } from './lifecycle-presets'

describe('intervalOptions', () => {
  it('maps each preset to the minutes the API takes', () => {
    const stop = intervalOptions('stop', 15)
    expect(stop.find((o) => o.label === 'After 15 min idle')?.minutes).toBe(15)
    expect(stop.find((o) => o.label === 'Never')?.minutes).toBe(0)
    const del = intervalOptions('delete', -1)
    expect(del.find((o) => o.label === 'Never')?.minutes).toBe(-1)
    expect(del.find((o) => o.label === 'As soon as it stops')?.minutes).toBe(0)
    expect(intervalOptions('archive', 0).find((o) => o.label === 'Never')?.minutes).toBe(0)
  })

  it('keeps a saved value that is not a preset as a custom choice', () => {
    const stop = intervalOptions('stop', 45)
    expect(stop.at(-1)).toEqual({ minutes: 45, label: 'Custom: after 45 min idle' })
    expect(intervalOptions('delete', 2 * 1440).at(-1)).toEqual({ minutes: 2880, label: 'Custom: 2 days after it stops' })
    expect(intervalOptions('archive', 90).at(-1)).toEqual({ minutes: 90, label: 'Custom: 90 min after it stops' })
  })

  it('adds no custom choice for presets or an unset value', () => {
    expect(intervalOptions('stop', 60).some((o) => o.label.startsWith('Custom'))).toBe(false)
    expect(intervalOptions('stop', undefined).some((o) => o.label.startsWith('Custom'))).toBe(false)
  })

  it('has unique minutes per kind so a select value maps back to one preset', () => {
    for (const kind of ['stop', 'archive', 'delete'] as const) {
      const minutes = intervalOptions(kind, undefined).map((o) => o.minutes)
      expect(new Set(minutes).size).toBe(minutes.length)
    }
  })
})

describe('durationLabel', () => {
  it('uses the largest whole unit', () => {
    expect(durationLabel(5)).toBe('5 min')
    expect(durationLabel(90)).toBe('90 min')
    expect(durationLabel(60)).toBe('1 hour')
    expect(durationLabel(240)).toBe('4 hours')
    expect(durationLabel(1440)).toBe('1 day')
    expect(durationLabel(10080)).toBe('7 days')
  })
})

describe('intervalConsequence', () => {
  it('says what never means for each kind', () => {
    expect(intervalConsequence('stop', 0)).toMatch(/keeps running/)
    expect(intervalConsequence('archive', 0)).toMatch(/ready to start/)
    expect(intervalConsequence('delete', -1)).toBe('It stays until you delete it.')
    expect(intervalConsequence('delete', 0)).toMatch(/as soon as it stops/)
  })
})
