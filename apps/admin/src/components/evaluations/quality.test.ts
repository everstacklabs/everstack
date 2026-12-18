import { describe, expect, it } from 'vitest'
import { create } from '@everstack/client'
import {
  DatasetMeasureSchema,
  EvalRunSchema,
  ReviewMeasureSchema,
  SamplingEvalRuleSchema,
  ScoreConfigSchema,
  TrafficMeasureSchema,
} from '@everstack/proto/everstack/datasets/v1/datasets_pb'
import {
  qualityComparison,
  buildQualityRows,
  datasetIssue,
  trafficSummary,
} from './quality'
import { gradeEntry, gradeLabel, labelsFor, shortcuts } from './review'
import { liveOutcome, readFilters, toFilter, trafficScorer } from './traffic'
import { runOutcome, runScores, runSummary } from './outcomes'

const scorer = (id: string) =>
  create(ScoreConfigSchema, {
    id,
    name: id,
    scorerType: 'builtin',
    outputType: 'boolean',
    dataType: 'BUILTIN_JSON_VALIDITY',
  })
const measure = (scorerId: string) =>
  create(DatasetMeasureSchema, {
    scorerId,
    status: 'completed',
    total: 10,
    scored: 10,
    mean: 0.95,
  })
const traffic = create(TrafficMeasureSchema, {
  scorerId: 'B',
  ruleId: 'first',
  days: [
    { scored: 1, numericCount: 1, mean: 0, flagged: 1 },
    { scored: 11, numericCount: 9, mean: 1, flagged: 0 },
  ],
})

describe('Quality overview', () => {
  it('opens the captured run pair with the selected scorer, never a self-comparison', () => {
    const current = {
      ...measure('faith'),
      runId: 'candidate',
      baselineRunId: 'original',
    }
    expect(qualityComparison(current)).toEqual({
      runs: 'original,candidate',
      measure: 'faith',
    })
    expect(qualityComparison({ ...current, status: 'running' })).toBeUndefined()
    expect(qualityComparison({ ...current, isBaseline: true })).toBeUndefined()
    expect(
      qualityComparison({ ...current, baselineRunId: 'candidate' }),
    ).toBeUndefined()
    expect(qualityComparison({ ...current, baselineRunId: '' })).toBeUndefined()
  })
  it('weights numeric traffic by observations, keeping counts and missing values distinct', () => {
    expect(trafficSummary(traffic)).toEqual({ mean: 0.9, scored: 12, flags: 1 })
    expect(
      trafficSummary(create(TrafficMeasureSchema, { days: [{ scored: 5 }] })),
    ).toEqual({ mean: undefined, scored: 5, flags: 0 })
  })
  it('orders broken runs, live flags and waiting reviews by priority without combining overlapping sampling rules', () => {
    const scorers = ['A', 'B', 'C', 'D', 'E'].map(scorer)
    scorers[4].isArchived = true
    const rows = buildQualityRows({
      scorers,
      datasets: [
        measure('A'),
        measure('C'),
        { ...measure('C'), status: 'failed' },
      ],
      traffic: [traffic, { ...traffic, ruleId: 'second' }],
      reviews: [create(ReviewMeasureSchema, { scorerId: 'D', waiting: 4 })],
    })
    expect(rows.map((r) => [r.scorer.id, r.priority])).toEqual([
      ['C', 3],
      ['B', 2],
      ['D', 1],
      ['A', 0],
    ])
    expect(rows[0].datasets[0].status).toBe('failed')
    expect(rows[1].live.map((l) => l.flags)).toEqual([1, 1])
  })
  it('keeps unused selected measures visible and highlights live failures only when enabled', () => {
    const rule = create(SamplingEvalRuleSchema, {
      id: 'r',
      scorerConfigIds: ['A'],
      enabled: true,
      lastRunError: 'provider unavailable',
    })
    const config = {
      scorers: ['A', 'B', 'C'].map(scorer),
      evaluationId: 'eval',
      selectedScorers: ['C'],
    }
    expect(
      buildQualityRows({ ...config, rules: [rule] }).map((row) => [
        row.scorer.name,
        row.priority,
      ]),
    ).toEqual([
      ['A', 3],
      ['C', 0],
    ])
    expect(
      buildQualityRows({
        ...config,
        rules: [{ ...rule, enabled: false }],
      }).every((r) => r.priority === 0),
    ).toBe(true)
    expect(liveOutcome({ ...rule, enabled: false })).toMatchObject({
      label: 'Paused',
      attention: false,
    })
  })
  it('reports insufficient coverage separately from a measured failure', () => {
    const result = { ...measure('m'), minimum: 0.5, mean: 0 }
    expect(datasetIssue(result)).toBe('minimum')
    expect(datasetIssue({ ...result, scored: 9 })).toBe('incomplete')
    expect(datasetIssue({ ...measure('m'), scored: 9 })).toBe('incomplete')
    expect(
      datasetIssue({ ...measure('labels'), mean: undefined }),
    ).toBeUndefined()
    expect(datasetIssue({ ...result, minimum: 0 })).toBeUndefined()
    expect(datasetIssue({ ...result, minimum: 0, verdict: 'regression' })).toBe(
      'regression',
    )
    expect(datasetIssue({ ...result, status: 'running' })).toBeUndefined()
  })
  it('round trips scope filters and excludes checks dependent on references', () => {
    const filters = {
      model: 'test',
      tags: ['chat', 'beta'],
      metadata: ['tier=one', 'market=eu'],
    }
    expect(toFilter(readFilters(filters))).toEqual(filters)
    expect(trafficScorer(scorer('a'))).toBe(true)
    expect(
      trafficScorer({ ...scorer('a'), dataType: 'BUILTIN_EXACT_MATCH' }),
    ).toBe(false)
    expect(trafficScorer({ ...scorer('a'), scorerType: 'manual' })).toBe(false)
  })
})

describe('Grading and saved outcomes', () => {
  it('submits false and zero, rejects blanks and out of range scores', () => {
    const yesNo = scorer('boolean')
    const scale = {
      ...scorer('scale'),
      outputType: 'numeric',
      minValue: 0,
      maxValue: 5,
    }
    expect(gradeEntry(yesNo, { value: false, reason: '  incorrect ' })).toEqual(
      { scoreConfigId: 'boolean', value: false, reason: 'incorrect' },
    )
    expect(gradeLabel(false)).toBe('No')
    expect(gradeEntry(yesNo, { value: 'false' })).toBeUndefined()
    expect(gradeEntry(scale, { value: '0' })).toMatchObject({ value: 0 })
    expect(shortcuts(scale)[0]).toEqual({ key: '0', label: '0', value: 0 })
    for (const value of ['', '  ', true, 'Infinity', -1, 6])
      expect(gradeEntry(scale, { value })).toBeUndefined()
  })
  it('retains choice labels and does not accept an unconfigured choice', () => {
    const choices = create(ScoreConfigSchema, {
      id: 'tone',
      outputType: 'choice',
      choiceScores: [
        { choice: 'Neutral', score: 0.5 },
        { choice: 'Formal', score: 1 },
      ],
    })
    expect(labelsFor(choices)).toEqual(['Neutral', 'Formal'])
    expect(gradeEntry(choices, { value: 'Formal' })).toMatchObject({
      value: 'Formal',
    })
    expect(gradeEntry(choices, { value: 'Other' })).toBeUndefined()
    expect(
      gradeEntry({ ...choices, choiceScores: [] }, { value: 'Neutral' }),
    ).toBeUndefined()
  })
  it('distinguishes missing evidence from a zero and shows category counts', () => {
    const run = create(EvalRunSchema, {
      status: 'completed',
      totalItems: 2,
      completedItems: 2,
      gateResults: [{ passed: false, gate: { minimum: 0.8 } }],
    })
    expect(runOutcome(run).label).toBe('Incomplete')
    run.gateResults[0].actual = 0
    expect(runOutcome(run).label).toBe('Below minimum')
    run.gateResults = []
    run.scoreSummary = {
      scores: [
        { name: 'Correct', avgScore: 0, count: 2 },
        { name: 'Tone', count: 2, labels: [{ label: 'Helpful', count: 2 }] },
      ],
    }
    expect(runScores(run).map((s) => s.mean)).toEqual([0, undefined])
    expect(runSummary(run)).toBe('Correct 0 · Tone Helpful 2')
  })
})
