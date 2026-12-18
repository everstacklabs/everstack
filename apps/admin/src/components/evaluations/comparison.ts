import {
  ComparisonGrade,
  type CompareEvalRunsResponse,
  type ComparisonScorerResult,
  type ComparisonRow,
} from '@everstack/proto/everstack/datasets/v1/datasets_pb'
import type { EvalRun, ListComparisonRowsParams } from '@/server/evals'
import { readable } from './results'
import { scoreText } from './outcomes'

export type ComparisonChange =
  | NonNullable<ListComparisonRowsParams['change']>
  | 'all'
export type ComparisonOrder = NonNullable<ListComparisonRowsParams['sort']>
export type Report = CompareEvalRunsResponse
export type Measure = ComparisonScorerResult
export type Pair = ComparisonRow

// The first two IDs in a comparison link are the visible pair. Keep other
// selected candidates available for switching after a reload or a swap.
export function comparisonRunIds(ids: string[], first: string, second: string) {
  return Array.from(new Set([first, second, ...ids])).join(',')
}

export type ComparisonView = {
  change?: ComparisonChange
  sort?: ComparisonOrder
}
export function answerView(
  measure: Measure | undefined,
  view: ComparisonView = {},
) {
  const change =
    view.change ??
    (measure?.worse ? 'worse' : measure?.better ? 'better' : 'all')
  const sort =
    view.sort ??
    (change === 'worse' ? 'drop' : change === 'better' ? 'gain' : 'row')
  return { change, sort }
}

export function runName(r: EvalRun) {
  return r.runNumber ? `Run ${r.runNumber}` : `Run ${r.id.slice(0, 6)}`
}

export function pairNames(a: EvalRun, b: EvalRun) {
  const separate = a.evaluationId !== b.evaluationId || a.name !== b.name
  return [a, b].map((r) =>
    separate ? `${r.name} · ${runName(r)}` : runName(r),
  )
}

export function deltaText(value: number, boolean = false) {
  const n = boolean ? value * 100 : value
  const magnitude = Math.abs(n)
  const formatted = boolean
    ? magnitude > 0 && magnitude < 0.1
      ? '<0.1'
      : String(Number(magnitude.toFixed(1)))
    : magnitude > 0 && magnitude < 0.001
      ? '<0.001'
      : scoreText(magnitude)
  return `${n < 0 ? '−' : n > 0 ? '+' : ''}${formatted}${boolean ? ' pt' : ''}`
}

export function meanText(value: number, boolean = false) {
  if (boolean) return `${Number((100 * value).toFixed(1))}%`
  return value.toLocaleString(undefined, {
    minimumFractionDigits: 2,
    maximumFractionDigits: 3,
  })
}

export function verdict(s: Measure) {
  if (s.verdict === 'regression') return 'Worse'
  if (s.verdict === 'improvement') return 'Better'
  if (s.verdict === 'insufficient') return 'Too few rows'
  return s.better || s.worse ? 'No clear change' : 'No change'
}

export function primaryMeasure(measures: Measure[], id?: string) {
  const focus = measures.find((m) => !!id && m.scorerId === id)
  if (focus) return focus
  const rank = (m: Measure) =>
    m.verdict === 'regression'
      ? 4
      : m.worse > 0
        ? 3
        : m.verdict === 'improvement'
          ? 2
          : m.better
            ? 1
            : 0
  return [...measures].sort(
    (a, b) => rank(b) - rank(a) || b.worse - a.worse || b.n - a.n,
  )[0]
}

export function comparisonLead(data: Report, run: string) {
  switch (data.overall?.grade) {
    case ComparisonGrade.IMPROVEMENT:
      return `${run} is better.`
    case ComparisonGrade.REGRESSION:
      return `${run} is worse.`
    case ComparisonGrade.TRADEOFF:
      return `${run} has tradeoffs.`
    case ComparisonGrade.TIE:
      return 'No clear overall change.'
    default:
      return 'Too few comparable results.'
  }
}

export function measureSummary(s: Measure | undefined) {
  if (!s) return 'No shared numeric or yes/no scores could be compared.'
  const value = meanText(s.candidateMean, s.isBoolean)
  if (s.n < 5)
    return `${s.name} has ${s.n} paired ${s.n === 1 ? 'score' : 'scores'}. At least five are needed for a 95% interval.`
  if (!s.better && !s.worse)
    return `${s.name} stayed at ${value} across all ${s.n} paired scores.`
  const change =
    s.meanDiff === 0
      ? `stayed at ${value}`
      : `${s.meanDiff < 0 ? 'fell' : 'rose'} from ${meanText(s.baselineMean, s.isBoolean)} to ${value}`
  const ci = `${deltaText(s.ciLow, s.isBoolean)} to ${deltaText(s.ciHigh, s.isBoolean)}`
  return `${s.name} ${change}. The 95% interval for the change is ${ci}.${s.ciLow <= 0 && s.ciHigh >= 0 ? ' It includes zero.' : ''}`
}

export function relativeChange(
  a: number,
  b: number,
  lower: string,
  higher: string,
) {
  if (a === b) return 'No change'
  if (!a) return 'No starting value'
  const delta = (Math.abs(b - a) / a) * 100
  return `${delta < 0.1 ? '<0.1' : Number(delta.toFixed(1))}% ${b < a ? lower : higher}`
}
export function costText(n: number) {
  if (!Number.isFinite(n) || n < 0) return 'Unavailable'
  if (n === 0) return '$0.00'
  if (n < 0.000001) return '<$0.000001'
  return new Intl.NumberFormat('en-US', {
    style: 'currency',
    currency: 'USD',
    minimumFractionDigits: 2,
    maximumFractionDigits: n < 0.01 ? 6 : n < 1 ? 4 : 2,
  }).format(n)
}
export const latencyText = (ms: number) =>
  ms < 1000 ? `${scoreText(ms)} ms` : `${(ms / 1000).toFixed(2)} s`

export function responseText(s: string) {
  if (!s) return ''
  try {
    return readable(JSON.parse(s))
  } catch {
    return s
  }
}

export function promptText(run: EvalRun) {
  const messages = run.evalConfig?.prompt_messages
  if (!Array.isArray(messages)) return ''
  return messages
    .flatMap((m) => {
      if (!m || typeof m !== 'object' || Array.isArray(m)) return []
      return [`${String(m.role || 'user')}\n${readable(m.content)}`]
    })
    .join('\n\n')
}

// Preserve message order while ignoring object insertion order.
function ordered(v: unknown): unknown {
  if (Array.isArray(v)) return v.map(ordered)
  if (v && typeof v === 'object')
    return Object.fromEntries(
      Object.entries(v)
        .sort(([a], [b]) => a.localeCompare(b))
        .map(([k, item]) => [k, ordered(item)]),
    )
  return v
}
function settingsOf(r: EvalRun) {
  const ignored = new Set([
    'prompt_id',
    'prompt_name',
    'prompt_version',
    'prompt_version_id',
    'prompt_messages',
    'dataset_version_id',
    'model',
    'playground',
  ])
  return JSON.stringify(
    ordered(
      Object.fromEntries(
        Object.entries(r.evalConfig ?? {}).filter(([k]) => !ignored.has(k)),
      ),
    ),
    null,
    2,
  )
}
export function compareInputs(a: EvalRun, b: EvalRun) {
  const templateA = promptText(a),
    templateB = promptText(b)
  const from = a.evalConfig?.prompt_version,
    to = b.evalConfig?.prompt_version
  const samePrompt =
    !!a.evalConfig?.prompt_id &&
    a.evalConfig.prompt_id === b.evalConfig?.prompt_id
  const versions =
    samePrompt && from && to && from !== to ? `v${from} to v${to}` : ''
  const settingsA = settingsOf(a),
    settingsB = settingsOf(b)
  return {
    templateA,
    templateB,
    versions,
    settingsA,
    settingsB,
    prompt: templateA !== templateB,
    settings: settingsA !== settingsB,
    model: a.evalTargetId !== b.evalTargetId,
    dataset:
      a.datasetId !== b.datasetId || a.datasetVersionId !== b.datasetVersionId,
    scorers:
      [...a.scorerConfigIds].sort().join(',') !==
      [...b.scorerConfigIds].sort().join(','),
  }
}

export async function allComparisonRows(
  comparisonId: string,
  load: (offset: number) => Promise<{ total: number; rows: Pair[] }>,
) {
  const rows: Pair[] = []
  let total: number | undefined
  do {
    const page = await load(rows.length)
    if (total !== undefined && total !== page.total)
      throw new Error('The comparison changed during export.')
    total = page.total
    if (!page.rows.length && rows.length < total)
      throw new Error('Could not read all comparison rows.')
    rows.push(...page.rows)
  } while (rows.length < total)
  if (
    !comparisonId ||
    rows.length !== total ||
    new Set(rows.map((r) => r.candidateItemId)).size !== total
  )
    throw new Error('The comparison changed during export.')
  return rows
}
