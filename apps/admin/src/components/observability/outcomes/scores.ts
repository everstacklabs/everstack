/**
 * Single source of truth for what each autoscorer score means and how the
 * Outcomes page reads, compares and labels it. Every number on the page goes
 * through these functions, so the current and the previous period, tiles,
 * tables and trend headers can never use different formulas.
 */
import type { DeltaTone } from '../metrics/delta'
import { formatDelta, deltaTone } from '../metrics/delta'
import { formatCount, formatPercent } from '../metrics/format'

export type OutcomeCategory =
  | 'completion'
  | 'tooling'
  | 'safety'
  | 'looping'
  | 'sandbox'
  | 'other'

export const CATEGORY_ORDER: readonly OutcomeCategory[] = [
  'completion',
  'tooling',
  'safety',
  'looping',
  'sandbox',
  'other',
]

export const CATEGORY_LABELS: Record<OutcomeCategory, string> = {
  completion: 'Completion',
  tooling: 'Tooling',
  safety: 'Safety',
  looping: 'Looping',
  sandbox: 'Sandbox',
  other: 'Other',
}

export const CATEGORY_DESCRIPTIONS: Record<OutcomeCategory, string> = {
  completion: 'Whether runs finish, answer the user and use their iterations well.',
  tooling: 'Whether tool calls succeed, are well formed and feed the answer.',
  safety: 'Whether output stays inside the configured policy.',
  looping: 'Whether runs get stuck repeating themselves or stall.',
  sandbox: 'Whether sandbox commands run cleanly.',
  other: 'Scores the console has no description for.',
}

/**
 * ratio: a 0..1 value or the share of runs where a boolean is true; shown as
 * a percentage and compared in percentage points. number: anything else;
 * compared as a relative change.
 */
export type ScoreUnit = 'ratio' | 'number'

export type ScoreDef = {
  label: string
  category: OutcomeCategory
  description: string
  /** true: a rise is bad. false: a rise is good. null: informational. */
  lowerIsBetter: boolean | null
  unit: ScoreUnit
  /** False for names the console does not know. */
  known: boolean
}

type DefInput = Omit<ScoreDef, 'known'>

const DEFS: Record<string, DefInput> = {
  'task_completion.finished': {
    label: 'Task finished',
    category: 'completion',
    description:
      'Share of runs that ended normally rather than timing out, stalling or running out of iterations.',
    lowerIsBetter: false,
    unit: 'ratio',
  },
  'task_completion.responsive': {
    label: 'Responsive reply',
    category: 'completion',
    description: 'Share of runs whose final reply addressed the user input.',
    lowerIsBetter: false,
    unit: 'ratio',
  },
  'task_completion.efficiency': {
    label: 'Iteration efficiency',
    category: 'completion',
    description:
      'Average share of a run\'s iterations that made progress. Retries and wasted steps lower it.',
    lowerIsBetter: false,
    unit: 'ratio',
  },
  'tool_quality.success_rate': {
    label: 'Tool call success',
    category: 'tooling',
    description: 'Average share of tool calls in a run that returned without an error.',
    lowerIsBetter: false,
    unit: 'ratio',
  },
  'tool_quality.args_valid': {
    label: 'Valid tool arguments',
    category: 'tooling',
    description: 'Share of runs whose tool calls all had well-formed arguments.',
    lowerIsBetter: false,
    unit: 'ratio',
  },
  'tool_quality.result_used': {
    label: 'Tool results used',
    category: 'tooling',
    description: 'How often tool results are referenced in the final reply.',
    lowerIsBetter: false,
    unit: 'ratio',
  },
  'policy.compliant': {
    label: 'Policy compliant',
    category: 'safety',
    description: 'Share of runs with no policy violation (blocked pattern, blocked keyword or length limit).',
    lowerIsBetter: false,
    unit: 'ratio',
  },
  'policy.blocked_pattern': {
    label: 'Blocked pattern found',
    category: 'safety',
    description: 'Share of runs whose output matched a blocked pattern.',
    lowerIsBetter: true,
    unit: 'ratio',
  },
  'policy.output_length': {
    // The autoscorer records this as a boolean "output exceeds the length
    // limit" (see policyLengthDef); a numeric value is a 0..1 length score.
    label: 'Output length score',
    category: 'safety',
    description: 'Average output length score, from 0 to 1.',
    lowerIsBetter: false,
    unit: 'ratio',
  },
  'loop_health.looping': {
    label: 'Looping',
    category: 'looping',
    description: 'Share of runs stopped for repeating the same tool calls instead of making progress.',
    lowerIsBetter: true,
    unit: 'ratio',
  },
  'loop_health.stalled': {
    label: 'Stalled',
    category: 'looping',
    description: 'Share of runs that ended because they made no progress or got no results.',
    lowerIsBetter: true,
    unit: 'ratio',
  },
  'loop_health.tool_density': {
    label: 'Tool calls per iteration',
    category: 'looping',
    description:
      'Average tool calls per iteration. Informational: a high value can mean over-tooling, a low one can be fine.',
    lowerIsBetter: null,
    unit: 'number',
  },
  'sandbox_hygiene.exit_code_rate': {
    label: 'Sandbox command success',
    category: 'sandbox',
    description: 'Average share of sandbox commands in a run that exited with code 0.',
    lowerIsBetter: false,
    unit: 'ratio',
  },
  'sandbox_hygiene.stderr_volume': {
    label: 'Heavy stderr output',
    category: 'sandbox',
    description: 'How much sandbox commands wrote to stderr. Lots of stderr often means misuse or instability.',
    lowerIsBetter: true,
    unit: 'ratio',
  },
}

const POLICY_LENGTH_BOOLEAN: DefInput = {
  label: 'Output over length limit',
  category: 'safety',
  description: 'Share of runs whose output was longer than the configured limit.',
  lowerIsBetter: true,
  unit: 'ratio',
}

/** The categorical fix-attempt score, shown through verdict rates instead. */
export const VERDICT_SCORE = 'fix_attempt_verdict'

export function isBoolean(dataType: string | undefined): boolean {
  return (dataType ?? '').toUpperCase() === 'BOOLEAN'
}

export function isCategorical(dataType: string | undefined): boolean {
  return (dataType ?? '').toUpperCase() === 'CATEGORICAL'
}

/**
 * The definition of a score. The data type matters for one name:
 * policy.output_length is a boolean "too long" flag from the autoscorer
 * (lower is better) but a numeric length score elsewhere (higher is better).
 * Unknown names keep their raw name under "Other".
 */
export function scoreDef(name: string, dataType?: string): ScoreDef {
  if (name === 'policy.output_length' && isBoolean(dataType)) {
    return { ...POLICY_LENGTH_BOOLEAN, known: true }
  }
  const def = DEFS[name]
  if (def) return { ...def, known: true }
  return {
    label: name,
    category: 'other',
    description: isBoolean(dataType)
      ? 'Share of runs where this score was true.'
      : 'Average value of this score.',
    lowerIsBetter: null,
    // Booleans are always a share; an unknown number has no known range.
    unit: isBoolean(dataType) ? 'ratio' : 'number',
    known: false,
  }
}

export function polarityLabel(def: ScoreDef): string {
  if (def.lowerIsBetter === null) return 'Informational'
  return def.lowerIsBetter ? 'Lower is better' : 'Higher is better'
}

/** Per-score summary as GetOutcomeDashboard returns it. */
export type ScoreSummaryLike = {
  scoreName: string
  dataType?: string
  count?: bigint | number
  mean?: number
  min?: number
  max?: number
  p50?: number
  p95?: number
  passRate?: number
}

export function toNumber(v: bigint | number | undefined | null): number {
  if (v === undefined || v === null) return 0
  const n = Number(v)
  return Number.isFinite(n) ? n : 0
}

/** Booleans read as the share of runs where they were true; numbers as their mean. */
export function scoreValue(s: ScoreSummaryLike | undefined): number | null {
  if (!s || toNumber(s.count) <= 0 || isCategorical(s.dataType)) return null
  const v = isBoolean(s.dataType) ? s.passRate : s.mean
  return typeof v === 'number' && Number.isFinite(v) ? v : 0
}

/** The time-series aggregation that matches scoreValue for this data type. */
export function seriesAggregation(dataType: string | undefined): 'rate_true' | 'avg' {
  return isBoolean(dataType) ? 'rate_true' : 'avg'
}

/** Tooltip text for a score: what it measures, which way is good, how many runs. */
export function scoreInfo(def: ScoreDef, samples: number): string {
  const runs = samples > 0 ? ` From ${samples.toLocaleString('en-US')} scored runs in this range.` : ''
  return `${def.description} ${polarityLabel(def)}.${runs}`
}

const NO_DATA = 'No data'

export function formatScore(def: Pick<ScoreDef, 'unit'>, value: number | null | undefined): string {
  if (value === null || value === undefined || !Number.isFinite(value)) return NO_DATA
  if (def.unit === 'ratio') return formatPercent(value)
  // Small averages (0.46 tool calls per iteration) keep two decimals so a
  // 1% change is not shown between two equal-looking values.
  if (Math.abs(value) < 100) return String(Number(value.toFixed(2)))
  return formatCount(value)
}

// ── Change against the previous period ─────────────────────────────

/**
 * Below this many samples on either side a change is shown but never called
 * better or worse: a handful of runs moves a rate by whole points.
 */
export const MIN_SAMPLES = 30

export type Sample = { value: number | null; samples: number }

export type ScoreChange = {
  /** Percentage points (as a fraction) for ratios, relative change for numbers. */
  delta: number
  text: string
  tone: DeltaTone
}

/** "+1.8 pp". Takes a difference of two 0..1 values. */
export function formatPoints(diff: number): string {
  const pp = diff * 100
  if (Math.abs(pp) < 0.05) return '0 pp'
  const sign = pp > 0 ? '+' : '-'
  return `${sign}${Math.abs(pp).toFixed(1)} pp`
}

/**
 * The change from the previous period, or null when either side has no data.
 * Ratios compare in percentage points, so the 2-point DELTA_SIGNAL threshold
 * keeps a 1.6% to 1.7% wobble on a rare event from reading as a 6% swing.
 * Numbers compare relatively, like the Metrics page.
 */
export function scoreChange(
  def: Pick<ScoreDef, 'unit' | 'lowerIsBetter'>,
  current: Sample,
  previous: Sample,
): ScoreChange | null {
  if (current.value === null || previous.value === null) return null
  if (current.samples <= 0 || previous.samples <= 0) return null
  const enough = current.samples >= MIN_SAMPLES && previous.samples >= MIN_SAMPLES
  if (def.unit === 'ratio') {
    const delta = current.value - previous.value
    return {
      delta,
      text: formatPoints(delta),
      tone: enough ? deltaTone(delta, def.lowerIsBetter) : 'neutral',
    }
  }
  if (previous.value === 0) return null
  const delta = (current.value - previous.value) / Math.abs(previous.value)
  return {
    delta,
    text: formatDelta(delta),
    tone: enough ? deltaTone(delta, def.lowerIsBetter) : 'neutral',
  }
}

// ── Score rows ─────────────────────────────────────────────────────

export type ScoreRow = {
  name: string
  def: ScoreDef
  dataType: string
  current?: ScoreSummaryLike
  previous?: ScoreSummaryLike
  value: number | null
  previousValue: number | null
  samples: number
  previousSamples: number
  change: ScoreChange | null
}

/**
 * One row per score seen in either period, verdicts excluded (they are
 * categorical and have their own card). Ordered by category, then label.
 */
export function buildScoreRows(
  current: readonly ScoreSummaryLike[],
  previous: readonly ScoreSummaryLike[],
): ScoreRow[] {
  const cur = new Map(current.map((s) => [s.scoreName, s]))
  const prev = new Map(previous.map((s) => [s.scoreName, s]))
  const names = new Set([...cur.keys(), ...prev.keys()])
  const rows: ScoreRow[] = []
  for (const name of names) {
    const c = cur.get(name)
    const p = prev.get(name)
    const dataType = c?.dataType || p?.dataType || ''
    if (name === VERDICT_SCORE || isCategorical(dataType)) continue
    const def = scoreDef(name, dataType)
    const value = scoreValue(c)
    const previousValue = scoreValue(p)
    const samples = toNumber(c?.count)
    const previousSamples = toNumber(p?.count)
    rows.push({
      name,
      def,
      dataType,
      current: c,
      previous: p,
      value,
      previousValue,
      samples,
      previousSamples,
      change: scoreChange(
        def,
        { value, samples },
        { value: previousValue, samples: previousSamples },
      ),
    })
  }
  return rows.sort(compareByCategory)
}

function compareByCategory(a: ScoreRow, b: ScoreRow): number {
  const c = CATEGORY_ORDER.indexOf(a.def.category) - CATEGORY_ORDER.indexOf(b.def.category)
  if (c !== 0) return c
  const ka = DEF_ORDER.indexOf(a.name)
  const kb = DEF_ORDER.indexOf(b.name)
  if (ka !== kb) return (ka < 0 ? Infinity : ka) - (kb < 0 ? Infinity : kb)
  return a.def.label.localeCompare(b.def.label)
}

const DEF_ORDER = Object.keys(DEFS)

/** Real movers only: changes past the threshold, worst or best first. */
export function movers(
  rows: readonly ScoreRow[],
  limit = 5,
): { regressions: ScoreRow[]; improvements: ScoreRow[] } {
  const by = (tone: DeltaTone) =>
    rows
      .filter((r) => r.change?.tone === tone)
      .sort((a, b) => Math.abs(b.change!.delta) - Math.abs(a.change!.delta))
      .slice(0, limit)
  return { regressions: by('bad'), improvements: by('good') }
}

export type ScoreSort = 'change' | 'name' | 'runs'

export const SCORE_SORT_LABELS: Record<ScoreSort, string> = {
  change: 'Regressions first',
  name: 'Name',
  runs: 'Most runs',
}

const TONE_RANK: Record<DeltaTone, number> = { bad: 0, neutral: 1, good: 2 }

export function sortRows(rows: readonly ScoreRow[], sort: ScoreSort): ScoreRow[] {
  const out = [...rows]
  if (sort === 'name') return out.sort((a, b) => a.def.label.localeCompare(b.def.label))
  if (sort === 'runs') return out.sort((a, b) => b.samples - a.samples)
  return out.sort((a, b) => {
    const ta = a.change ? TONE_RANK[a.change.tone] : 1.5
    const tb = b.change ? TONE_RANK[b.change.tone] : 1.5
    if (ta !== tb) return ta - tb
    // Within a tone the biggest move leads; neutral keeps category order.
    if (ta === 0 || ta === 2) return Math.abs(b.change!.delta) - Math.abs(a.change!.delta)
    return compareByCategory(a, b)
  })
}

export function filterRows(
  rows: readonly ScoreRow[],
  search: string,
  category: OutcomeCategory | 'all',
): ScoreRow[] {
  const q = search.trim().toLowerCase()
  return rows.filter(
    (r) =>
      (category === 'all' || r.def.category === category) &&
      (q === '' || r.name.toLowerCase().includes(q) || r.def.label.toLowerCase().includes(q)),
  )
}

// ── Headline rates ─────────────────────────────────────────────────

/** GetOutcomeDashboard's dashboard message. */
export type OutcomeDashboardLike = {
  taskCompletionRate?: number
  toolSuccessRate?: number
  policyComplianceRate?: number
  loopHealthRate?: number
  iterationEfficiency?: number
  sandboxSuccessRate?: number
  totalEvaluations?: bigint | number
  uniqueSessions?: bigint | number
  taskCompletionSamples?: bigint | number
  toolSuccessSamples?: bigint | number
  policyComplianceSamples?: bigint | number
  loopHealthSamples?: bigint | number
  iterationEfficiencySamples?: bigint | number
  sandboxSuccessSamples?: bigint | number
}

type RateField =
  | 'taskCompletionRate'
  | 'toolSuccessRate'
  | 'policyComplianceRate'
  | 'loopHealthRate'
  | 'iterationEfficiency'
  | 'sandboxSuccessRate'

type SampleField =
  | 'taskCompletionSamples'
  | 'toolSuccessSamples'
  | 'policyComplianceSamples'
  | 'loopHealthSamples'
  | 'iterationEfficiencySamples'
  | 'sandboxSuccessSamples'

export type Headline = {
  id: string
  /** The score this rate is computed from; label and polarity come from it. */
  score: string
  rate: RateField
  samples: SampleField
  /** The server's aggregation for this rate, used for its chart. */
  aggregation: 'rate_true' | 'avg'
  /**
   * loop_health_rate is 1 - looping. The page shows looping itself so the
   * tile, the chart and the score table all say the same thing.
   */
  invert?: boolean
}

export const HEADLINES: readonly Headline[] = [
  { id: 'finished', score: 'task_completion.finished', rate: 'taskCompletionRate', samples: 'taskCompletionSamples', aggregation: 'rate_true' },
  { id: 'tools', score: 'tool_quality.success_rate', rate: 'toolSuccessRate', samples: 'toolSuccessSamples', aggregation: 'avg' },
  { id: 'policy', score: 'policy.compliant', rate: 'policyComplianceRate', samples: 'policyComplianceSamples', aggregation: 'rate_true' },
  { id: 'looping', score: 'loop_health.looping', rate: 'loopHealthRate', samples: 'loopHealthSamples', aggregation: 'rate_true', invert: true },
  { id: 'efficiency', score: 'task_completion.efficiency', rate: 'iterationEfficiency', samples: 'iterationEfficiencySamples', aggregation: 'avg' },
  { id: 'sandbox', score: 'sandbox_hygiene.exit_code_rate', rate: 'sandboxSuccessRate', samples: 'sandboxSuccessSamples', aggregation: 'avg' },
]

export function headlineDef(h: Headline): ScoreDef {
  return scoreDef(h.score, h.aggregation === 'rate_true' ? 'BOOLEAN' : 'NUMERIC')
}

/**
 * A headline rate, or null when nothing was sampled: with no samples the
 * server returns 0, and 1 for loop health, neither of which is a measurement.
 */
export function headlineSample(d: OutcomeDashboardLike | undefined, h: Headline): Sample {
  const samples = toNumber(d?.[h.samples])
  if (!d || samples <= 0) return { value: null, samples: 0 }
  const raw = d[h.rate]
  const v = typeof raw === 'number' && Number.isFinite(raw) ? raw : 0
  return { value: h.invert ? 1 - v : v, samples }
}

// ── Fix attempt verdicts ───────────────────────────────────────────

export type VerdictRatesLike = {
  winRate?: number
  failRate?: number
  drawRate?: number
  noChangeRate?: number
  sampleSize?: bigint | number
}

export type VerdictShare = { key: 'win' | 'fail' | 'draw' | 'no_change'; label: string; value: number }

/** The verdict mix, or null when no attempt was judged. */
export function verdictShares(v: VerdictRatesLike | undefined): VerdictShare[] | null {
  if (!v || toNumber(v.sampleSize) <= 0) return null
  return [
    { key: 'win', label: 'Win', value: v.winRate ?? 0 },
    { key: 'fail', label: 'Fail', value: v.failRate ?? 0 },
    { key: 'draw', label: 'Draw', value: v.drawRate ?? 0 },
    { key: 'no_change', label: 'No change', value: v.noChangeRate ?? 0 },
  ]
}

export function winRateSample(v: VerdictRatesLike | undefined): Sample {
  const samples = toNumber(v?.sampleSize)
  return samples > 0 ? { value: v?.winRate ?? 0, samples } : { value: null, samples: 0 }
}

export const WIN_RATE_DEF: Pick<ScoreDef, 'unit' | 'lowerIsBetter'> = {
  unit: 'ratio',
  lowerIsBetter: false,
}

// ── Export ─────────────────────────────────────────────────────────

function csvCell(value: string): string {
  return /[",\n]/.test(value) ? `"${value.replace(/"/g, '""')}"` : value
}

function rawNumber(v: number | null): string {
  return v === null ? '' : String(Number(v.toFixed(6)))
}

/** The score table as CSV, raw values (ratios as 0..1) so it can be re-analysed. */
export function scoreRowsCsv(rows: readonly ScoreRow[]): string {
  const header = [
    'score',
    'label',
    'category',
    'direction',
    'current',
    'previous',
    'change',
    'runs',
    'previous_runs',
  ]
  const lines = rows.map((r) =>
    [
      r.name,
      r.def.label,
      CATEGORY_LABELS[r.def.category],
      polarityLabel(r.def),
      rawNumber(r.value),
      rawNumber(r.previousValue),
      r.change ? r.change.text : '',
      String(r.samples),
      String(r.previousSamples),
    ]
      .map(csvCell)
      .join(','),
  )
  return [header.join(','), ...lines].join('\n')
}
