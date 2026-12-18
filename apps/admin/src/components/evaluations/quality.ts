import type { ScoreConfig } from '@/server/datasets'
import type {
  DatasetMeasure,
  SamplingEvalRule,
  TrafficMeasure,
  ReviewMeasure,
} from '@/server/evals'
import { gradeKind } from './review'
import { scorerKind } from './outcomes'

export function describeMeasure(scorer: ScoreConfig) {
  const method = scorerKind(scorer)
  const type = gradeKind(scorer)
  const range =
    scorer.minValue !== undefined && scorer.maxValue !== undefined
      ? `${scorer.minValue} to ${scorer.maxValue}`
      : 'numeric'
  const scale =
    type === 'boolean' ? 'yes or no' : type === 'numeric' ? range : 'labels'
  const source =
    method === 'llm_judge'
      ? 'Judge'
      : method === 'builtin'
        ? 'Built-in check'
        : method === 'manual'
          ? 'Human review'
          : method === 'dag'
            ? 'Steps'
            : method === 'typescript'
              ? 'TypeScript'
              : method === 'javascript'
                ? 'JavaScript'
                : 'Python'
  return `${source}, ${scale}`
}

export function datasetIssue(m: DatasetMeasure) {
  if (m.status === 'failed') return 'failed'
  if (m.status !== 'completed') return
  if (
    m.failed ||
    m.total === 0 ||
    m.scored !== m.total ||
    (m.minimum !== undefined && m.mean === undefined)
  )
    return 'incomplete'
  if (m.verdict === 'regression') return 'regression'
  if (m.minimum !== undefined && m.mean !== undefined && m.mean < m.minimum)
    return 'minimum'
}

// Preserve the baseline captured by this run, even if another run has
// been promoted since. Both entry points should focus the same scorer.
export function qualityComparison(m: DatasetMeasure) {
  if (
    m.status !== 'completed' ||
    !m.baselineRunId ||
    !m.runId ||
    m.isBaseline ||
    m.runId === m.baselineRunId
  )
    return
  return { runs: `${m.baselineRunId},${m.runId}`, measure: m.scorerId }
}

export function trafficSummary(m: TrafficMeasure) {
  let scored = 0,
    numeric = 0,
    sum = 0,
    flags = 0
  for (const d of m.days) {
    scored += d.scored
    flags += d.flagged
    if (d.mean !== undefined) {
      numeric += d.numericCount
      sum += d.mean * d.numericCount
    }
  }
  return { scored, flags, mean: numeric ? sum / numeric : undefined }
}

export type LiveEvidence = ReturnType<typeof trafficSummary> & {
  measure?: TrafficMeasure
  rule?: SamplingEvalRule
  ruleId: string
  failed: boolean
}

export type QualityRow = {
  scorer: ScoreConfig
  datasets: DatasetMeasure[]
  live: LiveEvidence[]
  reviews: ReviewMeasure[]
  priority: number
}

function group<T extends { scorerId: string }>(items: T[]) {
  const byId = new Map<string, T[]>()
  for (const item of items) {
    const list = byId.get(item.scorerId)
    if (list) list.push(item)
    else byId.set(item.scorerId, [item])
  }
  return byId
}

// Aggregate only within a rule. The same trace can be scored by multiple
// rules, and the same response may be waiting on more than one measure.
export function buildQualityRows({
  scorers,
  datasets = [],
  traffic = [],
  reviews = [],
  rules = [],
  evaluationId,
  selectedScorers = [],
}: {
  scorers: ScoreConfig[]
  datasets?: DatasetMeasure[]
  traffic?: TrafficMeasure[]
  reviews?: ReviewMeasure[]
  rules?: SamplingEvalRule[]
  evaluationId?: string
  selectedScorers?: string[]
}): QualityRow[] {
  const results = group(datasets)
  const human = group(reviews)
  const samples = group(traffic)
  const selected = new Set(selectedScorers)
  const rulesById = new Map(rules.map((rule) => [rule.id, rule]))
  const rulesByScorer = group(
    rules.flatMap((rule) =>
      rule.scorerConfigIds.map((scorerId) => ({ scorerId, ruleId: rule.id })),
    ),
  )
  return scorers
    .flatMap((scorer) => {
      if (scorer.isArchived) return []
      const id = scorer.id
      const datasets = (results.get(id) ?? []).sort(
        (a, b) => Number(!!datasetIssue(b)) - Number(!!datasetIssue(a)),
      )
      const reviews = human.get(id) ?? []
      const measured = new Map(samples.get(id)?.map((m) => [m.ruleId, m]))
      const ruleIds = new Set([
        ...measured.keys(),
        ...(rulesByScorer.get(id) ?? []).map((m) => m.ruleId),
      ])
      const live = Array.from(ruleIds, (ruleId) => {
        const rule = rulesById.get(ruleId)
        const measure = measured.get(ruleId)
        const failed = !!(rule?.enabled && rule.lastRunError && !rule.running)
        const summary = measure
          ? trafficSummary(measure)
          : { scored: 0, flags: 0, mean: undefined }
        return { ...summary, measure, rule, ruleId, failed }
      }).sort(
        (a, b) =>
          Number(b.failed) - Number(a.failed) ||
          b.flags - a.flags ||
          b.scored - a.scored,
      )
      if (
        evaluationId &&
        !selected.has(id) &&
        !datasets.length &&
        !live.length &&
        !reviews.length
      )
        return []
      const priority =
        datasets.some(datasetIssue) || live.some((l) => l.failed)
          ? 3
          : live.some((l) => l.flags)
            ? 2
            : reviews.some((m) => m.waiting > 0)
              ? 1
              : 0
      return [{ scorer, datasets, reviews, live, priority }]
    })
    .sort(
      (a, b) =>
        b.priority - a.priority ||
        Number(!a.datasets.length) - Number(!b.datasets.length) ||
        a.scorer.name.localeCompare(b.scorer.name),
    )
}
