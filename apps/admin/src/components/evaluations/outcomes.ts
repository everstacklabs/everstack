import type { EvalRun, Evaluation } from '@/server/evals'
import type { ScoreConfig } from '@/server/datasets'

export type Outcome = {
  label: string
  tone: 'bad' | 'caution' | 'active' | 'normal' | 'muted'
  attention: boolean
}

export function runOutcome(run?: EvalRun): Outcome {
  if (!run) return { label: 'Not run yet', tone: 'muted', attention: false }
  if (run.status === 'failed')
    return { label: 'Run failed', tone: 'bad', attention: true }
  if (run.status === 'cancelled')
    return { label: 'Cancelled', tone: 'muted', attention: false }
  if (run.status === 'pending' || run.status === 'running') {
    return {
      label: run.status === 'pending' ? 'Queued' : 'Running',
      tone: 'active',
      attention: false,
    }
  }
  if (run.status !== 'completed')
    return { label: 'Unknown', tone: 'muted', attention: true }
  if (
    run.failedItems > 0 ||
    !run.totalItems ||
    run.completedItems < run.totalItems
  )
    return { label: 'Incomplete', tone: 'caution', attention: true }
  if (run.gateResults.some((g) => g.actual === undefined))
    return { label: 'Incomplete', tone: 'caution', attention: true }
  if (run.gateResults.some((g) => !g.passed))
    return { label: 'Below minimum', tone: 'bad', attention: true }
  const result = run.regressionResult
  if (result?.has_regression === true || result?.grade === 'regression')
    return { label: 'Regressed', tone: 'bad', attention: true }
  if (result?.grade === 'tradeoff')
    return { label: 'Tradeoff', tone: 'caution', attention: true }
  if (result?.grade === 'insufficient_data')
    return { label: 'Too few pairs', tone: 'caution', attention: true }
  if (result?.grade === 'improvement')
    return { label: 'Improved', tone: 'normal', attention: false }
  if (run.isBaseline)
    return { label: 'Baseline', tone: 'normal', attention: false }
  if (run.gateResults.length)
    return { label: 'Passed', tone: 'normal', attention: false }
  return {
    label: result?.grade === 'tie' ? 'No change' : 'Completed',
    tone: 'normal',
    attention: false,
  }
}

export function evaluationOutcome(e: Evaluation): Outcome {
  if (e.scheduleError)
    return { label: 'Schedule error', tone: 'bad', attention: true }
  return runOutcome(e.latestRun)
}

type SummaryScore = {
  name: string
  mean?: number
  count: number
  labels: { label: string; count: number }[]
}

export function runScores(run?: EvalRun): SummaryScore[] {
  const values = run?.scoreSummary?.scores
  if (!Array.isArray(values)) return []
  return values.flatMap<SummaryScore>((value) => {
    if (!value || typeof value !== 'object' || Array.isArray(value)) return []
    const { name, avgScore, count, labels } = value
    if (typeof name !== 'string') return []
    const mean =
      typeof avgScore === 'number' && Number.isFinite(avgScore)
        ? avgScore
        : undefined
    const buckets = Array.isArray(labels)
      ? labels.flatMap((entry) => {
          if (
            !entry ||
            typeof entry !== 'object' ||
            Array.isArray(entry) ||
            typeof entry.label !== 'string' ||
            typeof entry.count !== 'number'
          )
            return []
          return [{ label: entry.label, count: entry.count }]
        })
      : []
    if (mean === undefined && !buckets.length) return []
    return [
      {
        name,
        mean,
        count: typeof count === 'number' ? count : 0,
        labels: buckets,
      },
    ]
  })
}

export function summaryValue(score: SummaryScore, limit = 8) {
  if (score.mean !== undefined) return scoreText(score.mean)
  const shown = score.labels.slice(0, limit)
  const other = score.count - shown.reduce((total, b) => total + b.count, 0)
  const values = shown.map((b) => `${b.label} ${b.count}`)
  if (other > 0) values.push(`${other} other`)
  return values.join(' · ')
}

export function scoreText(n: number | undefined) {
  return n === undefined || !Number.isFinite(n)
    ? 'Missing'
    : n.toLocaleString(undefined, { maximumFractionDigits: 3 })
}

export function runSummary(run?: EvalRun) {
  if (!run) return 'Ready for a first run'
  if (run.status === 'failed' && run.failureReason) return run.failureReason
  if (run.status !== 'completed' || run.failedItems > 0)
    return `${run.completedItems} of ${run.totalItems || '…'} complete${run.failedItems ? ` · ${run.failedItems} failed` : ''}`
  const failed = run.gateResults.find((g) => !g.passed)
  if (failed)
    return `${failed.scorerName} ${scoreText(failed.actual)} · minimum ${scoreText(failed.gate?.minimum)}`
  const scores = runScores(run)
  if (scores.length)
    return scores.map((s) => `${s.name} ${summaryValue(s, 2)}`).join(' · ')
  return countLabel(run.completedItems, 'example')
}

export function targetName(
  target: Pick<Evaluation, 'evalTargetId' | 'evalConfig'>,
) {
  const config = target.evalConfig
  const name = config?.prompt_name
  if (typeof name !== 'string' || !name.trim())
    return target.evalTargetId || 'No model'
  const version = config?.prompt_version
  return `${name}${typeof version === 'number' ? ` v${version}` : ''} on ${target.evalTargetId}`
}

export function countLabel(
  count: number,
  singular: string,
  plural = singular + 's',
) {
  return `${count.toLocaleString()} ${count === 1 ? singular : plural}`
}

export function scorerKind(scorer: ScoreConfig) {
  if (scorer.scorerType) return scorer.scorerType.toLowerCase()
  if (scorer.dataType.toUpperCase().startsWith('BUILTIN_')) return 'builtin'
  if (scorer.scorerLanguage && scorer.scorerCode) return scorer.scorerLanguage
  if (scorer.dagDefinition?.length) return 'dag'
  return scorer.evalPrompt || scorer.messages.length ? 'llm_judge' : 'manual'
}

export function automatic(scorer: ScoreConfig) {
  return !scorer.isArchived && scorerKind(scorer) !== 'manual'
}

export function scheduleText(
  e: Pick<Evaluation, 'cronExpression' | 'enabled' | 'timezone'>,
) {
  if (!e.cronExpression) return 'On demand'
  if (!e.enabled) return 'Paused'
  const daily = /^(\d+) (\d+) \* \* (\*|1-5)$/.exec(e.cronExpression)
  if (!daily) return `${e.cronExpression} · ${e.timezone}`
  return `${daily[3] === '*' ? 'Daily' : 'Weekdays'} ${daily[2].padStart(2, '0')}:${daily[1].padStart(2, '0')} ${e.timezone}`
}

export const triggerText = (run: EvalRun) =>
  run.trigger === 'playground'
    ? 'Playground'
    : run.trigger === 'ci'
      ? 'CI'
      : run.trigger === 'schedule'
        ? 'Schedule'
        : 'Manual'
