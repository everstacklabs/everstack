import { useMemo } from 'react'
import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'
import { AlertTriangle, ChevronRight, RefreshCw } from 'lucide-react'
import { ui } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
import { create, timestampFromDate } from '@everstack/client'
import { ListTracesRequestSchema } from '@everstack/proto/everstack/traces/v1/traces_service_pb'
import type { Trace } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { streamTraces } from '@/server/traces'
import { useStreamingQuery } from '@/hooks/use-streaming-query'
import { TIME_RANGE_LABELS, calculateTimeRange } from '@/lib/time-ranges'
import type { TimeRangePreset } from '@/stores/logs-store'
import { safeBigIntToNumber } from '@/utils/trace-formatters'
import { clusterFailures, type FailureRow, type FailureCluster } from '@/utils/failure-clusters'

const {
  Badge,
  Button,
  Card,
  CardContent,
  CardHeader,
  CardTitle,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} = ui

const failuresSearchSchema = z.object({
  range: z
    .enum(Object.keys(TIME_RANGE_LABELS).filter((k) => k !== 'custom') as [string, ...string[]])
    .optional()
    .default('24h'),
})

export const Route = createFileRoute('/observability/failures')({
  component: FailuresPage,
  validateSearch: failuresSearchSchema,
})

/**
 * Map an errored trace to a clusterable failure row. The trace output usually
 * carries the surfaced error text for failed runs; the requested model gives a
 * useful grouping context in lieu of a per-span name at this level.
 */
function traceToFailureRow(trace: Trace): FailureRow {
  return {
    traceId: trace.traceId,
    error: trace.traceOutput || undefined,
    statusMessage: trace.status,
    spanName: trace.requestedModel || trace.provider || undefined,
  }
}

function FailuresPage() {
  const search = Route.useSearch()
  const navigate = Route.useNavigate()
  const timeRange = (search.range || '24h') as TimeRangePreset

  const { from, to } = useMemo(() => {
    const now = new Date()
    now.setSeconds(0, 0)
    const result = calculateTimeRange(timeRange, null)
    return { from: result.from, to: now.toISOString() }
  }, [timeRange])

  const { data: traces = [], isLoading, isFetching, refetch } = useStreamingQuery<Trace>({
    queryKeyPrefix: 'failures',
    from,
    to,
    isLiveMode: false,
    enableInfiniteScroll: false,
    pageSize: 500,
    streamFn: async function* (signal, offset = 0, limit = 500) {
      const request = create(ListTracesRequestSchema, {
        from: timestampFromDate(new Date(from)),
        to: timestampFromDate(new Date(to)),
        limit,
        offset,
        statusCode: 'ERROR',
      })
      for await (const trace of streamTraces(request, { signal })) {
        if (trace) yield trace
      }
    },
    getItemId: (trace) => trace.traceId,
    getItemTimestamp: (trace) => {
      if (!trace.startTime) return 0
      const seconds =
        typeof trace.startTime.seconds === 'bigint'
          ? safeBigIntToNumber(trace.startTime.seconds)
          : Number(trace.startTime.seconds || 0)
      return seconds * 1000
    },
    queryOptions: { staleTime: 30000 },
  })

  const clusters = useMemo(() => {
    const rows = traces.filter((t) => t.status === 'error').map(traceToFailureRow)
    return clusterFailures(rows)
  }, [traces])

  const totalFailures = useMemo(
    () => clusters.reduce((sum, c) => sum + c.count, 0),
    [clusters],
  )

  const openTrace = (traceId: string) =>
    navigate({
      to: '/observability/traces',
      search: (prev) => ({ ...prev, live: 'false', range: timeRange, trace: traceId }),
    })

  return (
    <div className="flex h-full w-full flex-col overflow-hidden">
      <div className="flex-shrink-0 border-b border-brand-main-700 bg-brand-main-900/50 px-3 py-1.5">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex items-center gap-2">
            <AlertTriangle className="h-4 w-4 text-red-400" />
            <span className="text-sm font-medium text-white">Failure Modes</span>
            {totalFailures > 0 && (
              <Badge className="border-red-500/25 bg-red-500/15 text-red-300">
                {totalFailures} failed {totalFailures === 1 ? 'trace' : 'traces'} · {clusters.length}{' '}
                {clusters.length === 1 ? 'mode' : 'modes'}
              </Badge>
            )}
          </div>
          <div className="flex items-center gap-2">
            <Select
              value={timeRange}
              onValueChange={(value) =>
                navigate({ search: (prev) => ({ ...prev, range: value }), replace: true })
              }
            >
              <SelectTrigger className="h-8 w-[160px] border-brand-main-600 bg-brand-main-800/50 text-sm text-white">
                <SelectValue />
              </SelectTrigger>
              <SelectContent className="border-brand-main-600 bg-brand-main-900">
                {Object.entries(TIME_RANGE_LABELS)
                  .filter(([key]) => key !== 'custom')
                  .map(([key, label]) => (
                    <SelectItem
                      key={key}
                      value={key}
                      className="text-sm text-white/70 focus:bg-brand-main-800 focus:text-white"
                    >
                      {label}
                    </SelectItem>
                  ))}
              </SelectContent>
            </Select>
            <Button
              variant="outline"
              className="h-8 w-8 p-0"
              onClick={() => refetch()}
              disabled={isFetching}
            >
              <RefreshCw className={`h-4 w-4 ${isFetching ? 'animate-spin' : ''}`} />
            </Button>
          </div>
        </div>
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto p-3">
        <Card className="mb-3 border-brand-main-600 bg-brand-main-900/50">
          <CardHeader>
            <div className="-mx-2 -mb-4">
              <CardTitle className="text-sm font-medium text-white">
                What is going wrong, grouped
              </CardTitle>
              <div className="mt-1 text-xs text-white/50">
                Failed traces are fingerprinted by their error text (ids, numbers, and paths
                normalized away) and ranked by frequency, so a wall of errors becomes a short list
                of recurring failure modes to fix.
              </div>
            </div>
          </CardHeader>
        </Card>

        {isLoading ? (
          <div className="space-y-2">
            {[...Array(4)].map((_, i) => (
              <div key={i} className="h-20 animate-pulse rounded bg-brand-main-800/40" />
            ))}
          </div>
        ) : clusters.length === 0 ? (
          <div className="flex flex-col items-center justify-center py-16">
            <div className="relative mb-6">
              <div className="absolute inset-0 rounded-full bg-brand-secondary-500/20 blur-xl" />
              <div className="relative rounded-xl border border-brand-main-600 bg-brand-main-800/80 p-4">
                <Iconify.Icon icon="lucide:shield-check" className="size-8 text-brand-secondary-400" />
              </div>
            </div>
            <h3 className="mb-2 text-base font-medium text-white">No failures in this window</h3>
            <p className="max-w-sm text-center text-sm leading-relaxed text-white/50">
              No errored traces were recorded in the selected time range. Failure modes appear here
              automatically when traces start failing.
            </p>
          </div>
        ) : (
          <div className="space-y-2">
            {clusters.map((cluster) => (
              <FailureClusterCard key={cluster.signature} cluster={cluster} onOpenTrace={openTrace} />
            ))}
          </div>
        )}
      </div>
    </div>
  )
}

function FailureClusterCard({
  cluster,
  onOpenTrace,
}: {
  cluster: FailureCluster
  onOpenTrace: (traceId: string) => void
}) {
  return (
    <Card className="border-brand-main-600 bg-brand-main-900/50">
      <CardContent className="space-y-2.5 py-3">
        <div className="flex items-start justify-between gap-3">
          <div className="min-w-0 flex-1">
            <div className="flex items-center gap-2">
              <Badge className="border-red-500/25 bg-red-500/15 text-red-300">{cluster.count}</Badge>
              <span className="truncate text-sm font-medium text-white" title={cluster.label}>
                {cluster.label}
              </span>
            </div>
            <div className="mt-1 truncate font-mono text-[11px] text-white/35" title={cluster.signature}>
              {cluster.signature}
            </div>
          </div>
        </div>

        {cluster.spanNames.length > 0 && (
          <div className="flex flex-wrap gap-1.5">
            {cluster.spanNames.slice(0, 6).map((name) => (
              <Badge
                key={name}
                variant="secondary"
                className="border-brand-main-600 bg-brand-main-800/50 text-white/60"
              >
                {name}
              </Badge>
            ))}
          </div>
        )}

        <div className="flex flex-wrap items-center gap-1.5">
          <span className="text-[11px] uppercase tracking-wide text-white/40">Examples</span>
          {cluster.sampleTraceIds.map((traceId) => (
            <Button
              key={traceId}
              variant="ghost"
              className="h-6 gap-1 px-2 font-mono text-[11px] text-brand-secondary-300 hover:text-brand-secondary-200"
              onClick={() => onOpenTrace(traceId)}
            >
              {traceId.slice(0, 8)}
              <ChevronRight className="h-3 w-3" />
            </Button>
          ))}
        </div>
      </CardContent>
    </Card>
  )
}
