import type { SamplingEvalRule } from '@/server/evals'
import type { ScoreConfig } from '@/server/datasets'
import { automatic, countLabel, type Outcome } from './outcomes'

export function trafficScorer(scorer: ScoreConfig) {
  const requiresReference = [
    'builtin_exact_match',
    'builtin_levenshtein',
    'builtin_tool_correctness',
    'builtin_tool_correctness_ordered',
  ]
  return (
    automatic(scorer) &&
    !requiresReference.includes(scorer.dataType.toLowerCase())
  )
}

export function liveOutcome(r: SamplingEvalRule): Outcome {
  if (r.running) return { label: 'Sampling', tone: 'active', attention: false }
  if (!r.enabled) return { label: 'Paused', tone: 'muted', attention: false }
  if (r.lastRunError) return { label: 'Failed', tone: 'bad', attention: true }
  if (!r.intervalSeconds)
    return { label: 'On demand', tone: 'normal', attention: false }
  return { label: 'Active', tone: 'active', attention: false }
}

export function durationLabel(seconds: number) {
  if (seconds % 86400 === 0) return countLabel(seconds / 86400, 'day')
  if (seconds % 3600 === 0) return countLabel(seconds / 3600, 'hour')
  if (seconds % 60 === 0) return countLabel(seconds / 60, 'minute')
  return countLabel(seconds, 'second')
}

export const filterKeys = [
  'environment',
  'model',
  'provider',
  'user_id',
  'session_id',
  'thread_id',
  'tags',
  'metadata',
] as const
export type TrafficFilterKey = (typeof filterKeys)[number]
export type TrafficFilters = Record<TrafficFilterKey, string>
export const filterLabels: Record<TrafficFilterKey, string> = {
  environment: 'Environment',
  model: 'Model',
  provider: 'Provider',
  user_id: 'User ID',
  session_id: 'Session ID',
  thread_id: 'Thread ID',
  tags: 'Tags',
  metadata: 'Metadata',
}
const multiple = (key: TrafficFilterKey) => key === 'tags' || key === 'metadata'

export function readFilters(f: SamplingEvalRule['filterPredicate'] = {}) {
  const out = {} as TrafficFilters
  for (const key of filterKeys) {
    const v = f[key]
    out[key] = Array.isArray(v) ? v.join('\n') : typeof v === 'string' ? v : ''
  }
  return out
}

export function toFilter(f: TrafficFilters) {
  const filter: Record<string, string | string[]> = {}
  for (const key of filterKeys) {
    const text = f[key].trim()
    if (!text) continue
    filter[key] = multiple(key)
      ? text
          .split(/\r?\n/)
          .map((s) => s.trim())
          .filter(Boolean)
      : text
  }
  return filter
}

export function describeFilters(f: SamplingEvalRule['filterPredicate'] = {}) {
  return (
    Object.entries(f)
      .map(
        ([k, v]) =>
          `${filterLabels[k as TrafficFilterKey] ?? k} ${Array.isArray(v) ? v.join(', ') : String(v)}`,
      )
      .join(' · ') || 'All traces with a response'
  )
}

export function frequency(r: SamplingEvalRule) {
  const rate = (r.sampleRate * 100).toLocaleString(undefined, {
    maximumFractionDigits: 5,
  })
  return `${rate}% · ${r.intervalSeconds ? `Every ${durationLabel(r.intervalSeconds)}` : 'On demand'}`
}
