import { useQuery, type UseQueryResult } from '@tanstack/react-query'
import {
  getMetricsDashboard,
  getMetricsTimeSeries,
  type MetricsFilter,
} from '@/server/observability'
import type {
  GetMetricsDashboardResponse,
  GetMetricsTimeSeriesResponse,
} from '@everstack/proto/everstack/traces/v1/observability_pb'

const METRICS_DASHBOARD_KEY = ['metrics-dashboard']
const METRICS_TIMESERIES_KEY = ['metrics-timeseries']

export type MetricsFilterOptions = {
  startTime?: string
  endTime?: string
  model?: string
  provider?: string
  environment?: string
  interval?: string
}

function toFilter(opts: MetricsFilterOptions): MetricsFilter {
  return {
    startTime: opts.startTime ? new Date(opts.startTime) : undefined,
    endTime: opts.endTime ? new Date(opts.endTime) : undefined,
    models: opts.model ? [opts.model] : undefined,
    providers: opts.provider ? [opts.provider] : undefined,
    environments: opts.environment ? [opts.environment] : undefined,
  }
}

export function useMetricsDashboard(
  filters: MetricsFilterOptions = {},
): UseQueryResult<GetMetricsDashboardResponse, Error> {
  return useQuery({
    queryKey: [...METRICS_DASHBOARD_KEY, filters],
    queryFn: () => getMetricsDashboard(toFilter(filters)),
    refetchOnWindowFocus: false,
    staleTime: 30_000,
    refetchInterval: 60_000,
  })
}

export function useMetricsTimeSeries(
  filters: MetricsFilterOptions = {},
): UseQueryResult<GetMetricsTimeSeriesResponse, Error> {
  return useQuery({
    queryKey: [...METRICS_TIMESERIES_KEY, filters],
    queryFn: () =>
      getMetricsTimeSeries({
        filter: toFilter(filters),
        granularity: filters.interval ?? 'hour',
      }),
    refetchOnWindowFocus: false,
    staleTime: 30_000,
    refetchInterval: 60_000,
  })
}

export function useMetricsDimensionOptions(
  filters: MetricsFilterOptions = {},
  groupBy: 'model' | 'provider',
): UseQueryResult<GetMetricsTimeSeriesResponse, Error> {
  return useQuery({
    queryKey: [
      ...METRICS_TIMESERIES_KEY,
      'dimension-options',
      groupBy,
      filters,
    ],
    queryFn: () =>
      getMetricsTimeSeries({
        filter: toFilter(filters),
        granularity: filters.interval ?? 'hour',
        groupBy,
        metric: 'request_count',
      }),
    refetchOnWindowFocus: false,
    staleTime: 300_000,
    refetchInterval: 300_000,
  })
}
