import { useCallback } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import {
  getOutcomeDashboard,
  getOutcomeTimeSeries,
  type MetricsFilter,
} from '@/server/observability'
import type {
  GetOutcomeDashboardResponse,
  GetOutcomeTimeSeriesResponse,
} from '@everstack/proto/everstack/traces/v1/observability_pb'
import { useMetricsClock } from '@/hooks/observability/use-metrics'
import type { SeriesResponseLike } from '@/components/observability/metrics/series-model'
import { previousWindow } from '@/components/observability/outcomes/window'

/** Every outcome query key starts with "outcome-" so Refresh can find them all. */
const OUTCOME_DASHBOARD_KEY = 'outcome-dashboard'
const OUTCOME_SUMMARY_KEY = 'outcome-summary'
const OUTCOME_SERIES_KEY = 'outcome-series'

export type OutcomeFilterOptions = {
  startTime?: string
  endTime?: string
  agentId?: string
  groupBy?: string[]
}

function toFilter(start?: string, end?: string): MetricsFilter {
  return {
    startTime: start ? new Date(start) : undefined,
    endTime: end ? new Date(end) : undefined,
  }
}

/** The raw dashboard for one window. The Metrics page reads its verdict rates. */
export function useOutcomeDashboard(filters: OutcomeFilterOptions = {}) {
  return useQuery({
    queryKey: [OUTCOME_DASHBOARD_KEY, filters],
    queryFn: () =>
      getOutcomeDashboard({
        filter: toFilter(filters.startTime, filters.endTime),
        agentId: filters.agentId,
        groupBy: filters.groupBy,
      }),
    refetchOnWindowFocus: false,
    staleTime: 30_000,
  })
}

export type OutcomeWindow = { start: string; end: string }

export type OutcomeSummary = {
  /** The window this data was computed for, which may trail the page clock. */
  window: OutcomeWindow
  current: GetOutcomeDashboardResponse
  previous: GetOutcomeDashboardResponse
}

/**
 * While the window steps forward, the last answer stays on screen. A change
 * of agent is a different question, so its old answer is not shown.
 */
function keepForSameAgent<T>(agentKey: string) {
  return (prev: T | undefined, prevQuery: { queryKey: readonly unknown[] } | undefined) =>
    prevQuery && prevQuery.queryKey[1] === agentKey ? prev : undefined
}

/**
 * The dashboard for the window and for the period right before it, fetched
 * together so a comparison never mixes two clock ticks.
 */
export function useOutcomeSummary(window: OutcomeWindow, agentId: string | undefined) {
  const agentKey = agentId ?? ''
  return useQuery({
    queryKey: [OUTCOME_SUMMARY_KEY, agentKey, window.start, window.end],
    queryFn: async (): Promise<OutcomeSummary> => {
      const prev = previousWindow(window)
      const [current, previous] = await Promise.all([
        getOutcomeDashboard({ filter: toFilter(window.start, window.end), agentId }),
        getOutcomeDashboard({ filter: toFilter(prev.start, prev.end), agentId }),
      ])
      return { window, current, previous }
    },
    placeholderData: keepForSameAgent<OutcomeSummary>(agentKey),
    refetchOnWindowFocus: false,
    staleTime: 30_000,
  })
}

export type OutcomeSeriesRequest = {
  scoreName: string
  aggregation: 'rate_true' | 'avg'
  granularity: string
  /** Also fetch the previous period, for the overlay. */
  compare: boolean
}

export type OutcomeSeries = {
  window: OutcomeWindow
  /** Shaped for seriesModel; the server never zero-fills score buckets. */
  response: SeriesResponseLike
}

function seriesOf(resp: GetOutcomeTimeSeriesResponse | null): SeriesResponseLike['series'] {
  return (resp?.series ?? []).map((s) => ({
    metricName: s.metricName,
    buckets: s.buckets.map((b) => ({ timestamp: b.timestamp, value: b.value })),
  }))
}

export function useOutcomeSeries(
  window: OutcomeWindow,
  agentId: string | undefined,
  req: OutcomeSeriesRequest,
) {
  const agentKey = agentId ?? ''
  return useQuery({
    queryKey: [
      OUTCOME_SERIES_KEY,
      agentKey,
      window.start,
      window.end,
      req.scoreName,
      req.aggregation,
      req.granularity,
      req.compare,
    ],
    queryFn: async (): Promise<OutcomeSeries> => {
      const fetchWindow = (w: OutcomeWindow) =>
        getOutcomeTimeSeries({
          filter: toFilter(w.start, w.end),
          scoreName: req.scoreName,
          aggregation: req.aggregation,
          granularity: req.granularity,
          agentId,
        })
      const [current, previous] = await Promise.all([
        fetchWindow(window),
        req.compare ? fetchWindow(previousWindow(window)) : Promise.resolve(null),
      ])
      return {
        window,
        response: {
          series: seriesOf(current),
          previousSeries: seriesOf(previous),
          granularity: req.granularity,
          zeroFilled: false,
        },
      }
    },
    enabled: !!req.scoreName,
    placeholderData: keepForSameAgent<OutcomeSeries>(agentKey),
    refetchOnWindowFocus: false,
    staleTime: 30_000,
  })
}

/**
 * The Metrics page clock (live-advancing, half-open windows), with a Refresh
 * that also refetches every outcome query.
 */
export function useOutcomesClock(live: boolean, stepMs: number): { now: number; refresh: () => void } {
  const queryClient = useQueryClient()
  const clock = useMetricsClock(live, stepMs)
  const { refresh: refreshMetrics } = clock
  const refresh = useCallback(() => {
    refreshMetrics()
    void queryClient.invalidateQueries({
      predicate: (query) =>
        typeof query.queryKey[0] === 'string' && query.queryKey[0].startsWith('outcome-'),
    })
  }, [queryClient, refreshMetrics])
  return { now: clock.now, refresh }
}
