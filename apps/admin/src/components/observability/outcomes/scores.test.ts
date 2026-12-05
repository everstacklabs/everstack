import { describe, expect, it } from 'vitest'
import {
  HEADLINES,
  MIN_SAMPLES,
  buildScoreRows,
  formatPoints,
  formatScore,
  headlineDef,
  headlineSample,
  movers,
  scoreChange,
  scoreDef,
  scoreRowsCsv,
  scoreValue,
  seriesAggregation,
  sortRows,
  verdictShares,
  winRateSample,
  type ScoreSummaryLike,
} from './scores'

const bool = (scoreName: string, passRate: number, count = 1000): ScoreSummaryLike => ({
  scoreName,
  dataType: 'BOOLEAN',
  count: BigInt(count),
  mean: passRate,
  passRate,
})
const num = (scoreName: string, mean: number, count = 1000): ScoreSummaryLike => ({
  scoreName,
  dataType: 'NUMERIC',
  count: BigInt(count),
  mean,
  passRate: 0,
})

describe('scoreDef', () => {
  it('labels known scores in sentence case under the right category', () => {
    expect(scoreDef('policy.blocked_pattern', 'BOOLEAN')).toMatchObject({
      label: 'Blocked pattern found',
      category: 'safety',
      lowerIsBetter: true,
      known: true,
    })
    expect(scoreDef('policy.compliant', 'BOOLEAN').category).toBe('safety')
    expect(scoreDef('loop_health.stalled', 'BOOLEAN').lowerIsBetter).toBe(true)
    expect(scoreDef('loop_health.tool_density', 'NUMERIC')).toMatchObject({
      lowerIsBetter: null,
      unit: 'number',
    })
    expect(scoreDef('sandbox_hygiene.stderr_volume', 'NUMERIC').lowerIsBetter).toBe(true)
  })

  it('reads policy.output_length by its data type', () => {
    // The autoscorer emits a boolean "over the limit": lower is better.
    expect(scoreDef('policy.output_length', 'BOOLEAN')).toMatchObject({
      label: 'Output over length limit',
      lowerIsBetter: true,
    })
    // A numeric 0..1 length score: higher is better.
    expect(scoreDef('policy.output_length', 'NUMERIC')).toMatchObject({
      label: 'Output length score',
      lowerIsBetter: false,
    })
  })

  it('keeps unknown names raw under Other and never calls their change good or bad', () => {
    const def = scoreDef('custom.thing', 'NUMERIC')
    expect(def).toMatchObject({ label: 'custom.thing', category: 'other', lowerIsBetter: null, known: false })
    expect(scoreDef('custom.flag', 'BOOLEAN').unit).toBe('ratio')
  })

  it('has a sentence-case label without raw names or em dashes for every known score', () => {
    const names = [
      'task_completion.finished',
      'task_completion.responsive',
      'task_completion.efficiency',
      'tool_quality.success_rate',
      'tool_quality.args_valid',
      'tool_quality.result_used',
      'policy.compliant',
      'policy.blocked_pattern',
      'policy.output_length',
      'loop_health.looping',
      'loop_health.stalled',
      'loop_health.tool_density',
      'sandbox_hygiene.exit_code_rate',
      'sandbox_hygiene.stderr_volume',
    ]
    for (const name of names) {
      const def = scoreDef(name)
      expect(def.known).toBe(true)
      expect(def.label).not.toContain('.')
      expect(def.label.slice(1)).toBe(def.label.slice(1).toLowerCase())
      expect(def.description).not.toMatch(/\u2014/)
    }
  })
})

describe('scoreValue', () => {
  it('uses the pass rate for booleans and the mean for numbers', () => {
    expect(scoreValue(bool('a', 0.9))).toBe(0.9)
    expect(scoreValue({ ...num('b', 0.4), passRate: 0.99 })).toBe(0.4)
    expect(seriesAggregation('BOOLEAN')).toBe('rate_true')
    expect(seriesAggregation('NUMERIC')).toBe('avg')
  })

  it('has no value without samples or for categorical scores', () => {
    expect(scoreValue(undefined)).toBeNull()
    expect(scoreValue(bool('a', 0, 0))).toBeNull()
    expect(scoreValue({ scoreName: 'fix_attempt_verdict', dataType: 'CATEGORICAL', count: 5n })).toBeNull()
  })
})

describe('scoreChange', () => {
  const higher = { unit: 'ratio' as const, lowerIsBetter: false }
  const lower = { unit: 'ratio' as const, lowerIsBetter: true }
  const n = 1000

  it('compares rates in percentage points with polarity', () => {
    const drop = scoreChange(higher, { value: 0.715, samples: n }, { value: 0.859, samples: n })!
    expect(drop.text).toBe('-14.4 pp')
    expect(drop.tone).toBe('bad')
    const rise = scoreChange(lower, { value: 0.094, samples: n }, { value: 0.049, samples: n })!
    expect(rise.tone).toBe('bad')
    const fall = scoreChange(lower, { value: 0.02, samples: n }, { value: 0.05, samples: n })!
    expect(fall.tone).toBe('good')
  })

  it('treats moves under 2 points as neutral, however large relatively', () => {
    // 2.3% to 1.6% blocked patterns is -30% relative but under a point.
    expect(scoreChange(lower, { value: 0.016, samples: n }, { value: 0.023, samples: n })!.tone).toBe('neutral')
    // Stall rate -0.2 pp: an improvement in direction, but noise.
    expect(scoreChange(lower, { value: 0.032, samples: n }, { value: 0.034, samples: n })!.tone).toBe('neutral')
    // +0.00 on a higher-is-better score.
    expect(scoreChange(higher, { value: 0.8, samples: n }, { value: 0.8, samples: n })).toMatchObject({
      text: '0 pp',
      tone: 'neutral',
    })
  })

  it('never calls an informational score better or worse', () => {
    const c = scoreChange({ unit: 'number', lowerIsBetter: null }, { value: 2, samples: n }, { value: 1, samples: n })!
    expect(c).toMatchObject({ text: '+100%', tone: 'neutral' })
  })

  it('has no change when either side has no data', () => {
    expect(scoreChange(higher, { value: null, samples: 0 }, { value: 0.5, samples: n })).toBeNull()
    expect(scoreChange(higher, { value: 0.5, samples: n }, { value: null, samples: 0 })).toBeNull()
    expect(scoreChange(higher, { value: 0.5, samples: n }, { value: 0.4, samples: 0 })).toBeNull()
  })

  it('stays neutral on too few samples', () => {
    const few = MIN_SAMPLES - 1
    expect(scoreChange(higher, { value: 0.5, samples: few }, { value: 0.9, samples: n })!.tone).toBe('neutral')
  })

  it('formats small averages with two decimals', () => {
    expect(formatScore({ unit: 'number' }, 0.4552)).toBe('0.46')
    expect(formatScore({ unit: 'number' }, 1500)).toBe('1.5K')
    expect(formatScore({ unit: 'ratio' }, null)).toBe('No data')
  })

  it('formats points', () => {
    expect(formatPoints(0.0183)).toBe('+1.8 pp')
    expect(formatPoints(-0.002)).toBe('-0.2 pp')
    expect(formatPoints(0.0004)).toBe('0 pp')
  })
})

describe('headlines', () => {
  const looping = HEADLINES.find((h) => h.id === 'looping')!
  const finished = HEADLINES.find((h) => h.id === 'finished')!

  it('reads no samples as no data, not 0% or a fake 100%', () => {
    // An empty window: loop health comes back as 1.0 with no samples.
    const empty = { loopHealthRate: 1 }
    expect(headlineSample(empty, looping)).toEqual({ value: null, samples: 0 })
    expect(headlineSample(empty, finished)).toEqual({ value: null, samples: 0 })
    expect(headlineSample(undefined, finished)).toEqual({ value: null, samples: 0 })
  })

  it('shows looping itself, the same number the score table shows', () => {
    const d = { loopHealthRate: 0.923, loopHealthSamples: 1491n }
    const s = headlineSample(d, looping)
    expect(s.value).toBeCloseTo(0.077)
    expect(headlineDef(looping)).toMatchObject({ label: 'Looping', lowerIsBetter: true })
  })

  it('gives every headline a known score and its server aggregation', () => {
    for (const h of HEADLINES) expect(headlineDef(h).known).toBe(true)
    expect(HEADLINES.map((h) => h.aggregation)).toEqual(['rate_true', 'avg', 'rate_true', 'rate_true', 'avg', 'avg'])
  })
})

describe('buildScoreRows and movers', () => {
  const current = [
    bool('task_completion.finished', 0.715),
    bool('loop_health.looping', 0.094),
    bool('policy.blocked_pattern', 0.016),
    bool('loop_health.stalled', 0.032),
    num('loop_health.tool_density', 0.9),
    num('policy.output_length', 0.802),
    { scoreName: 'fix_attempt_verdict', dataType: 'CATEGORICAL', count: 703n },
    bool('tool_quality.args_valid', 0.98),
  ]
  const previous = [
    bool('task_completion.finished', 0.859),
    bool('loop_health.looping', 0.049),
    bool('policy.blocked_pattern', 0.023),
    bool('loop_health.stalled', 0.034),
    num('loop_health.tool_density', 0.45),
    num('policy.output_length', 0.8),
    bool('tool_quality.args_valid', 0.95),
    bool('sandbox_hygiene.stderr_volume', 0.1),
  ]
  const rows = buildScoreRows(current, previous)

  it('drops verdicts and orders by category', () => {
    expect(rows.map((r) => r.name)).toEqual([
      'task_completion.finished',
      'tool_quality.args_valid',
      'policy.blocked_pattern',
      'policy.output_length',
      'loop_health.looping',
      'loop_health.stalled',
      'loop_health.tool_density',
      'sandbox_hygiene.stderr_volume',
    ])
  })

  it('gives a score missing now no value and no change', () => {
    const gone = rows.find((r) => r.name === 'sandbox_hygiene.stderr_volume')!
    expect(gone.value).toBeNull()
    expect(gone.previousValue).toBe(0.1)
    expect(gone.change).toBeNull()
  })

  it('lists only real movers, by polarity and size', () => {
    const { regressions, improvements } = movers(rows)
    expect(regressions.map((r) => r.name)).toEqual(['task_completion.finished', 'loop_health.looping'])
    expect(improvements.map((r) => r.name)).toEqual(['tool_quality.args_valid'])
  })

  it('has empty mover lists when nothing moved', () => {
    const flat = buildScoreRows([bool('policy.compliant', 0.97)], [bool('policy.compliant', 0.968)])
    expect(movers(flat)).toEqual({ regressions: [], improvements: [] })
  })

  it('sorts regressions first, then neutral, then improvements', () => {
    const sorted = sortRows(rows, 'change').map((r) => r.change?.tone ?? 'none')
    expect(sorted.slice(0, 2)).toEqual(['bad', 'bad'])
    expect(sorted[sorted.length - 1]).toBe('good')
  })

  it('exports rows as CSV with raw values', () => {
    const csv = scoreRowsCsv(rows).split('\n')
    expect(csv[0]).toBe('score,label,category,direction,current,previous,change,runs,previous_runs')
    expect(csv[1]).toBe(
      'task_completion.finished,Task finished,Completion,Higher is better,0.715,0.859,-14.4 pp,1000,1000',
    )
  })
})

describe('verdicts', () => {
  it('has no mix and no win rate when nothing was judged', () => {
    expect(verdictShares({})).toBeNull()
    expect(verdictShares(undefined)).toBeNull()
    expect(winRateSample({})).toEqual({ value: null, samples: 0 })
  })

  it('lists the four verdicts', () => {
    const v = { winRate: 0.47, failRate: 0.26, drawRate: 0.17, noChangeRate: 0.1, sampleSize: 703n }
    expect(verdictShares(v)!.map((s) => s.label)).toEqual(['Win', 'Fail', 'Draw', 'No change'])
    expect(winRateSample(v)).toEqual({ value: 0.47, samples: 703 })
  })
})
