/**
 * Headline numbers read from the GetMetricsDashboard message. Every tile and
 * KPI value comes from here, never from summing chart series, so tiles agree
 * with each other and with the Traces list.
 */
import type { MetricsDashboard } from '@everstack/proto/everstack/traces/v1/observability_pb'
import { tracePrice, type CostRecord } from '@/utils/trace-price'
import { deltaBadge } from './delta'
import { METRICS, isMetricId, type MetricId, type Unit } from './catalog'

export type DerivedStatId = 'requests_per_min' | 'cost_per_1k_tokens' | 'cache_share'
export type StatId = MetricId | DerivedStatId

export type StatDef = {
  label: string
  unit: Unit
  lowerIsBetter: boolean | null
  definition: string
}

const DERIVED: Record<DerivedStatId, StatDef> = {
  requests_per_min: {
    label: 'Requests/min',
    unit: 'count',
    lowerIsBetter: null,
    definition:
      'Requests divided by the minutes in the window. Counts requests: one per trace (a gateway API call, an agent run, a workflow run or an SDK trace).',
  },
  cost_per_1k_tokens: {
    label: 'Cost per 1K tokens',
    unit: 'usd',
    lowerIsBetter: true,
    definition:
      'Estimated cost per thousand reported tokens, available when all measured model calls have a price.',
  },
  cache_share: {
    label: 'Prompt cache share',
    unit: 'percent',
    lowerIsBetter: false,
    definition:
      "Share of input tokens served from the provider's prompt cache: cached tokens divided by input tokens. Counts requests: one per trace.",
  },
}

export function isStatId(id: string): id is StatId {
  return Object.prototype.hasOwnProperty.call(DERIVED, id) || isMetricId(id)
}

export function statDef(id: StatId): StatDef {
  if (id in DERIVED) return DERIVED[id as DerivedStatId]
  const m = METRICS[id as MetricId]
  return { label: m.label, unit: m.unit, lowerIsBetter: m.lowerIsBetter, definition: m.definition }
}

type Dashboard = CostRecord & Pick<
  MetricsDashboard,
  | 'totalRequests'
  | 'totalErrors'
  | 'errorRate'
  | 'avgLatencyMs'
  | 'p50LatencyMs'
  | 'p95LatencyMs'
  | 'p99LatencyMs'
  | 'totalTokens'
  | 'totalInputTokens'
  | 'totalOutputTokens'
  | 'totalCachedTokens'
  | 'totalReasoningTokens'
  | 'activeUsers'
  | 'activeSessions'
  | 'totalAgentTurns'
  | 'avgAgentTurnMs'
  | 'totalLlmCalls'
  | 'totalLlmErrors'
  | 'llmErrorRate'
  | 'llmP50LatencyMs'
  | 'llmP95LatencyMs'
  | 'ttftSamples'
  | 'ttftP50Ms'
  | 'ttftP95Ms'
  | 'outputTokensPerSec'
>

/**
 * The value of a stat, null when the window has no samples for it (a latency
 * over zero requests is not 0 ms), or undefined when the dashboard does not
 * report it at all.
 */
export function readStat(
  id: StatId,
  d: Dashboard | undefined,
  windowMinutes: number,
): number | null | undefined {
  if (!d) return undefined
  const requests = Number(d.totalRequests)
  const llmCalls = Number(d.totalLlmCalls)
  const overRequests = (v: number) => (requests > 0 ? v : null)
  const overLlmCalls = (v: number) => (llmCalls > 0 ? v : null)
  const tokens = Number(d.totalTokens)
  switch (id) {
    case 'request_count':
      return requests
    case 'error_count':
      return Number(d.totalErrors)
    case 'error_rate':
      return overRequests(d.errorRate)
    case 'avg_latency_ms':
      return overRequests(d.avgLatencyMs)
    case 'p50_latency_ms':
      return overRequests(d.p50LatencyMs)
    case 'p95_latency_ms':
      return overRequests(d.p95LatencyMs)
    case 'p99_latency_ms':
      return overRequests(d.p99LatencyMs)
    case 'total_cost':
      return tracePrice(d).amount ?? null
    case 'cost_per_request':
      return requests > 0 && tracePrice(d).status === 'priced' ? d.totalCost / requests : null
    case 'total_tokens':
      return tokens
    case 'input_tokens':
      return Number(d.totalInputTokens)
    case 'output_tokens':
      return Number(d.totalOutputTokens)
    case 'cached_tokens':
      return Number(d.totalCachedTokens)
    case 'reasoning_tokens':
      return Number(d.totalReasoningTokens)
    case 'tokens_per_request':
      return requests > 0 ? tokens / requests : null
    case 'active_users':
      return Number(d.activeUsers)
    case 'active_sessions':
      return Number(d.activeSessions)
    case 'agent_turn_count':
      return Number(d.totalAgentTurns)
    case 'avg_agent_turn_ms':
      return Number(d.totalAgentTurns) > 0 ? d.avgAgentTurnMs : null
    case 'llm_call_count':
      return llmCalls
    case 'llm_error_count':
      return Number(d.totalLlmErrors)
    case 'llm_error_rate':
      return overLlmCalls(d.llmErrorRate)
    case 'llm_p50_latency_ms':
      return overLlmCalls(d.llmP50LatencyMs)
    case 'llm_p95_latency_ms':
      return overLlmCalls(d.llmP95LatencyMs)
    case 'ttft_p50':
      return Number(d.ttftSamples) > 0 ? d.ttftP50Ms : null
    case 'ttft_p95':
      return Number(d.ttftSamples) > 0 ? d.ttftP95Ms : null
    case 'output_tokens_per_sec':
      // The server reports 0 when no call reported output tokens.
      return d.outputTokensPerSec > 0 ? d.outputTokensPerSec : null
    case 'requests_per_min':
      return windowMinutes > 0 ? requests / windowMinutes : null
    case 'cost_per_1k_tokens':
      return tokens > 0 && tracePrice(d).status === 'priced' ? d.totalCost / (tokens / 1000) : null
    case 'cache_share':
      return cacheShare(d)
    case 'llm_avg_latency_ms':
      return undefined
  }
}

// Both dashboard tile variants use the same comparison and coverage rules.
// Only a complete priced window with a positive baseline supports a change.
export function statSummary(
  id: StatId,
  current: Dashboard | undefined,
  previous: Dashboard | undefined,
  minutes: number,
  placeholder: boolean,
) {
  const def = statDef(id)
  const value = readStat(id, current, minutes)
  const before = readStat(id, previous, minutes)
  const price = def.unit === 'usd' ? tracePrice(current) : undefined
  const comparable = price
    ? price.status === 'priced' && tracePrice(previous).status === 'priced' && before != null && before > 0
    : !!previous || !placeholder
  return {
    value,
    partial: price?.status === 'partial',
    unpriced: price?.status === 'unpriced',
    badge: comparable ? deltaBadge(value, before, def.lowerIsBetter) : null,
  }
}

/** Cached over input tokens; null when nothing was sent, since 0% would claim a cache miss. */
export function cacheShare(d: Pick<Dashboard, 'totalCachedTokens' | 'totalInputTokens'>): number | null {
  const input = Number(d.totalInputTokens)
  if (!(input > 0)) return null
  return Number(d.totalCachedTokens) / input
}
