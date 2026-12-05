/**
 * Time buckets and links for the Outcomes page. The outcome time series
 * handler (outcome_timeseries.go) knows fewer bucket sizes than the metrics
 * engine and does not coarsen or report what it used; any other name is
 * bucketed hourly. So the page only ever asks for sizes it knows, and builds
 * its chart axis from the same size.
 */
import { granularityMs, type Granularity } from '../metrics/buckets'
import { serializeEsql, type EsqlNode } from '@/utils/esql'

export const OUTCOME_GRANULARITIES = ['minute', '5minute', 'hour', '6hour', 'day'] as const
export type OutcomeGranularity = (typeof OUTCOME_GRANULARITIES)[number] & Granularity

const MIN_BUCKETS = 4
const MAX_BUCKETS = 750

const HOUR = 3_600_000
const DAY = 24 * HOUR

export function isOutcomeGranularity(v: string | undefined): v is OutcomeGranularity {
  return !!v && (OUTCOME_GRANULARITIES as readonly string[]).includes(v)
}

/** 1h and less by minute, up to 12h by 5 minutes, up to 7d hourly, longer by 6 hours. */
export function defaultOutcomeGranularity(windowMs: number): OutcomeGranularity {
  if (windowMs <= HOUR) return 'minute'
  if (windowMs <= 12 * HOUR) return '5minute'
  if (windowMs <= 7 * DAY) return 'hour'
  return '6hour'
}

export function allowedOutcomeGranularities(windowMs: number): OutcomeGranularity[] {
  const fallback = defaultOutcomeGranularity(windowMs)
  return OUTCOME_GRANULARITIES.filter((g) => {
    if (g === fallback) return true
    const n = Math.floor(windowMs / granularityMs(g))
    return n >= MIN_BUCKETS && n <= MAX_BUCKETS
  })
}

export function resolveOutcomeGranularity(
  requested: string | undefined,
  windowMs: number,
): OutcomeGranularity {
  if (isOutcomeGranularity(requested) && allowedOutcomeGranularities(windowMs).includes(requested)) {
    return requested
  }
  return defaultOutcomeGranularity(windowMs)
}

/** The window right before this one, of the same length. */
export function previousWindow(w: { start: string; end: string }): { start: string; end: string } {
  const start = Date.parse(w.start)
  const len = Date.parse(w.end) - start
  return { start: new Date(start - len).toISOString(), end: new Date(start).toISOString() }
}

/**
 * Search params for the Traces page: agent runs in the window, narrowed to
 * one agent by name when the agent id resolves to one. Scores are keyed by
 * agent id but spans carry agent.name, so an unresolved id cannot be
 * filtered on. Built from scratch: none of this page's own params (its
 * explorer search in particular) may leak into the Traces query.
 */
export function tracesSearch({
  start,
  end,
  agentName,
}: {
  start: string
  end: string
  agentName?: string
}): { live: 'false'; range: 'custom'; from: string; to: string; q: string } {
  const nodes: EsqlNode[] = [{ kind: 'predicate', scope: 'any', field: 'has', op: ':', value: 'agent' }]
  if (agentName) {
    nodes.push({ kind: 'predicate', scope: 'any', field: 'agent', op: ':', value: agentName })
  }
  return { live: 'false', range: 'custom', from: start, to: end, q: serializeEsql({ nodes }) }
}
