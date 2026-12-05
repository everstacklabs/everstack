import { useCallback, useEffect, useState } from 'react'
import {
  keepPreviousData,
  queryOptions,
  useQueries,
  useQuery,
  useQueryClient,
  type UseQueryResult,
} from '@tanstack/react-query'
import {
  getMetricsDashboard,
  getMetricsTimeSeries,
  getMetricsBreakdown,
  getMetricsTable,
  type MetricsFilter,
} from '@/server/observability'
import type {
  GetMetricsBreakdownResponse,
  GetMetricsDashboardResponse,
  GetMetricsTableResponse,
  GetMetricsTimeSeriesResponse,
} from '@everstack/proto/everstack/traces/v1/observability_pb'
import { floorToMinute } from '@/components/observability/metrics/time-window'

/** Every metrics query key starts with "metrics-" so Refresh can find them all. */
const METRICS_DASHBOARD_KEY = 'metrics-dashboard'
const METRICS_TIMESERIES_KEY = 'metrics-timeseries'
const METRICS_BREAKDOWN_KEY = 'metrics-breakdown'
const METRICS_TABLE_KEY = 'metrics-table'
const METRICS_OPTIONS_KEY = 'metrics-options'

export type MetricsFilterOptions = {
  startTime?: string
  endTime?: string
  model?: string
  provider?: string
  environment?: string
  interval?: string
  compare?: boolean
}

/** The filters every metrics widget on the page shares. */
export type MetricsQueryFilters = {
  startTime: string
  endTime: string
  model?: string
  provider?: string
  environment?: string
  /** Request kind (gateway, agent, workflow, ...); undefined means all. */
  kind?: string
  compare: boolean
}

/**
 * A response together with the window it was computed for. With
 * keepPreviousData a widget can hold data from the previous window for a
 * moment, so bucket lists and per-minute rates must come from this window,
 * not from the page's current one.
 */
export type Windowed<T> = {
  response: T
  window: { start: string; end: string }
}

function toFilter(opts: MetricsFilterOptions | MetricsQueryFilters): MetricsFilter {
  return {
    startTime: opts.startTime ? new Date(opts.startTime) : undefined,
    endTime: opts.endTime ? new Date(opts.endTime) : undefined,
    models: opts.model ? [opts.model] : undefined,
    providers: opts.provider ? [opts.provider] : undefined,
    environments: opts.environment ? [opts.environment] : undefined,
    kinds: 'kind' in opts && opts.kind ? [opts.kind] : undefined,
  }
}

/** Key-stable copy: undefined fields dropped so equal filters hash equally. */
function keyFilters(f: MetricsQueryFilters, compare: boolean) {
  return {
    startTime: f.startTime,
    endTime: f.endTime,
    model: f.model ?? null,
    provider: f.provider ?? null,
    environment: f.environment ?? null,
    kind: f.kind ?? null,
    compare,
  }
}

const COMMON = {
  refetchOnWindowFocus: false,
  staleTime: 30_000,
  placeholderData: keepPreviousData,
} as const

/**
 * Headline numbers always carry their previous-period delta, so the dashboard
 * is always asked for the previous window; the page's compare switch only
 * adds overlays to charts and tables. One cache entry serves both states.
 */
export function metricsDashboardQuery(filters: MetricsQueryFilters) {
  const kf = keyFilters(filters, true)
  return queryOptions({
    queryKey: [METRICS_DASHBOARD_KEY, kf],
    queryFn: async (): Promise<Windowed<GetMetricsDashboardResponse>> => ({
      response: await getMetricsDashboard(toFilter(filters), kf.compare),
      window: { start: filters.startTime, end: filters.endTime },
    }),
    ...COMMON,
  })
}

export function useMetricsDashboard(filters: MetricsQueryFilters) {
  return useQuery(metricsDashboardQuery(filters))
}

export type SeriesRequest = {
  metric: string
  groupBy?: string
  granularity: string
  /** Groups as their own series; 0 means the server default. */
  limit?: number
  /** Ask for the previous period too (only honoured when filters.compare). */
  compare?: boolean
}

export function metricSeriesQuery(filters: MetricsQueryFilters, req: SeriesRequest) {
  const groupBy = req.groupBy ?? ''
  const limit = groupBy ? (req.limit ?? 0) : 0
  const compare = filters.compare && (req.compare ?? false)
  return queryOptions({
    queryKey: [
      METRICS_TIMESERIES_KEY,
      req.metric,
      groupBy,
      limit,
      req.granularity,
      keyFilters(filters, compare),
    ],
    queryFn: async (): Promise<Windowed<GetMetricsTimeSeriesResponse>> => ({
      response: await getMetricsTimeSeries({
        filter: toFilter(filters),
        metric: req.metric,
        groupBy,
        granularity: req.granularity,
        compare,
        limit,
      }),
      window: { start: filters.startTime, end: filters.endTime },
    }),
    ...COMMON,
  })
}

export function useMetricSeries(filters: MetricsQueryFilters, req: SeriesRequest) {
  return useQuery(metricSeriesQuery(filters, req))
}

export function useMetricSeriesList(filters: MetricsQueryFilters, reqs: SeriesRequest[]) {
  return useQueries({ queries: reqs.map((r) => metricSeriesQuery(filters, r)) })
}

export function useMetricsBreakdown(
  filters: MetricsQueryFilters,
  metric: string,
  groupBy: string,
  limit = 5,
): UseQueryResult<GetMetricsBreakdownResponse, Error> {
  const kf = keyFilters(filters, filters.compare)
  return useQuery({
    queryKey: [METRICS_BREAKDOWN_KEY, metric, groupBy, limit, kf],
    queryFn: () =>
      getMetricsBreakdown({
        filter: toFilter(filters),
        metric,
        groupBy,
        limit,
        compare: kf.compare,
      }),
    ...COMMON,
  })
}

export type TableRequest = {
  groupBy: string
  metrics: string[]
  sortBy: string
  ascending: boolean
  limit: number
}

export function useMetricsTable(
  filters: MetricsQueryFilters,
  req: TableRequest,
): UseQueryResult<GetMetricsTableResponse, Error> {
  const kf = keyFilters(filters, filters.compare)
  return useQuery({
    queryKey: [
      METRICS_TABLE_KEY,
      req.groupBy,
      req.metrics.join(','),
      req.sortBy,
      req.ascending,
      req.limit,
      kf,
    ],
    queryFn: () =>
      getMetricsTable({
        filter: toFilter(filters),
        groupBy: req.groupBy,
        metrics: req.metrics,
        sortBy: req.sortBy,
        ascending: req.ascending,
        limit: req.limit,
        compare: kf.compare,
      }),
    ...COMMON,
  })
}

/**
 * Values of a dimension for a filter dropdown. The caller passes filters
 * without the dimension's own field, or the list would shrink to the one
 * selected value.
 */
export function useDimensionValues(
  filters: Omit<MetricsQueryFilters, 'compare'>,
  groupBy: 'model' | 'provider' | 'environment',
): UseQueryResult<string[], Error> {
  const kf = keyFilters({ ...filters, compare: false }, false)
  return useQuery({
    queryKey: [METRICS_OPTIONS_KEY, groupBy, kf],
    queryFn: () =>
      getMetricsBreakdown({
        filter: toFilter(filters),
        metric: 'request_count',
        groupBy,
        limit: 50,
        compare: false,
      }),
    select: (resp) =>
      resp.rows
        .map((r) => r.key)
        .filter((k) => k && k !== 'unknown')
        .sort(),
    refetchOnWindowFocus: false,
    staleTime: 300_000,
    placeholderData: keepPreviousData,
  })
}

/**
 * Model or provider names seen in the window, as grouped series. Kept for
 * callers outside the metrics page; the "other" roll-up is not a real value.
 */
export function useMetricsDimensionOptions(
  filters: MetricsFilterOptions = {},
  groupBy: 'model' | 'provider',
): UseQueryResult<GetMetricsTimeSeriesResponse, Error> {
  return useQuery({
    queryKey: [METRICS_OPTIONS_KEY, 'dimension-series', groupBy, filters],
    queryFn: () =>
      getMetricsTimeSeries({
        filter: toFilter(filters),
        granularity: filters.interval ?? 'hour',
        groupBy,
        metric: 'request_count',
        limit: 25,
      }),
    select: (resp) => ({
      ...resp,
      series: resp.series.filter((s) => s.metricName !== 'other'),
    }),
    refetchOnWindowFocus: false,
    staleTime: 300_000,
    refetchInterval: 300_000,
  })
}

/**
 * "Now" for relative windows. While `live` it advances in steps of `stepMs`
 * (see liveStepMs), so the queries derived from it move with the clock
 * instead of re-asking for the window the page opened with, without
 * re-running every query each minute on a long range. `refresh` jumps to the
 * current minute and refetches everything on the page.
 */
export function useMetricsClock(live: boolean, stepMs: number): { now: number; refresh: () => void } {
  const queryClient = useQueryClient()
  const [now, setNow] = useState(() => floorToMinute(Date.now()))

  useEffect(() => {
    if (!live) return
    const tick = () =>
      setNow((prev) => {
        const next = Math.floor(Date.now() / stepMs) * stepMs
        // Never step back behind a manual refresh.
        return next > prev ? next : prev
      })
    tick()
    const id = window.setInterval(tick, 15_000)
    return () => window.clearInterval(id)
  }, [live, stepMs])

  const refresh = useCallback(() => {
    setNow(floorToMinute(Date.now()))
    void queryClient.invalidateQueries({
      // outcome- covers the outcome reads the Metrics page also shows (the
      // win-rate tile); they no longer poll on their own.
      predicate: (query) =>
        typeof query.queryKey[0] === 'string' &&
        (query.queryKey[0].startsWith('metrics-') || query.queryKey[0].startsWith('outcome-')),
    })
  }, [queryClient])

  return { now, refresh }
}
