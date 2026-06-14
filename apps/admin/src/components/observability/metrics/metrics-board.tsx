import { useMemo } from 'react'
import { useNavigate } from '@tanstack/react-router'
import type {
  GetMetricsBreakdownResponse,
  GetMetricsDashboardResponse,
  GetMetricsTimeSeriesResponse,
} from '@everstack/proto/everstack/traces/v1/observability_pb'
import { KpiChartCard } from './kpi-chart-card'
import { TopNCard } from './top-n-card'
import {
  BOARD_COLORS,
  formatCompactNumber,
  formatLatency,
  formatPercentRatio,
  formatUsd,
  seriesToPoints,
  windowMsFromGranularity,
} from './format'

export type MetricsBoardFilters = {
  startTime?: string
  endTime?: string
  environment?: string
  interval?: string
}

export type BoardGraphKey =
  | 'requests'
  | 'errors'
  | 'errorRate'
  | 'cost'
  | 'modelsByErrors'
  | 'modelsByRequests'
  | 'tracesByRequests'
  | 'ttftP50'
  | 'ttftP95'

export const BOARD_GRAPHS: Array<{ key: BoardGraphKey; label: string }> = [
  { key: 'requests', label: 'Requests' },
  { key: 'errors', label: 'Errors' },
  { key: 'errorRate', label: 'Error rate' },
  { key: 'cost', label: 'Cost' },
  { key: 'modelsByErrors', label: 'Models by errors' },
  { key: 'modelsByRequests', label: 'Models by requests' },
  { key: 'tracesByRequests', label: 'Traces by requests' },
  { key: 'ttftP50', label: 'TTFT p50' },
  { key: 'ttftP95', label: 'TTFT p95' },
]

export function MetricsBoard({
  dashboardResp,
  timeseriesResp,
  ttftResp,
  topModelsByErrors,
  topModelsByRequests,
  topTracesByRequests,
  filters,
  compare,
  visibleGraphs,
}: {
  dashboardResp?: GetMetricsDashboardResponse
  timeseriesResp?: GetMetricsTimeSeriesResponse
  ttftResp?: GetMetricsTimeSeriesResponse
  topModelsByErrors?: GetMetricsBreakdownResponse
  topModelsByRequests?: GetMetricsBreakdownResponse
  topTracesByRequests?: GetMetricsBreakdownResponse
  filters: MetricsBoardFilters
  compare: boolean
  visibleGraphs: Record<BoardGraphKey, boolean>
}) {
  const navigate = useNavigate()
  const dashboard = dashboardResp?.dashboard
  const deltas = dashboardResp?.deltas
  const timeFmt = filters.interval === 'day' ? 'MMM D' : 'MMM D HH:mm'
  const previousStart = useMemo(() => {
    if (!filters.startTime || !filters.endTime) return undefined
    const start = new Date(filters.startTime).getTime()
    const end = new Date(filters.endTime).getTime()
    return new Date(start - (end - start)).toISOString()
  }, [filters.startTime, filters.endTime])

  const series = timeseriesResp?.series ?? []
  const previousSeries = timeseriesResp?.previousSeries ?? []
  const ttftSeries = ttftResp?.series ?? []
  const previousTtftSeries = ttftResp?.previousSeries ?? []

  const requestData = seriesToPoints(series, 'request_count')
  const previousRequestData = seriesToPoints(previousSeries, 'request_count')
  const errorData = seriesToPoints(series, 'error_count')
  const previousErrorData = seriesToPoints(previousSeries, 'error_count')
  const errorRateData = seriesToPoints(series, 'error_rate')
  const previousErrorRateData = seriesToPoints(previousSeries, 'error_rate')
  const costData = seriesToPoints(series, 'total_cost')
  const previousCostData = seriesToPoints(previousSeries, 'total_cost')
  const ttftP50Data = seriesToPoints(ttftSeries, 'ttft_p50')
  const previousTtftP50Data = seriesToPoints(previousTtftSeries, 'ttft_p50')
  const ttftP95Data = seriesToPoints(ttftSeries, 'ttft_p95')
  const previousTtftP95Data = seriesToPoints(previousTtftSeries, 'ttft_p95')

  const openTraces = (params: Record<string, string | undefined>) => {
    navigate({
      to: '/observability/traces',
      search: {
        live: 'false',
        range: 'custom',
        from: filters.startTime,
        to: filters.endTime,
        environment: filters.environment,
        ...params,
      },
    })
  }

  const openErrorBucket = (timestamp: number) => {
    const bucketMs = windowMsFromGranularity(filters.interval ?? 'hour')
    openTraces({
      statusCode: 'ERROR',
      from: new Date(timestamp).toISOString(),
      to: new Date(timestamp + bucketMs).toISOString(),
    })
  }

  return (
    <div className="p-3 space-y-3">
      {visibleGraphs.requests && (
        <KpiChartCard
          title="Requests"
          value={formatCompactNumber(Number(dashboard?.totalRequests ?? 0))}
          delta={compare ? deltas?.requests : undefined}
          data={requestData}
          previousData={previousRequestData}
          color={BOARD_COLORS.requests}
          large
          height={252}
          timeFmt={timeFmt}
          currentStart={filters.startTime}
          previousStart={previousStart}
          yFormatter={formatCompactNumber}
          tooltipFormatter={formatCompactNumber}
        />
      )}

      <div className="grid grid-cols-1 gap-3 xl:grid-cols-4">
        {visibleGraphs.errors && (
          <KpiChartCard
            title="Errors"
            value={formatCompactNumber(Number(dashboard?.totalErrors ?? 0))}
            delta={compare ? deltas?.errors : undefined}
            data={errorData}
            previousData={previousErrorData}
            color={BOARD_COLORS.errors}
            timeFmt={timeFmt}
            currentStart={filters.startTime}
            previousStart={previousStart}
            yFormatter={formatCompactNumber}
            tooltipFormatter={formatCompactNumber}
            onPointClick={openErrorBucket}
          />
        )}
        {visibleGraphs.errorRate && (
          <KpiChartCard
            title="Error rate"
            value={formatPercentRatio(dashboard?.errorRate ?? 0)}
            delta={compare ? deltas?.errorRate : undefined}
            data={errorRateData}
            previousData={previousErrorRateData}
            color={BOARD_COLORS.errorRate}
            timeFmt={timeFmt}
            currentStart={filters.startTime}
            previousStart={previousStart}
            yFormatter={formatPercentRatio}
            tooltipFormatter={formatPercentRatio}
            onPointClick={openErrorBucket}
          />
        )}
        {visibleGraphs.cost && (
          <KpiChartCard
            title="Cost"
            value={formatUsd(dashboard?.totalCost ?? 0)}
            delta={compare ? deltas?.cost : undefined}
            data={costData}
            previousData={previousCostData}
            color={BOARD_COLORS.cost}
            timeFmt={timeFmt}
            currentStart={filters.startTime}
            previousStart={previousStart}
            yFormatter={formatUsd}
            tooltipFormatter={formatUsd}
          />
        )}
        {visibleGraphs.modelsByErrors && (
          <TopNCard
            title="Top models by errors"
            rows={topModelsByErrors?.rows ?? []}
            totalGroups={topModelsByErrors?.totalGroups}
            compare={compare}
            valueFormatter={formatCompactNumber}
            onRowClick={(key) =>
              openTraces({ query: key, statusCode: 'ERROR' })
            }
          />
        )}
      </div>

      <div className="grid grid-cols-1 gap-3 xl:grid-cols-4">
        {visibleGraphs.modelsByRequests && (
          <TopNCard
            title="Top models by requests"
            rows={topModelsByRequests?.rows ?? []}
            totalGroups={topModelsByRequests?.totalGroups}
            compare={compare}
            valueFormatter={formatCompactNumber}
            onRowClick={(key) => openTraces({ query: key })}
          />
        )}
        {visibleGraphs.tracesByRequests && (
          <TopNCard
            title="Top traces by requests"
            rows={topTracesByRequests?.rows ?? []}
            totalGroups={topTracesByRequests?.totalGroups}
            compare={compare}
            valueFormatter={formatCompactNumber}
            onRowClick={(key) => openTraces({ query: key })}
          />
        )}
        {visibleGraphs.ttftP50 && (
          <KpiChartCard
            title="TTFT p50"
            value={formatLatency(dashboard?.ttftP50Ms ?? 0)}
            delta={compare ? deltas?.ttftP50 : undefined}
            data={ttftP50Data}
            previousData={previousTtftP50Data}
            color={BOARD_COLORS.ttftP50}
            timeFmt={timeFmt}
            currentStart={filters.startTime}
            previousStart={previousStart}
            yFormatter={formatLatency}
            tooltipFormatter={formatLatency}
          />
        )}
        {visibleGraphs.ttftP95 && (
          <KpiChartCard
            title="TTFT p95"
            value={formatLatency(dashboard?.ttftP95Ms ?? 0)}
            delta={compare ? deltas?.ttftP95 : undefined}
            data={ttftP95Data}
            previousData={previousTtftP95Data}
            color={BOARD_COLORS.ttftP95}
            timeFmt={timeFmt}
            currentStart={filters.startTime}
            previousStart={previousStart}
            yFormatter={formatLatency}
            tooltipFormatter={formatLatency}
          />
        )}
      </div>
    </div>
  )
}
