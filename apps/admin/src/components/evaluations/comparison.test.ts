import { describe, it, expect } from 'vitest'
import { create } from '@everstack/client'
import {
  ComparisonRowSchema,
  ComparisonScorerResultSchema,
  EvalRunSchema,
} from '@everstack/proto/everstack/datasets/v1/datasets_pb'
import {
  allComparisonRows,
  answerView,
  comparisonRunIds,
  compareInputs,
  deltaText,
  measureSummary,
  pairNames,
  primaryMeasure,
  relativeChange,
} from './comparison'

describe('paired comparison', () => {
  it('keeps the visible pair and chosen sort direction when sharing a comparison', () => {
    const ids = ['baseline', 'a', 'b', 'c']
    const active = comparisonRunIds(ids, 'baseline', 'c')
    expect(active).toBe('baseline,c,a,b')
    expect(comparisonRunIds(active.split(','), 'c', 'baseline')).toBe(
      'c,baseline,a,b',
    )
    const measure = create(ComparisonScorerResultSchema, {
      worse: 3,
      better: 2,
    })
    expect(answerView(measure)).toEqual({ change: 'worse', sort: 'drop' })
    expect(answerView(measure, { change: 'better' })).toEqual({
      change: 'better',
      sort: 'gain',
    })
    expect(answerView(measure, { change: 'better', sort: 'row' })).toEqual({
      change: 'better',
      sort: 'row',
    })
    expect(answerView(undefined)).toEqual({ change: 'all', sort: 'row' })
  })

  it('explains a regression first, supports an explicit focus and avoids unsupported confidence claims', () => {
    const small = create(ComparisonScorerResultSchema, {
      name: 'Accuracy',
      scorerId: 'A',
      n: 4,
      verdict: 'insufficient',
      worse: 3,
    })
    const drop = create(ComparisonScorerResultSchema, {
      name: 'Tone',
      scorerId: 'B',
      n: 8,
      verdict: 'regression',
      worse: 2,
      baselineMean: 1,
      candidateMean: 0.75,
      meanDiff: -0.25,
      ciLow: -0.5,
      ciHigh: -0.1,
      isBoolean: true,
    })
    expect(primaryMeasure([small, drop])).toBe(drop)
    expect(primaryMeasure([small, drop], 'A')).toBe(small)
    expect(measureSummary(small)).toContain('At least five')
    expect(measureSummary(drop)).toContain('100% to 75%')
    expect(measureSummary({ ...drop, ciHigh: 0.1 })).toContain('includes zero')
    expect(deltaText(-0.25, true)).toBe('−25 pt')
    expect(deltaText(-28 / 36, true)).toBe('−77.8 pt')
    expect(relativeChange(0, 1, 'faster', 'slower')).toBe('No starting value')
  })
  it('compares captured messages and inference settings without treating run metadata or key order as a setting', () => {
    const before = create(EvalRunSchema, {
      runNumber: 1,
      name: 'Support',
      evaluationId: 'eval',
      evalTargetId: 'model',
      scorerConfigIds: ['X', 'Y'],
      evalConfig: {
        prompt_id: 'id',
        prompt_version: 1,
        prompt_messages: [{ role: 'user', content: 'A' }],
        params: { top_p: 0.7, temperature: 0 },
      },
    })
    const after = create(EvalRunSchema, {
      runNumber: 2,
      name: 'Support',
      evaluationId: 'eval',
      evalTargetId: 'model',
      scorerConfigIds: ['Y', 'X'],
      evalConfig: {
        prompt_id: 'id',
        prompt_version: 2,
        prompt_messages: [{ role: 'user', content: 'B' }],
        params: { temperature: 0, top_p: 0.7 },
        playground: { subset: 'worse' },
      },
    })
    expect(compareInputs(before, after)).toMatchObject({
      settings: false,
      scorers: false,
      model: false,
      prompt: true,
      versions: 'v1 to v2',
    })
    expect(pairNames(before, after)).toEqual(['Run 1', 'Run 2'])
    expect(
      compareInputs(before, {
        ...after,
        evalTargetId: 'other',
        datasetVersionId: 'v2',
        evalConfig: { temperature: 0.3 },
      }),
    ).toMatchObject({ model: true, dataset: true, settings: true })
  })
  it('requires a complete non-overlapping export across pages', async () => {
    const pair = (candidateItemId: string) =>
      create(ComparisonRowSchema, { candidateItemId })
    const full = await allComparisonRows('cmp', async (i) => ({
      total: 2,
      rows: [pair(String(i))],
    }))
    expect(full.map((p) => p.candidateItemId)).toEqual(['0', '1'])
    await expect(
      allComparisonRows('cmp', async () => ({
        total: 2,
        rows: [pair('repeated')],
      })),
    ).rejects.toThrow('changed')
    await expect(
      allComparisonRows('cmp', async () => ({ total: 2, rows: [] })),
    ).rejects.toThrow('all comparison rows')
    await expect(
      allComparisonRows('cmp', async (i) => ({
        total: 2 + i,
        rows: [pair(String(i))],
      })),
    ).rejects.toThrow('changed')
  })
})
