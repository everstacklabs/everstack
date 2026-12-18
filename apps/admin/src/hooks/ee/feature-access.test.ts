import { describe, expect, it } from 'vitest'
import { FeatureKey } from '@/config/features'
import { featureBlocked } from './feature-access'

describe('Evaluation plan gates', () => {
  it.each([FeatureKey.EVALUATIONS, FeatureKey.PROMPT_MANAGEMENT])(
    'requires the gateway grant for %s in each non-development edition',
    (key) => {
      for (const ce of [true, false]) {
        expect(featureBlocked(key, false, ce, false)).toBe(true)
        expect(featureBlocked(key, true, ce, false)).toBe(false)
      }
      expect(featureBlocked(key, false, false, true)).toBe(false)
    },
  )
  it('preserves existing restrictions outside Evaluations', () => {
    expect(featureBlocked(FeatureKey.VOICE, true, true, false)).toBe(true)
    expect(featureBlocked(FeatureKey.VOICE, true, false, false)).toBe(false)
    expect(featureBlocked(FeatureKey.VOICE, false, false, false)).toBe(true)
  })
})
